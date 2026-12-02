package storage

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalBlobStoreStreamingAndPathTraversalProtection(t *testing.T) {
	t.Parallel()

	store, err := NewLocalBlobStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBlobStore error: %v", err)
	}

	// Valid PNG stream
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode error: %v", err)
	}

	saved, err := store.SaveStream(bytes.NewReader(buf.Bytes()), 1<<20)
	if err != nil {
		t.Fatalf("SaveStream valid PNG failed: %v", err)
	}
	if saved.MIMEType != "image/png" {
		t.Fatalf("expected image/png, got %s", saved.MIMEType)
	}
	expectedPrefix := saved.SHA256Hex[0:2] + "/" + saved.SHA256Hex[2:4] + "/" + saved.SHA256Hex
	if saved.Key != expectedPrefix {
		t.Fatalf("expected sharded key %s, got %s", expectedPrefix, saved.Key)
	}

	// Re-uploading identical bytes deduplicates cleanly
	saved2, err := store.SaveStream(bytes.NewReader(buf.Bytes()), 1<<20)
	if err != nil || saved2.Key != saved.Key {
		t.Fatalf("duplicate SaveStream failed: saved2=%+v err=%v", saved2, err)
	}

	// Disallowed binary magic (ELF header) rejected
	elfHeader := append([]byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}, make([]byte, 64)...)
	if _, err := store.SaveStream(bytes.NewReader(elfHeader), 1<<20); !errors.Is(err, ErrUnsupportedMagic) {
		t.Fatalf("expected ErrUnsupportedMagic for ELF binary, got %v", err)
	}

	// Size limit enforced
	if _, err := store.SaveStream(bytes.NewReader(buf.Bytes()), 10); err == nil {
		t.Fatal("expected size limit error")
	}

	// Derived thumbnail and HTML snapshot keys must pass strict validation
	for _, suffix := range []string{"thumb.jpg", "snapshot.html"} {
		k, saveErr := store.SaveDerived(saved.SHA256Hex, suffix, []byte("derived-ok"))
		if saveErr != nil {
			t.Fatalf("SaveDerived(%q) failed: %v", suffix, saveErr)
		}
		if _, openErr := store.ReadBytes(k); openErr != nil {
			t.Fatalf("ReadBytes(%q) failed: %v", k, openErr)
		}
	}

	// Path traversal rejected strictly
	for _, evilKey := range []string{
		"../../etc/passwd",
		"../secret",
		"/etc/passwd",
		"aa/bb/../../etc/passwd",
		strings.Repeat("a", 64),
	} {
		if _, err := store.ResolvePath(evilKey); !errors.Is(err, ErrInvalidBlobKey) {
			t.Fatalf("ResolvePath(%q) expected ErrInvalidBlobKey, got %v", evilKey, err)
		}
	}

	// Orphan .tmp GC deletes stale upload-* / derived-* files while preserving active recent ones
	stalePath := filepath.Join(store.tmpDir, "upload-crashed-123")
	freshPath := filepath.Join(store.tmpDir, "upload-active-456")
	if err := os.WriteFile(stalePath, []byte("orphan"), 0o600); err != nil {
		t.Fatalf("write stale tmp: %v", err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stalePath, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes stale tmp: %v", err)
	}
	if err := os.WriteFile(freshPath, []byte("in-flight"), 0o600); err != nil {
		t.Fatalf("write fresh tmp: %v", err)
	}
	removed, err := store.CleanupOrphanTmp(15 * time.Minute)
	if err != nil {
		t.Fatalf("CleanupOrphanTmp error: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 stale tmp file removed, got %d", removed)
	}
	if _, statErr := os.Stat(stalePath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected stale tmp file deleted, stat err=%v", statErr)
	}
	if _, statErr := os.Stat(freshPath); statErr != nil {
		t.Fatalf("expected active tmp file preserved, stat err=%v", statErr)
	}
}
