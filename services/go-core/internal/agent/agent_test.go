package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

func TestFilterRejectsHiddenTempAndNonImages(t *testing.T) {
	t.Parallel()

	rejected := []string{
		".DS_Store",
		".hidden.png",
		"/tmp/.screenshot.jpg",
		"capture.png.tmp",
		"capture.png.part",
		"download.jpg.crdownload",
		"shot.webp.download",
		"shot.png~",
		"notes.txt",
		"report.pdf",
		"",
	}
	for _, p := range rejected {
		if IsCandidateImage(p) {
			t.Fatalf("expected IsCandidateImage(%q) = false", p)
		}
	}

	accepted := []string{
		"Screenshot 2026-11-29.png",
		"/home/u/Pictures/shot.JPG",
		"capture.jpeg",
		"clip.webp",
	}
	for _, p := range accepted {
		if !IsCandidateImage(p) {
			t.Fatalf("expected IsCandidateImage(%q) = true", p)
		}
	}
}

func TestConfigEnforces0600Permissions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := SaveConfigFile(cfgPath, Config{
		ServerURL: "http://localhost:8080",
		PAT:       "rv_pat_secret",
		WatchDir:  dir,
	}); err != nil {
		t.Fatalf("SaveConfigFile: %v", err)
	}

	loaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig 0600 failed: %v", err)
	}
	if loaded.PAT != "rv_pat_secret" {
		t.Fatalf("unexpected PAT: %q", loaded.PAT)
	}

	// Overly permissive mode (0644) must be rejected to protect rv_pat_
	if err := os.Chmod(cfgPath, 0o644); err != nil {
		t.Fatalf("chmod 0644: %v", err)
	}
	if _, err := LoadConfig(cfgPath); err == nil {
		t.Fatal("expected error when config.json has 0644 permissions")
	}
}

func TestClientInstantDedupSkipsUpload(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "dup.png")
	if err := os.WriteFile(imgPath, makeTestPNG(t, 32, 32), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	shaHex, _, err := StreamSHA256(imgPath)
	if err != nil {
		t.Fatalf("StreamSHA256: %v", err)
	}

	var checkCalls, uploadCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rv_pat_test123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/direct/v1/ingest/check-hash":
			checkCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"existing": map[string]string{shaHex: "item-existing-1"},
			})
		case "/direct/v1/ingest/file":
			uploadCalls.Add(1)
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "rv_pat_test123", srv.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	res, err := client.SyncFileWithRetry(context.Background(), imgPath, "realtime")
	if err != nil {
		t.Fatalf("SyncFileWithRetry error: %v", err)
	}
	if !res.Deduplicated || res.ItemID != "item-existing-1" {
		t.Fatalf("expected deduplicated item-existing-1, got %+v", res)
	}
	if checkCalls.Load() != 1 || uploadCalls.Load() != 0 {
		t.Fatalf("expected 1 check-hash and 0 uploads, got check=%d upload=%d", checkCalls.Load(), uploadCalls.Load())
	}
}

func TestClientStopsImmediatelyOn401And400WithoutRetry(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "auth_fail.png")
	if err := os.WriteFile(imgPath, makeTestPNG(t, 16, 16), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	for _, tc := range []struct {
		name    string
		status  int
		wantErr error
	}{
		{"401_revoked_pat", http.StatusUnauthorized, ErrFatalAuth},
		{"400_bad_request", http.StatusBadRequest, ErrNonRetryable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"code":"err","message":"rejected"}`))
			}))
			defer srv.Close()

			c := NewClient(srv.URL, "rv_pat_revoked", srv.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			c.baseBackoff = 10 * time.Millisecond
			_, err := c.SyncFileWithRetry(context.Background(), imgPath, "realtime")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
			if hits.Load() != 1 {
				t.Fatalf("expected immediate stop after 1 attempt on HTTP %d, got %d", tc.status, hits.Load())
			}
		})
	}
}

func TestClientRetriesTransient503And429RetryAfter(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "retry_ok.png")
	if err := os.WriteFile(imgPath, makeTestPNG(t, 24, 24), 0o600); err != nil {
		t.Fatalf("write png: %v", err)
	}

	var checkAttempts, uploadAttempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/direct/v1/ingest/check-hash":
			n := checkAttempts.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"existing": map[string]string{}})
		case "/direct/v1/ingest/file":
			n := uploadAttempts.Add(1)
			if n == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "item-retry-ok"})
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "rv_pat_ok", srv.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.baseBackoff = 20 * time.Millisecond
	t0 := time.Now()
	res, err := c.SyncFileWithRetry(context.Background(), imgPath, "realtime")
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("expected retry success, got %v", err)
	}
	if res.ItemID != "item-retry-ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("expected 429 Retry-After: 1s to be respected, elapsed=%v", elapsed)
	}
}

func TestWatcherDebounceStabilityAndStateCacheDedup(t *testing.T) {
	watchDir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "state.json")

	// Pre-existing file BEFORE watcher starts: must be ignored when ScanExisting=false
	prePath := filepath.Join(watchDir, "old_before_start.png")
	if err := os.WriteFile(prePath, makeTestPNG(t, 20, 20), 0o600); err != nil {
		t.Fatalf("write pre-existing png: %v", err)
	}

	var mu sync.Mutex
	uploadedFiles := make(map[string]int)
	uploadedCh := make(chan string, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/direct/v1/ingest/check-hash":
			_ = json.NewEncoder(w).Encode(map[string]any{"existing": map[string]string{}})
		case "/direct/v1/ingest/file":
			mr, err := r.MultipartReader()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var title string
			var totalBytes int
			for {
				part, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				data, _ := io.ReadAll(part)
				_ = part.Close()
				if part.FormName() == "title" {
					title = string(data)
				} else if part.FormName() == "file" {
					totalBytes = len(data)
				}
			}
			mu.Lock()
			uploadedFiles[title] = totalBytes
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "item-" + title})
			uploadedCh <- title
		}
	}))
	defer srv.Close()

	state, err := LoadStateCache(stateFile)
	if err != nil {
		t.Fatalf("LoadStateCache: %v", err)
	}
	cfg := Config{
		ServerURL:    srv.URL,
		PAT:          "rv_pat_watch",
		WatchDir:     watchDir,
		StateFile:    stateFile,
		ScanExisting: false,
		Workers:      2,
		Debounce:     80 * time.Millisecond,
		StabilityGap: 40 * time.Millisecond,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := NewClient(cfg.ServerURL, cfg.PAT, srv.Client(), logger)
	watcher := NewWatcher(cfg, client, state, logger)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watcher.Run(ctx) }()
	time.Sleep(60 * time.Millisecond)

	// Write ignored temp file + dotfile (must NOT upload)
	_ = os.WriteFile(filepath.Join(watchDir, ".hidden.png"), makeTestPNG(t, 16, 16), 0o600)
	_ = os.WriteFile(filepath.Join(watchDir, "partial.png.tmp"), makeTestPNG(t, 16, 16), 0o600)

	// Simulate multi-chunk partial write of a new screenshot
	fullPNG := makeTestPNG(t, 64, 64)
	half := len(fullPNG) / 2
	shotPath := filepath.Join(watchDir, "new_capture.png")
	f, err := os.Create(shotPath)
	if err != nil {
		t.Fatalf("create shot: %v", err)
	}
	_, _ = f.Write(fullPNG[:half])
	_ = f.Sync()
	time.Sleep(40 * time.Millisecond)
	_, _ = f.Write(fullPNG[half:])
	_ = f.Close()

	select {
	case got := <-uploadedCh:
		if got != "new_capture.png" {
			t.Fatalf("unexpected uploaded file: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for debounced screenshot upload")
	}

	mu.Lock()
	gotSize := uploadedFiles["new_capture.png"]
	count := len(uploadedFiles)
	mu.Unlock()
	if count != 1 || gotSize != len(fullPNG) {
		t.Fatalf("expected 1 complete upload (%d bytes), got count=%d size=%d", len(fullPNG), count, gotSize)
	}

	// Wait for the client goroutine to finish decoding the 202 response and persist state.json.
	info, _ := os.Stat(shotPath)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if state.IsUnchanged(shotPath, info.Size(), info.ModTime().UnixNano()) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watcher stop error: %v", err)
	}

	// Reload persisted StateCache and verify new_capture.png is skipped on --scan-existing restart!
	reloadedState, err := LoadStateCache(stateFile)
	if err != nil {
		t.Fatalf("reload StateCache: %v", err)
	}
	if !reloadedState.IsUnchanged(shotPath, info.Size(), info.ModTime().UnixNano()) {
		t.Fatal("expected new_capture.png to be cached unchanged in persisted state.json")
	}
}
