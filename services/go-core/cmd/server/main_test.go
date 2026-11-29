package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faleriver/recallvault/services/go-core/internal/api"
	"github.com/faleriver/recallvault/services/go-core/internal/config"
)

func TestValidateMode(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"all", "gateway", "worker"} {
		if err := validateMode(valid); err != nil {
			t.Fatalf("validateMode(%q) unexpected error: %v", valid, err)
		}
	}

	if err := validateMode("invalid"); err == nil {
		t.Fatalf("validateMode(invalid) expected error, got nil")
	}
}

func TestPprofDefaultDisabledAndOptInIsolated(t *testing.T) {
	t.Setenv("PPROF_ADDR", "")

	cfg, err := config.LoadFromEnv("all")
	if err != nil {
		t.Fatalf("LoadFromEnv failed: %v", err)
	}
	if cfg.PprofAddr != "" {
		t.Fatalf("expected PPROF_ADDR default empty, got %q", cfg.PprofAddr)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var wg sync.WaitGroup
	addr, err := startPprofServer(context.Background(), cfg.PprofAddr, logger, &wg)
	if err != nil {
		t.Fatalf("startPprofServer empty addr failed: %v", err)
	}
	if addr != "" {
		t.Fatalf("expected no pprof listener when PPROF_ADDR is empty, got %q", addr)
	}

	// Verify main API handler NEVER exposes /debug/pprof/
	apiSrv := api.NewServer(api.Dependencies{Config: cfg, Logger: logger})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	apiSrv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("main API mux must not expose /debug/pprof/, got HTTP %d", rec.Code)
	}

	// Verify opt-in PPROF_ADDR binds isolated listener and shuts down cleanly
	ctx, cancel := context.WithCancel(context.Background())
	boundAddr, err := startPprofServer(ctx, "127.0.0.1:0", logger, &wg)
	if err != nil {
		cancel()
		t.Fatalf("startPprofServer opt-in failed: %v", err)
	}
	if boundAddr == "" {
		cancel()
		t.Fatalf("expected bound pprof address")
	}

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + boundAddr + "/debug/pprof/")
	if err != nil {
		cancel()
		t.Fatalf("GET /debug/pprof/ failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "goroutine") {
		cancel()
		t.Fatalf("unexpected pprof response status=%d", resp.StatusCode)
	}

	cancel()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("pprof server did not shut down cleanly")
	}
}
