package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"strings"
	"sync"
	"time"
)

// newPprofMux returns a dedicated ServeMux for Go runtime profiling endpoints so pprof
// is strictly isolated from the main API router and never exposed through Caddy.
func newPprofMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

// startPprofServer starts an opt-in standalone pprof HTTP listener ONLY when addr is non-empty
// (e.g. PPROF_ADDR=127.0.0.1:6060). Disabled by default for zero overhead and minimal attack surface.
func startPprofServer(ctx context.Context, addr string, logger *slog.Logger, wg *sync.WaitGroup) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", nil
	}
	if logger == nil {
		logger = slog.Default()
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", fmt.Errorf("listen pprof %q: %w", addr, err)
	}

	srv := &http.Server{
		Handler:           newPprofMux(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Warn("pprof server graceful shutdown error", "error", err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("pprof server exited with error", "addr", ln.Addr().String(), "error", err)
		}
	}()

	logger.Info("pprof debug server listening (isolated internal listener)", "addr", ln.Addr().String())
	return ln.Addr().String(), nil
}
