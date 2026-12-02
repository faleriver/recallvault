// Package storage provides PostgreSQL repositories, embedded migrations, and content-addressed blob storage.
package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrInvalidBlobKey rejects any path traversal or malformed storage key.
	ErrInvalidBlobKey = errors.New("invalid blob storage key")
	// ErrUnsupportedMagic rejects disallowed or unrecognized uploaded file types.
	ErrUnsupportedMagic = errors.New("unsupported file type")

	validKeyPattern = regexp.MustCompile(`^[0-9a-f]{2}/[0-9a-f]{2}/[0-9a-f]{64}(\.[a-z0-9_]{1,16}){0,2}$`)
)

// SavedBlob describes a streamed, content-addressed blob written safely to disk.
type SavedBlob struct {
	Key       string
	SHA256Hex string
	SizeBytes int64
	MIMEType  string
}

// LocalBlobStore stores immutable content-addressed blobs in `<root>/ab/cd/<sha256>[.suffix]`.
type LocalBlobStore struct {
	rootDir string
	tmpDir  string
}

// NewLocalBlobStore initializes root and temp directories on disk.
func NewLocalBlobStore(rootDir string) (*LocalBlobStore, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve blob root: %w", err)
	}
	tmpDir := filepath.Join(absRoot, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o750); err != nil {
		return nil, fmt.Errorf("create blob tmp dir: %w", err)
	}
	return &LocalBlobStore{rootDir: absRoot, tmpDir: tmpDir}, nil
}

// ContentKey builds a validated content-addressed key `ab/cd/<sha256>[.<suffix>]`.
func ContentKey(sha256Hex, suffix string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(h) != 64 {
		return "", ErrInvalidBlobKey
	}
	key := fmt.Sprintf("%s/%s/%s", h[0:2], h[2:4], h)
	if suffix != "" {
		key += "." + strings.TrimPrefix(strings.ToLower(suffix), ".")
	}
	if !validKeyPattern.MatchString(key) {
		return "", ErrInvalidBlobKey
	}
	return key, nil
}

// ResolvePath verifies a key strictly matches the content-addressed pattern and remains inside rootDir.
func (s *LocalBlobStore) ResolvePath(key string) (string, error) {
	if !validKeyPattern.MatchString(key) {
		return "", ErrInvalidBlobKey
	}
	joined := filepath.Clean(filepath.Join(s.rootDir, filepath.FromSlash(key)))
	rel, err := filepath.Rel(s.rootDir, joined)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", ErrInvalidBlobKey
	}
	return joined, nil
}

// SaveStream streams r to a temp file while computing SHA-256 via io.TeeReader (zero io.ReadAll),
// validates file magic bytes, and atomically moves into `ab/cd/<sha256>`.
func (s *LocalBlobStore) SaveStream(r io.Reader, maxBytes int64) (SavedBlob, error) {
	tmpFile, err := os.CreateTemp(s.tmpDir, "upload-*")
	if err != nil {
		return SavedBlob{}, fmt.Errorf("create upload temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	headerCapture := &limitedHeaderWriter{max: 512}
	limited := io.LimitReader(r, maxBytes+1)
	tee := io.TeeReader(limited, io.MultiWriter(hasher, headerCapture))

	written, copyErr := io.Copy(tmpFile, tee)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return SavedBlob{}, fmt.Errorf("stream upload to disk: %w", copyErr)
	}
	if closeErr != nil {
		return SavedBlob{}, fmt.Errorf("close upload temp file: %w", closeErr)
	}
	if written == 0 {
		return SavedBlob{}, errors.New("empty upload")
	}
	if written > maxBytes {
		return SavedBlob{}, fmt.Errorf("upload exceeds maximum size of %d bytes", maxBytes)
	}

	mimeType, err := detectAllowedMIME(headerCapture.buf.Bytes())
	if err != nil {
		return SavedBlob{}, err
	}

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	key, err := ContentKey(shaHex, "")
	if err != nil {
		return SavedBlob{}, err
	}
	destPath, err := s.ResolvePath(key)
	if err != nil {
		return SavedBlob{}, err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
		return SavedBlob{}, fmt.Errorf("create blob shard dir: %w", err)
	}

	// If content-addressed blob already exists, discard duplicate temp file atomically.
	if _, statErr := os.Stat(destPath); statErr == nil {
		return SavedBlob{
			Key:       key,
			SHA256Hex: shaHex,
			SizeBytes: written,
			MIMEType:  mimeType,
		}, nil
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		return SavedBlob{}, fmt.Errorf("commit content-addressed blob: %w", err)
	}
	cleanupTmp = false

	return SavedBlob{
		Key:       key,
		SHA256Hex: shaHex,
		SizeBytes: written,
		MIMEType:  mimeType,
	}, nil
}

// SaveDerived writes derived assets (thumbnails, sanitized HTML snapshots) under validated keys.
func (s *LocalBlobStore) SaveDerived(sha256Hex, suffix string, data []byte) (string, error) {
	key, err := ContentKey(sha256Hex, suffix)
	if err != nil {
		return "", err
	}
	destPath, err := s.ResolvePath(key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o750); err != nil {
		return "", fmt.Errorf("create derived shard dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(s.tmpDir, "derived-*")
	if err != nil {
		return "", fmt.Errorf("create derived temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write derived blob: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close derived blob: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("commit derived blob: %w", err)
	}
	return key, nil
}

// Open opens a validated blob key for streaming reads.
func (s *LocalBlobStore) Open(key string) (*os.File, error) {
	p, err := s.ResolvePath(key)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

// ReadBytes reads a small validated blob (e.g., thumbnail or snapshot).
func (s *LocalBlobStore) ReadBytes(key string) ([]byte, error) {
	p, err := s.ResolvePath(key)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// Delete removes a blob if present.
func (s *LocalBlobStore) Delete(key string) error {
	if key == "" {
		return nil
	}
	p, err := s.ResolvePath(key)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// CleanupOrphanTmp removes stale temp files left behind inside `.tmp/` if the server was SIGKILLed
// mid-upload or mid-thumbnail write. Only files older than maxAge are removed so active uploads are untouched.
func (s *LocalBlobStore) CleanupOrphanTmp(maxAge time.Duration) (int, error) {
	entries, err := os.ReadDir(s.tmpDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("read blob tmp dir: %w", err)
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "upload-") && !strings.HasPrefix(name, "derived-") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		if maxAge > 0 && info.ModTime().After(cutoff) {
			continue
		}
		if rmErr := os.Remove(filepath.Join(s.tmpDir, name)); rmErr == nil {
			removed++
		}
	}
	return removed, nil
}

type limitedHeaderWriter struct {
	buf bytes.Buffer
	max int
}

func (w *limitedHeaderWriter) Write(p []byte) (int, error) {
	rem := w.max - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
		} else {
			_, _ = w.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func detectAllowedMIME(header []byte) (string, error) {
	if len(header) >= 12 && string(header[0:4]) == "RIFF" && string(header[8:12]) == "WEBP" {
		return "image/webp", nil
	}
	detected := http.DetectContentType(header)
	switch {
	case detected == "image/jpeg",
		detected == "image/png",
		detected == "image/gif",
		detected == "image/webp",
		detected == "application/pdf",
		strings.HasPrefix(detected, "text/plain"),
		strings.HasPrefix(detected, "text/html"):
		return strings.Split(detected, ";")[0], nil
	default:
		return "", fmt.Errorf("%w: %s", ErrUnsupportedMagic, detected)
	}
}
