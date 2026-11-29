package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watcher monitors a local screenshot directory with fsnotify, debounces rapid write bursts,
// verifies file size stability, and dispatches streaming uploads across a bounded worker pool.
type Watcher struct {
	cfg    Config
	client *Client
	state  *StateCache
	logger *slog.Logger

	mu      sync.Mutex
	stopped bool
	timers  map[string]*time.Timer
	sem     chan struct{}
	wg      sync.WaitGroup
}

// NewWatcher creates a screenshot Watcher bound to cfg, client, and state.
func NewWatcher(cfg Config, client *Client, state *StateCache, logger *slog.Logger) *Watcher {
	if logger == nil {
		logger = slog.Default()
	}
	workers := cfg.Workers
	if workers < 1 {
		workers = 3
	}
	if cfg.Debounce <= 0 {
		cfg.Debounce = 500 * time.Millisecond
	}
	if cfg.StabilityGap <= 0 {
		cfg.StabilityGap = 120 * time.Millisecond
	}
	return &Watcher{
		cfg:    cfg,
		client: client,
		state:  state,
		logger: logger,
		timers: make(map[string]*time.Timer),
		sem:    make(chan struct{}, workers),
	}
}

// Run starts fsnotify monitoring until ctx is cancelled, waiting for in-flight uploads to drain.
func (w *Watcher) Run(ctx context.Context) error {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer func() { _ = fsw.Close() }()

	if err := fsw.Add(w.cfg.WatchDir); err != nil {
		return fmt.Errorf("watch dir %q: %w", w.cfg.WatchDir, err)
	}

	w.logger.Info("recall-agent watching directory",
		"watch_dir", w.cfg.WatchDir,
		"server", w.cfg.ServerURL,
		"scan_existing", w.cfg.ScanExisting,
		"debounce", w.cfg.Debounce.String(),
	)

	if w.cfg.ScanExisting {
		w.scanExisting(ctx)
	}

	for {
		select {
		case <-ctx.Done():
			w.cancelPendingTimers()
			w.wg.Wait()
			w.logger.Info("recall-agent stopped cleanly")
			return nil
		case ev, ok := <-fsw.Events:
			if !ok {
				w.cancelPendingTimers()
				w.wg.Wait()
				return nil
			}
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename) == 0 {
				continue
			}
			if !IsCandidateImage(ev.Name) {
				continue
			}
			w.scheduleDebounced(ctx, ev.Name, "realtime")
		case err, ok := <-fsw.Errors:
			if !ok {
				continue
			}
			w.logger.Warn("fsnotify error", "error", err)
		}
	}
}

func (w *Watcher) scanExisting(ctx context.Context) {
	entries, err := os.ReadDir(w.cfg.WatchDir)
	if err != nil {
		w.logger.Warn("scan-existing read dir failed", "error", err)
		return
	}
	queued := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fullPath := filepath.Join(w.cfg.WatchDir, entry.Name())
		if !IsCandidateImage(fullPath) {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || info.Size() == 0 {
			continue
		}
		if w.state != nil && w.state.IsUnchanged(fullPath, info.Size(), info.ModTime().UnixNano()) {
			continue
		}
		queued++
		w.dispatchUpload(ctx, fullPath, "bulk")
	}
	w.logger.Info("scan-existing completed", "queued", queued)
}

func (w *Watcher) scheduleDebounced(ctx context.Context, path, priority string) {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	if existing, ok := w.timers[path]; ok {
		existing.Stop()
	}
	w.timers[path] = time.AfterFunc(w.cfg.Debounce, func() {
		w.mu.Lock()
		delete(w.timers, path)
		if w.stopped {
			w.mu.Unlock()
			return
		}
		w.wg.Add(1)
		w.mu.Unlock()
		defer w.wg.Done()
		w.verifyStableAndDispatch(ctx, path, priority)
	})
	w.mu.Unlock()
}

func (w *Watcher) verifyStableAndDispatch(ctx context.Context, path, priority string) {
	if ctx.Err() != nil {
		return
	}
	info1, err := os.Stat(path)
	if err != nil || info1.IsDir() || info1.Size() == 0 {
		return
	}

	timer := time.NewTimer(w.cfg.StabilityGap)
	select {
	case <-ctx.Done():
		timer.Stop()
		return
	case <-timer.C:
	}

	info2, err := os.Stat(path)
	if err != nil || info2.IsDir() || info2.Size() == 0 {
		return
	}
	// If the OS or screenshot tool is still flushing bytes, defer another debounce window.
	if info1.Size() != info2.Size() || !info1.ModTime().Equal(info2.ModTime()) {
		w.scheduleDebounced(ctx, path, priority)
		return
	}

	if w.state != nil && w.state.IsUnchanged(path, info2.Size(), info2.ModTime().UnixNano()) {
		return
	}
	w.dispatchUpload(ctx, path, priority)
}

func (w *Watcher) dispatchUpload(ctx context.Context, path, priority string) {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	w.wg.Add(1)
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		select {
		case w.sem <- struct{}{}:
			defer func() { <-w.sem }()
		case <-ctx.Done():
			return
		}

		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Size() == 0 {
			return
		}

		res, err := w.client.SyncFileWithRetry(ctx, path, priority)
		if err != nil {
			if errors.Is(err, ErrFatalAuth) {
				w.logger.Error("PAT authentication rejected; stopping upload for file (regenerate rv_pat_ in Settings)",
					"file", filepath.Base(path),
					"error", err,
				)
				return
			}
			w.logger.Error("failed to sync screenshot", "file", filepath.Base(path), "error", err)
			return
		}

		if w.state != nil {
			if markErr := w.state.MarkSynced(path, SyncedRecord{
				Size:      info.Size(),
				ModTimeNS: info.ModTime().UnixNano(),
				SHA256:    res.SHA256,
			}); markErr != nil {
				w.logger.Warn("persist synced state failed", "error", markErr)
			}
		}

		w.logger.Info("screenshot synced",
			"file", filepath.Base(path),
			"item_id", res.ItemID,
			"deduplicated", res.Deduplicated,
			"priority", priority,
		)
	}()
}

func (w *Watcher) cancelPendingTimers() {
	w.mu.Lock()
	w.stopped = true
	for k, t := range w.timers {
		t.Stop()
		delete(w.timers, k)
	}
	w.mu.Unlock()
}
