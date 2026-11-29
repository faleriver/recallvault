// Command server runs the RecallVault pure-Go dual-mode data plane (--mode=all | gateway | worker).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/api"
	"github.com/faleriver/recallvault/services/go-core/internal/config"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/queue"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/search"
	"github.com/faleriver/recallvault/services/go-core/internal/seed"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const maxGRPCMsgSize = 32 << 20 // 32 MiB matching py-intel

func main() {
	modeFlag := flag.String("mode", "", "execution mode: all | gateway | worker")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.LoadFromEnv(*modeFlag)
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err = run(ctx, cfg, logger)
	stop()
	if err != nil {
		logger.Error("recallvault go-core exited with error", "error", err)
		os.Exit(1)
	}
}

func validateMode(mode string) error {
	switch mode {
	case "all", "gateway", "worker":
		return nil
	default:
		return fmt.Errorf("unsupported --mode=%q (want all|gateway|worker)", mode)
	}
}

func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := storage.OpenPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("init postgres: %w", err)
	}
	defer pool.Close()

	redisOpts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse redis url: %w", err)
	}
	rdb := redis.NewClient(redisOpts)
	defer func() { _ = rdb.Close() }()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping valkey/redis: %w", err)
	}

	blobs, err := storage.NewLocalBlobStore(cfg.StorageDir)
	if err != nil {
		return fmt.Errorf("init blob store: %w", err)
	}

	grpcConn, err := grpc.NewClient(
		cfg.PythonGRPCAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(maxGRPCMsgSize),
			grpc.MaxCallSendMsgSize(maxGRPCMsgSize),
		),
	)
	if err != nil {
		return fmt.Errorf("dial py-intel grpc: %w", err)
	}
	defer func() { _ = grpcConn.Close() }()

	intelClient := intelv1.NewIntelligenceServiceClient(grpcConn)
	repo := storage.NewRepo(pool)
	streamsQueue := queue.NewStreamsQueue(rdb)
	if err := streamsQueue.EnsureGroups(ctx); err != nil {
		return fmt.Errorf("ensure valkey consumer groups: %w", err)
	}
	hub := realtime.NewHub(rdb, logger)

	thumbs := ingest.NewThumbnailPool(cfg.ThumbWorkers)

	if cfg.DemoMode {
		demoUser, err := repo.EnsureDemoUser(ctx)
		if err != nil {
			return fmt.Errorf("ensure demo user: %w", err)
		}
		if !demoUser.DemoLoaded && (cfg.Mode == "all" || cfg.Mode == "gateway") {
			res, seedErr := seed.LoadBilingualDemo(ctx, repo, blobs, thumbs, streamsQueue, demoUser.ID)
			if seedErr != nil {
				logger.Warn("demo auto-seed failed", "error", seedErr)
			} else {
				logger.Info("loaded DEMO_MODE bilingual sandbox", "created", res.Created, "collections", res.Collections)
			}
		}
	}

	var wg sync.WaitGroup

	// Start Valkey Streams worker in "all" or "worker" mode.
	if cfg.Mode == "all" || cfg.Mode == "worker" {
		worker := queue.NewWorker(queue.WorkerConfig{
			Queue:               streamsQueue,
			Repo:                repo,
			Blobs:               blobs,
			IntelClient:         intelClient,
			Hub:                 hub,
			Logger:              logger,
			BatchSize:           cfg.WorkerBatchSize,
			ClaimIdle:           cfg.StreamClaimIdle,
			BackpressureRSSByte: cfg.WorkerBackpressureRSSBytes,
		})
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := worker.Run(ctx); err != nil {
				logger.Error("worker loop stopped with error", "error", err)
			}
		}()
	}

	// Start HTTP Gateway + SSE Pub/Sub bridge in "all" or "gateway" mode.
	if cfg.Mode == "all" || cfg.Mode == "gateway" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := hub.RunPubSubBridge(ctx); err != nil && ctx.Err() == nil {
				logger.Error("sse pubsub bridge stopped", "error", err)
			}
		}()

		apiSrv := api.NewServer(api.Dependencies{
			Config:   cfg,
			Repo:     repo,
			Blobs:    blobs,
			Queue:    streamsQueue,
			Limiter:  queue.NewRateLimiter(rdb),
			Thumbs:   thumbs,
			Fetcher:  ingest.NewURLFetcher(nil, cfg.MaxFetchBytes),
			Searcher: search.NewSearcher(repo, intelClient, cfg.SearchEncodeTimeout, logger),
			Hub:      hub,
			Intel:    intelClient,
			Logger:   logger,
		})

		httpSrv := &http.Server{
			Addr:              cfg.HTTPAddr,
			Handler:           apiSrv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ctx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := httpSrv.Shutdown(shutdownCtx); err != nil {
				logger.Warn("http server graceful shutdown error", "error", err)
			}
		}()

		logger.Info("recallvault go-core listening", "mode", cfg.Mode, "addr", cfg.HTTPAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http listen: %w", err)
		}
	} else {
		logger.Info("recallvault go-core running in worker-only mode")
		<-ctx.Done()
	}

	wg.Wait()
	logger.Info("recallvault go-core shutdown complete")
	return nil
}
