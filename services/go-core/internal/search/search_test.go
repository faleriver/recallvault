package search

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/google/uuid"
	"google.golang.org/grpc"
)

func TestFuseRRF(t *testing.T) {
	t.Parallel()

	// Item B hits all 3 channels; Item A hits only FTS rank 1; Item C hits only visual rank 1.
	fused := FuseRRF(
		[]string{"A", "B", "D"},
		[]string{"B", "E"},
		[]string{"C", "B"},
		DefaultRRFWeights,
		DefaultRRFK,
	)
	if len(fused) != 5 {
		t.Fatalf("expected 5 fused items, got %d", len(fused))
	}
	if fused[0].ItemID != "B" {
		t.Fatalf("expected multi-channel item B to rank #1, got %+v", fused)
	}
	if len(fused[0].MatchedSources) != 3 {
		t.Fatalf("expected 3 matched sources for B, got %v", fused[0].MatchedSources)
	}
}

func TestFuseRRFModalityNormalizedPreventsPresenceBias(t *testing.T) {
	t.Parallel()

	// Pure-text query scenario: text-only note "Note1" ranks #1 in text_vec (no image_vec).
	// Unrelated screenshot "ShotNoise" ranks #25 in text_vec and #1 in image_vec (sparse modality).
	textRank := make([]string, 25)
	textRank[0] = "Note1"
	for i := 1; i < 24; i++ {
		textRank[i] = "Other" + string(rune('A'+i))
	}
	textRank[24] = "ShotNoise"

	// Modality-normalized RRF MUST keep #1 text note above unrelated #25 screenshot.
	fused := FuseRRF(nil, textRank, []string{"ShotNoise"}, DefaultRRFWeights, DefaultRRFK)
	if fused[0].ItemID != "Note1" {
		t.Fatalf("modality-normalized RRF allowed sparse-modality hijack: got #1=%s (score=%.5f) vs Note1", fused[0].ItemID, fused[0].Score)
	}

	// Contrast: naive additive RRF DOES exhibit sparse-modality presence bias.
	naive := FuseNaiveAdditiveRRF(nil, textRank, []string{"ShotNoise"}, RRFWeights{FTS: 1.2, Text: 1.0, Image: 0.9}, DefaultRRFK)
	if naive[0].ItemID != "ShotNoise" {
		t.Fatalf("expected naive baseline to demonstrate presence bias, got #1=%s", naive[0].ItemID)
	}

	// Multimodal agreement scenario: screenshot ranks #2 in text_vec AND #1 in image_vec -> wins #1.
	agreed := FuseRRF(nil, []string{"Note1", "ShotMatch"}, []string{"ShotMatch"}, DefaultRRFWeights, DefaultRRFK)
	if agreed[0].ItemID != "ShotMatch" {
		t.Fatalf("expected multimodal agreement ShotMatch to rank #1, got %+v", agreed)
	}
}

func TestQueryEmbeddingCacheLRUTTLAndIsolation(t *testing.T) {
	t.Parallel()

	now := time.Now()
	c := newQueryEmbeddingCache(2, 5*time.Minute)
	c.now = func() time.Time { return now }

	tv := []float32{0.1, 0.2}
	iv := []float32{0.3, 0.4}
	c.Put("  PostgreSQL Timeout ", tv, iv)
	// Mutate caller slice to verify copy isolation
	tv[0] = 9.9

	gotT, gotI, ok := c.Get("postgresql timeout")
	if !ok || gotT[0] != 0.1 || gotI[1] != 0.4 {
		t.Fatalf("expected isolated cache hit, got ok=%v tv=%v iv=%v", ok, gotT, gotI)
	}

	c.Put("q2", []float32{2}, nil)
	// Touch q1 so q2 becomes LRU, then insert q3 -> q2 must be evicted
	if _, _, ok := c.Get("postgresql timeout"); !ok {
		t.Fatal("expected q1 hit")
	}
	c.Put("q3", []float32{3}, nil)
	if _, _, ok := c.Get("q2"); ok {
		t.Fatal("expected LRU entry q2 to be evicted")
	}
	if c.Len() != 2 {
		t.Fatalf("expected capacity 2, got %d", c.Len())
	}

	// Advance past TTL -> entries expire lazily
	now = now.Add(6 * time.Minute)
	if _, _, ok := c.Get("q3"); ok {
		t.Fatal("expected expired entry q3 to miss")
	}
}

type slowWarmupIntelMock struct {
	intelv1.IntelligenceServiceClient
	delay            time.Duration
	warmupCalls      atomic.Int32
	warmupFinishedCh chan struct{}
}

func (m *slowWarmupIntelMock) EncodeQuery(
	ctx context.Context,
	in *intelv1.EncodeQueryRequest,
	_ ...grpc.CallOption,
) (*intelv1.EncodeQueryResponse, error) {
	if in.GetQuery() == "warmup" {
		m.warmupCalls.Add(1)
	}
	select {
	case <-time.After(m.delay):
		if in.GetQuery() == "warmup" {
			select {
			case m.warmupFinishedCh <- struct{}{}:
			default:
			}
		}
		return &intelv1.EncodeQueryResponse{
			TextVec:  make([]float32, 384),
			ImageVec: make([]float32, 768),
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestSearchDegradesGracefullyToFTSAndRunsDetachedWarmup(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := storage.OpenPool(ctx, dbURL)
	if err != nil {
		t.Skipf("postgres unavailable for search degradation test: %v", err)
	}
	defer pool.Close()

	repo := storage.NewRepo(pool)
	user, err := repo.CreateUser(ctx, "search_deg_"+uuid.NewString()[:8], "hash", "admin", false)
	if err != nil {
		t.Fatalf("create test user: %v", err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, "DELETE FROM users WHERE id = $1", user.ID)
	}()

	title := "数据库连接超时排查记录"
	body := "PostgreSQL ECONNREFUSED on port 5432"
	hash := uuid.NewString() + uuid.NewString()
	hash = hash[:64]
	item, _, err := repo.CreateOrGetItem(ctx, storage.CreateItemParams{
		UserID:         user.ID,
		Kind:           "note",
		SourceChannel:  "web_drop",
		Title:          title,
		ContentHash:    hash,
		CleanMarkdown:  body,
		SummarySnippet: body,
		FTSTokens:      ingest.TokenizeBilingual(title + " " + body),
	}, 1)
	if err != nil {
		t.Fatalf("CreateOrGetItem: %v", err)
	}

	mockIntel := &slowWarmupIntelMock{
		delay:            350 * time.Millisecond,
		warmupFinishedCh: make(chan struct{}, 1),
	}
	// Interactive encode timeout (80ms) < mock delay (350ms) -> must degrade cleanly & warm in background!
	searcher := NewSearcher(repo, mockIntel, 80*time.Millisecond, nil)

	start := time.Now()
	resp, err := searcher.Search(ctx, QueryParams{
		UserID: user.ID,
		Query:  "数据库连接",
		Limit:  10,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Search error: %v", err)
	}
	if resp.SearchMode != ModeFTSDegraded || !resp.DegradedFTSOnly {
		t.Fatalf("expected fts_degraded mode, got mode=%q degraded=%v", resp.SearchMode, resp.DegradedFTSOnly)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("degraded search blocked too long: %v", elapsed)
	}
	if len(resp.Hits) != 1 || resp.Hits[0].Item.ID != item.ID {
		t.Fatalf("expected FTS hit %s, got %+v", item.ID, resp.Hits)
	}

	// Verify detached background warmup finished cleanly without being cancelled!
	select {
	case <-mockIntel.warmupFinishedCh:
		if mockIntel.warmupCalls.Load() != 1 {
			t.Fatalf("expected exactly 1 deduplicated warmup call, got %d", mockIntel.warmupCalls.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("detached background warmup did not complete")
	}
}
