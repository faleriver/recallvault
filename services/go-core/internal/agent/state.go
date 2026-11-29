package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// SyncedRecord remembers a previously uploaded file by size + mtime + SHA-256
// so daemon restarts and --scan-existing never re-upload unchanged screenshots.
type SyncedRecord struct {
	Size      int64  `json:"size"`
	ModTimeNS int64  `json:"mod_time_ns"`
	SHA256    string `json:"sha256"`
}

// StateCache persists uploaded file metadata atomically to a 0600 JSON file.
type StateCache struct {
	mu      sync.RWMutex
	path    string
	records map[string]SyncedRecord
}

// LoadStateCache opens or initializes the local synced-file cache.
func LoadStateCache(path string) (*StateCache, error) {
	sc := &StateCache{
		path:    path,
		records: make(map[string]SyncedRecord),
	}
	if path == "" {
		return sc, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return sc, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state cache %s: %w", path, err)
	}
	if len(raw) == 0 {
		return sc, nil
	}
	if err := json.Unmarshal(raw, &sc.records); err != nil {
		// Corrupted local cache should not brick the agent; start fresh cleanly.
		sc.records = make(map[string]SyncedRecord)
	}
	return sc, nil
}

// IsUnchanged returns true if path was already synced with identical size and modtime.
func (s *StateCache) IsUnchanged(path string, size, modTimeNS int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[path]
	return ok && rec.Size == size && rec.ModTimeNS == modTimeNS
}

// MarkSynced records a successfully uploaded/deduplicated file and flushes atomically to disk.
func (s *StateCache) MarkSynced(path string, rec SyncedRecord) error {
	s.mu.Lock()
	s.records[path] = rec
	if s.path == "" {
		s.mu.Unlock()
		return nil
	}
	snapshot, err := json.MarshalIndent(s.records, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, snapshot, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
