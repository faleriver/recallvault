// Package cluster coordinates zero-manual-organization HDBSCAN topic clustering
// with distributed Redis/Valkey locking, atomic PostgreSQL replacement, and SSE updates.
package cluster

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/faleriver/recallvault/services/go-core/internal/telemetry"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

var (
	// ErrReclusterInProgress is returned when another worker or request already holds the user's recluster lock.
	ErrReclusterInProgress = errors.New("reclustering already in progress for this user")
	// ErrReclusterCooldown is returned in DEMO_MODE when reclustering is triggered too frequently.
	ErrReclusterCooldown = errors.New("reclustering cooldown active in demo mode")
)

const (
	lockTTL              = 90 * time.Second
	defaultDemoCooldown  = 60 * time.Second
	defaultMinPointsAuto = 6
)

var unlockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

// Store abstracts the PostgreSQL operations needed by Service (simplifies unit testing).
type Store interface {
	ListItemVectorsForClustering(ctx context.Context, userID string) ([]storage.VectorPointRow, error)
	ReplaceUserClusters(ctx context.Context, userID string, clusters []storage.ClusterWrite) error
	ListClusters(ctx context.Context, userID string) ([]storage.AutoCluster, error)
	ListUsersNeedingRecluster(ctx context.Context, minItems int, staleAfter time.Duration) ([]string, error)
}

// Config configures the HDBSCAN clustering coordinator.
type Config struct {
	Store         Store
	Intel         intelv1.IntelligenceServiceClient
	Redis         *redis.Client
	Hub           *realtime.Hub
	Logger        *slog.Logger
	DemoMode      bool
	DemoCooldown  time.Duration
	AutoInterval  time.Duration
	AutoMinBatch  int
	AutoDebounce  time.Duration
	MinPointsAuto int
}

// Service orchestrates manual and automatic HDBSCAN clustering with distributed locking.
type Service struct {
	store         Store
	intel         intelv1.IntelligenceServiceClient
	rdb           *redis.Client
	hub           *realtime.Hub
	logger        *slog.Logger
	demoMode      bool
	demoCooldown  time.Duration
	autoInterval  time.Duration
	autoMinBatch  int
	autoDebounce  time.Duration
	minPointsAuto int

	mu             sync.Mutex
	localLocks     map[string]struct{}
	pendingCounts  map[string]int
	debounceTimers map[string]*time.Timer
	stopped        bool
	wg             sync.WaitGroup
}

// NewService constructs a Cluster Service.
func NewService(cfg Config) *Service {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.DemoCooldown <= 0 {
		cfg.DemoCooldown = defaultDemoCooldown
	}
	if cfg.AutoMinBatch <= 0 {
		cfg.AutoMinBatch = 5
	}
	if cfg.AutoDebounce <= 0 {
		cfg.AutoDebounce = 15 * time.Second
	}
	if cfg.MinPointsAuto <= 0 {
		cfg.MinPointsAuto = defaultMinPointsAuto
	}
	return &Service{
		store:          cfg.Store,
		intel:          cfg.Intel,
		rdb:            cfg.Redis,
		hub:            cfg.Hub,
		logger:         cfg.Logger,
		demoMode:       cfg.DemoMode,
		demoCooldown:   cfg.DemoCooldown,
		autoInterval:   cfg.AutoInterval,
		autoMinBatch:   cfg.AutoMinBatch,
		autoDebounce:   cfg.AutoDebounce,
		minPointsAuto:  cfg.MinPointsAuto,
		localLocks:     make(map[string]struct{}),
		pendingCounts:  make(map[string]int),
		debounceTimers: make(map[string]*time.Timer),
	}
}

// ReclusterUser acquires a distributed per-user lock, calls py-intel ReclusterItems,
// atomically replaces auto_clusters & item_clusters in one PostgreSQL transaction,
// and publishes a clusters.updated SSE notification.
func (s *Service) ReclusterUser(ctx context.Context, userID string, minClusterSize int32, manual bool) ([]storage.AutoCluster, error) {
	if s.intel == nil {
		return nil, errors.New("py-intel gRPC unavailable")
	}
	if minClusterSize < 2 {
		minClusterSize = 3
	}

	if telemetry.IsEnabled() {
		var span trace.Span
		ctx, span = telemetry.Tracer().Start(ctx, "cluster.recluster_user")
		defer span.End()
	}

	// Enforce gentle cooldown on manual recluster requests in public DEMO_MODE.
	if manual && s.demoMode && s.rdb != nil {
		coolKey := "rv:recluster:demo_cooldown:" + userID
		ok, err := s.rdb.SetNX(ctx, coolKey, "1", s.demoCooldown).Result()
		if err == nil && !ok {
			return nil, ErrReclusterCooldown
		}
	}

	release, err := s.acquireLock(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer release()

	points, err := s.store.ListItemVectorsForClustering(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list item vectors: %w", err)
	}
	if len(points) < int(minClusterSize) {
		clusters, err := s.store.ListClusters(ctx, userID)
		if err != nil {
			return nil, err
		}
		if clusters == nil {
			clusters = []storage.AutoCluster{}
		}
		return clusters, nil
	}

	pbPoints := make([]*intelv1.VectorPoint, 0, len(points))
	for _, pt := range points {
		pbPoints = append(pbPoints, &intelv1.VectorPoint{
			ItemId:    pt.ItemID,
			Vec:       pt.TextVec,
			TitleHint: pt.TitleHint,
		})
	}

	rpcCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := s.intel.ReclusterItems(rpcCtx, &intelv1.ReclusterItemsRequest{
		Points:         pbPoints,
		MinClusterSize: minClusterSize,
	})
	if err != nil {
		return nil, fmt.Errorf("py-intel ReclusterItems: %w", err)
	}

	writes := make([]storage.ClusterWrite, 0, len(resp.GetClusters()))
	for _, c := range resp.GetClusters() {
		writes = append(writes, storage.ClusterWrite{
			Label:       c.GetSuggestedLabel(),
			CentroidVec: c.GetCentroidVec(),
			ItemIDs:     c.GetItemIds(),
		})
	}

	if err := s.store.ReplaceUserClusters(ctx, userID, writes); err != nil {
		return nil, fmt.Errorf("replace user clusters: %w", err)
	}

	clusters, err := s.store.ListClusters(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list updated clusters: %w", err)
	}
	if clusters == nil {
		clusters = []storage.AutoCluster{}
	}

	if s.hub != nil {
		s.hub.Publish(ctx, realtime.Event{
			Type:         "clusters.updated",
			UserID:       userID,
			ClusterCount: len(clusters),
		})
	}

	s.logger.Info("hdbscan auto-clustering updated",
		"user_id", userID,
		"points", len(points),
		"clusters", len(clusters),
		"manual", manual,
	)
	return clusters, nil
}

// RecordIngested notifies the coordinator that a worker finished indexing ready items for userID.
// Once enough items accumulate (AutoMinBatch), a debounced background recluster runs automatically.
func (s *Service) RecordIngested(userID string, count int) {
	if userID == "" || count <= 0 {
		return
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.pendingCounts[userID] += count
	if s.pendingCounts[userID] < s.autoMinBatch {
		s.mu.Unlock()
		return
	}
	if existing, ok := s.debounceTimers[userID]; ok {
		existing.Stop()
	}
	s.debounceTimers[userID] = time.AfterFunc(s.autoDebounce, func() {
		s.mu.Lock()
		delete(s.debounceTimers, userID)
		if s.stopped {
			s.mu.Unlock()
			return
		}
		delete(s.pendingCounts, userID)
		s.wg.Add(1)
		s.mu.Unlock()
		defer s.wg.Done()

		bgCtx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		if _, err := s.ReclusterUser(bgCtx, userID, 3, false); err != nil && !errors.Is(err, ErrReclusterInProgress) {
			s.logger.Warn("auto-recluster after batch failed", "user_id", userID, "error", err)
		}
	})
	s.mu.Unlock()
}

// RunAutoLoop periodically checks for users whose embeddings outpaced their last clustering run.
func (s *Service) RunAutoLoop(ctx context.Context) {
	defer s.Shutdown()
	if s.autoInterval <= 0 {
		<-ctx.Done()
		return
	}
	s.logger.Info("auto-cluster periodic loop started", "interval", s.autoInterval.String())
	ticker := time.NewTicker(s.autoInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runSweep(ctx)
		}
	}
}

func (s *Service) runSweep(ctx context.Context) {
	if telemetry.IsEnabled() {
		var span trace.Span
		ctx, span = telemetry.Tracer().Start(ctx, "cluster.periodic_sweep")
		defer span.End()
	}
	users, err := s.store.ListUsersNeedingRecluster(ctx, s.minPointsAuto, 24*time.Hour)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("list users needing recluster failed", "error", err)
		}
		return
	}
	for _, uid := range users {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.ReclusterUser(ctx, uid, 3, false); err != nil && !errors.Is(err, ErrReclusterInProgress) {
			s.logger.Warn("periodic auto-recluster failed", "user_id", uid, "error", err)
		}
	}
}

// Shutdown cancels pending debounce timers and waits for in-flight background recluster tasks.
func (s *Service) Shutdown() {
	s.mu.Lock()
	s.stopped = true
	for k, t := range s.debounceTimers {
		t.Stop()
		delete(s.debounceTimers, k)
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// DemoCooldownSeconds returns the configured cooldown duration in seconds (for Retry-After header).
func (s *Service) DemoCooldownSeconds() int {
	secs := int(s.demoCooldown.Seconds())
	if secs < 1 {
		return 60
	}
	return secs
}

func (s *Service) acquireLock(ctx context.Context, userID string) (func(), error) {
	if s.rdb != nil {
		lockKey := "rv:lock:recluster:" + userID
		token := uuid.NewString()
		ok, err := s.rdb.SetNX(ctx, lockKey, token, lockTTL).Result()
		switch {
		case err != nil:
			s.logger.Warn("redis recluster lock error; falling back to local lock", "error", err)
		case !ok:
			return nil, ErrReclusterInProgress
		default:
			return func() {
				unlockCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_ = unlockScript.Run(unlockCtx, s.rdb, []string{lockKey}, token).Err()
			}, nil
		}
	}

	s.mu.Lock()
	if _, held := s.localLocks[userID]; held {
		s.mu.Unlock()
		return nil, ErrReclusterInProgress
	}
	s.localLocks[userID] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.localLocks, userID)
		s.mu.Unlock()
	}, nil
}

// ReclusterMetricAttributes attaches span attributes when tracing is enabled.
func ReclusterMetricAttributes(userID string, points, clusters int) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("recall.user_id", userID),
		attribute.Int("recall.points", points),
		attribute.Int("recall.clusters", clusters),
	}
}
