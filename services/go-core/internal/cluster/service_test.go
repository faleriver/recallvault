package cluster

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"google.golang.org/grpc"
)

type fakeClusterStore struct {
	mu          sync.Mutex
	points      []storage.VectorPointRow
	clusters    []storage.AutoCluster
	replaceCall int
}

func (f *fakeClusterStore) ListItemVectorsForClustering(_ context.Context, _ string) ([]storage.VectorPointRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storage.VectorPointRow(nil), f.points...), nil
}

func (f *fakeClusterStore) ReplaceUserClusters(_ context.Context, _ string, writes []storage.ClusterWrite) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaceCall++
	f.clusters = make([]storage.AutoCluster, 0, len(writes))
	for i, w := range writes {
		f.clusters = append(f.clusters, storage.AutoCluster{
			ID:        "cluster-" + string(rune('a'+i)),
			Label:     w.Label,
			ItemCount: len(w.ItemIDs),
			UpdatedAt: time.Now(),
		})
	}
	return nil
}

func (f *fakeClusterStore) ListClusters(_ context.Context, _ string) ([]storage.AutoCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storage.AutoCluster(nil), f.clusters...), nil
}

func (f *fakeClusterStore) ListUsersNeedingRecluster(_ context.Context, _ int, _ time.Duration) ([]string, error) {
	return []string{"u-auto"}, nil
}

type fakeIntelClient struct {
	intelv1.IntelligenceServiceClient
	started chan struct{}
	release chan struct{}
	calls   int
	mu      sync.Mutex
}

func (f *fakeIntelClient) ReclusterItems(_ context.Context, in *intelv1.ReclusterItemsRequest, _ ...grpc.CallOption) (*intelv1.ReclusterItemsResponse, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.release != nil {
		<-f.release
	}
	ids := make([]string, 0, len(in.GetPoints()))
	for _, p := range in.GetPoints() {
		ids = append(ids, p.GetItemId())
	}
	return &intelv1.ReclusterItemsResponse{
		Clusters: []*intelv1.ClusterAssignment{
			{
				ClusterIndex:   0,
				SuggestedLabel: "PostgreSQL / pgvector / HNSW",
				ItemIds:        ids,
				CentroidVec:    []float32{0.5, 0.5},
			},
		},
	}, nil
}

func makePoints(n int) []storage.VectorPointRow {
	out := make([]storage.VectorPointRow, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, storage.VectorPointRow{
			ItemID:    "item-" + string(rune('0'+i)),
			TitleHint: "pgvector HNSW note",
			TextVec:   []float32{0.6, 0.8},
		})
	}
	return out
}

func TestReclusterLockPreventsConcurrentRunAndPublishesSSE(t *testing.T) {
	t.Parallel()

	store := &fakeClusterStore{points: makePoints(4)}
	intel := &fakeIntelClient{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	hub := realtime.NewHub(nil, nil)
	sub, unsub := hub.Subscribe("user-1")
	defer unsub()

	svc := NewService(Config{
		Store: store,
		Intel: intel,
		Hub:   hub,
	})

	errCh := make(chan error, 1)
	go func() {
		_, err := svc.ReclusterUser(context.Background(), "user-1", 3, true)
		errCh <- err
	}()

	<-intel.started

	// Concurrent second call for the same user MUST fail fast with ErrReclusterInProgress
	if _, err := svc.ReclusterUser(context.Background(), "user-1", 3, true); !errors.Is(err, ErrReclusterInProgress) {
		t.Fatalf("expected ErrReclusterInProgress, got %v", err)
	}

	close(intel.release)
	if err := <-errCh; err != nil {
		t.Fatalf("first ReclusterUser failed: %v", err)
	}

	select {
	case evt := <-sub.Ch:
		if evt.Type != "clusters.updated" || evt.ClusterCount != 1 {
			t.Fatalf("unexpected SSE event: %+v", evt)
		}
	case <-time.After(time.Second):
		t.Fatal("expected clusters.updated SSE event")
	}
}

func TestRecordIngestedAutoTriggersDebouncedRecluster(t *testing.T) {
	t.Parallel()

	store := &fakeClusterStore{points: makePoints(6)}
	intel := &fakeIntelClient{}
	hub := realtime.NewHub(nil, nil)
	sub, unsub := hub.Subscribe("user-batch")
	defer unsub()

	svc := NewService(Config{
		Store:        store,
		Intel:        intel,
		Hub:          hub,
		AutoMinBatch: 3,
		AutoDebounce: 40 * time.Millisecond,
	})
	defer svc.Shutdown()

	svc.RecordIngested("user-batch", 2)
	time.Sleep(60 * time.Millisecond)
	store.mu.Lock()
	if store.replaceCall != 0 {
		store.mu.Unlock()
		t.Fatalf("expected 0 auto-reclusters before threshold, got %d", store.replaceCall)
	}
	store.mu.Unlock()

	svc.RecordIngested("user-batch", 1) // reaches threshold=3 -> debounced auto-recluster fires!
	select {
	case evt := <-sub.Ch:
		if evt.Type != "clusters.updated" || evt.ClusterCount != 1 {
			t.Fatalf("unexpected auto-recluster SSE event: %+v", evt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-recluster after batch ingestion")
	}
}
