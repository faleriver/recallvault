// Package config loads typed RecallVault Go runtime settings from environment variables and flags.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings for RecallVault go-core across all/gateway/worker modes.
type Config struct {
	Mode                       string
	HTTPAddr                   string
	PprofAddr                  string
	DatabaseURL                string
	RedisURL                   string
	PythonGRPCAddr             string
	StorageDir                 string
	TicketSecret               string
	InternalSecret             string
	DemoMode                   bool
	MaxUploadBytes             int64
	MaxFetchBytes              int64
	ThumbWorkers               int
	SearchEncodeTimeout        time.Duration
	WorkerBackpressureRSSBytes uint64
	StreamClaimIdle            time.Duration
	WorkerBatchSize            int64
	RateLimitPerMinute         int
	OTELEndpoint               string
	OTELServiceName            string
	LinkCheckInterval          time.Duration
	LinkCheckCooldown          time.Duration
	AutoClusterInterval        time.Duration
	AutoClusterMinBatch        int
}

// LoadFromEnv loads configuration with safe 2C4G defaults and validates Mode.
func LoadFromEnv(modeOverride string) (Config, error) {
	mode := strings.TrimSpace(modeOverride)
	if mode == "" {
		mode = envStr("RECALL_MODE", "all")
	}
	switch mode {
	case "all", "gateway", "worker":
	default:
		return Config{}, fmt.Errorf("unsupported --mode=%q (want all|gateway|worker)", mode)
	}

	cfg := Config{
		Mode:                       mode,
		HTTPAddr:                   envStr("HTTP_ADDR", ":8081"),
		PprofAddr:                  envStr("PPROF_ADDR", ""),
		DatabaseURL:                envStr("DATABASE_URL", "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable"),
		RedisURL:                   envStr("REDIS_URL", "redis://127.0.0.1:6379/0"),
		PythonGRPCAddr:             envStr("PYTHON_GRPC_ADDR", "127.0.0.1:50051"),
		StorageDir:                 envStr("STORAGE_DIR", "./data/blobs"),
		TicketSecret:               envStr("TICKET_SECRET", "dev-ticket-secret-change-me-32bytes"),
		InternalSecret:             envStr("INTERNAL_SECRET", "dev-internal-secret-change-me-32b"),
		DemoMode:                   envBool("DEMO_MODE", false),
		MaxUploadBytes:             envInt64("MAX_UPLOAD_BYTES", 25<<20),
		MaxFetchBytes:              envInt64("MAX_FETCH_BYTES", 10<<20),
		ThumbWorkers:               envInt("THUMB_WORKERS", 4),
		SearchEncodeTimeout:        time.Duration(envInt("SEARCH_ENCODE_TIMEOUT_MS", 380)) * time.Millisecond,
		WorkerBackpressureRSSBytes: uint64(envInt64("WORKER_BACKPRESSURE_RSS_MB", 1250)) << 20,
		StreamClaimIdle:            time.Duration(envInt("STREAM_CLAIM_IDLE_SECONDS", 30)) * time.Second,
		WorkerBatchSize:            envInt64("WORKER_BATCH_SIZE", 8),
		RateLimitPerMinute:         envInt("RATE_LIMIT_PER_MIN", 180),
		OTELEndpoint:               envStr("OTEL_EXPORTER_OTLP_ENDPOINT", ""),
		OTELServiceName:            envStr("OTEL_SERVICE_NAME", "recallvault-go-"+mode),
		LinkCheckInterval:          time.Duration(envInt("LINK_CHECK_INTERVAL_SECONDS", 600)) * time.Second,
		LinkCheckCooldown:          time.Duration(envInt("LINK_CHECK_COOLDOWN_SECONDS", 86400)) * time.Second,
		AutoClusterInterval:        time.Duration(envInt("AUTO_CLUSTER_INTERVAL_SECONDS", 900)) * time.Second,
		AutoClusterMinBatch:        envInt("AUTO_CLUSTER_MIN_BATCH", 5),
	}
	if cfg.ThumbWorkers < 1 {
		cfg.ThumbWorkers = 1
	}
	if cfg.WorkerBatchSize < 1 {
		cfg.WorkerBatchSize = 1
	}
	return cfg, nil
}

func envStr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return parsed
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
