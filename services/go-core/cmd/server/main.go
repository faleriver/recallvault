// Command server runs the RecallVault Go data-plane and worker engine.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	mode := flag.String("mode", "all", "execution mode: all | gateway | worker")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := validateMode(*mode); err != nil {
		logger.Error("invalid mode", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Info("recallvault go-core skeleton initialized", "mode", *mode)
	<-ctx.Done()
	logger.Info("recallvault go-core shutting down gracefully")
}

func validateMode(mode string) error {
	switch mode {
	case "all", "gateway", "worker":
		return nil
	default:
		return fmt.Errorf("unsupported --mode=%q (want all|gateway|worker)", mode)
	}
}
