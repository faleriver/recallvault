// Command recall-agent watches a local screenshot directory and streams new captures to RecallVault.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/faleriver/recallvault/services/go-core/internal/agent"
)

func main() {
	os.Exit(run())
}

func run() int {
	configPath := flag.String("config", agent.DefaultConfigPath(), "path to 0600 JSON config file")
	watchDir := flag.String("watch-dir", "", "screenshot directory to monitor (overrides RECALL_WATCH_DIR)")
	endpoint := flag.String("endpoint", "", "RecallVault server URL (overrides RECALL_SERVER_URL)")
	stateFile := flag.String("state", "", "path to local synced-file cache JSON")
	scanExisting := flag.Bool("scan-existing", false, "also sync existing images in watch-dir on startup")
	workers := flag.Int("workers", 3, "maximum concurrent uploads")
	initConfig := flag.Bool("init-config", false, "write a 0600 config file template and exit")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *initConfig {
		tpl := agent.Config{
			ServerURL: "http://localhost:8080",
			PAT:       "rv_pat_replace_me",
			WatchDir:  *watchDir,
			StateFile: agent.DefaultStatePath(),
			Workers:   3,
		}
		if err := agent.SaveConfigFile(*configPath, tpl); err != nil {
			logger.Error("failed to write config template", "error", err)
			return 1
		}
		logger.Info("wrote 0600 config template", "path", *configPath)
		return 0
	}

	cfg, err := agent.LoadConfig(*configPath)
	if err != nil {
		logger.Error("load config failed", "error", err)
		return 1
	}
	if *watchDir != "" {
		cfg.WatchDir = *watchDir
	}
	if *endpoint != "" {
		cfg.ServerURL = *endpoint
	}
	if *stateFile != "" {
		cfg.StateFile = *stateFile
	}
	if *scanExisting {
		cfg.ScanExisting = true
	}
	if *workers > 0 {
		cfg.Workers = *workers
	}

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		fmt.Fprintf(os.Stderr, "hint: export RECALL_PAT=rv_pat_... RECALL_SERVER_URL=http://localhost:8080 RECALL_WATCH_DIR=~/Pictures/Screenshots\n")
		return 1
	}

	state, err := agent.LoadStateCache(cfg.StateFile)
	if err != nil {
		logger.Error("load state cache failed", "error", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client := agent.NewClient(cfg.ServerURL, cfg.PAT, nil, logger)
	verifyCtx, cancelVerify := context.WithTimeout(ctx, 10*time.Second)
	user, verifyErr := client.VerifyAuth(verifyCtx)
	cancelVerify()
	if verifyErr != nil {
		logger.Warn("initial PAT verification check did not succeed (will still watch & retry on network recovery)", "error", verifyErr)
	} else {
		logger.Info("authenticated with RecallVault", "username", user, "server", cfg.ServerURL)
	}

	watcher := agent.NewWatcher(cfg, client, state, logger)
	if err := watcher.Run(ctx); err != nil {
		logger.Error("recall-agent exited with error", "error", err)
		return 1
	}
	return 0
}
