package search

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/metrics"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/jackc/pgx/v5"
	pgvec "github.com/pgvector/pgvector-go"
	"golang.org/x/sync/errgroup"
)

const (
	// ModeHybrid indicates all available channels (FTS + 384d text + 768d SigLIP 2) fused via RRF.
	ModeHybrid = "hybrid"
	// ModeFTSDegraded indicates py-intel was cold/unavailable and Go returned immediate FTS results.
	ModeFTSDegraded = "fts_degraded"
)

// QueryParams filters and bounds a Cmd+K hybrid search request.
type QueryParams struct {
	UserID     string
	Query      string
	Kind       string
	LinkStatus string
	Limit      int
}

// Hit represents one ranked result returned to the Cmd+K command palette.
type Hit struct {
	Item             storage.ItemSummary `json:"item"`
	Score            float64             `json:"score"`
	MatchedSources   []string            `json:"matched_sources"`
	HighlightSnippet string              `json:"highlight_snippet"`
}

// Response is the JSON payload returned by GET /api/v1/search.
type Response struct {
	Query           string `json:"query"`
	SearchMode      string `json:"search_mode"` // "hybrid" | "fts_degraded"
	DegradedFTSOnly bool   `json:"degraded_fts_only"`
	CacheHit        bool   `json:"cache_hit,omitempty"`
	LatencyMS       int64  `json:"latency_ms"`
	Hits            []Hit  `json:"hits"`
}

// Searcher executes parallel 3-way hybrid retrieval with per-goroutine read-only pgvector transactions,
// a bounded LRU+TTL query embedding cache, and non-blocking cold-model background warmup on timeout.
type Searcher struct {
	repo          *storage.Repo
	intel         intelv1.IntelligenceServiceClient
	encodeTimeout time.Duration
	logger        *slog.Logger
	warmupRunning atomic.Bool
	embedCache    *queryEmbeddingCache
}

// NewSearcher initializes a hybrid Searcher.
func NewSearcher(
	repo *storage.Repo,
	intel intelv1.IntelligenceServiceClient,
	encodeTimeout time.Duration,
	logger *slog.Logger,
) *Searcher {
	if encodeTimeout <= 0 {
		encodeTimeout = 380 * time.Millisecond
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Searcher{
		repo:          repo,
		intel:         intel,
		encodeTimeout: encodeTimeout,
		logger:        logger,
		embedCache:    newQueryEmbeddingCache(defaultQueryCacheCapacity, defaultQueryCacheTTL),
	}
}

// QueryCacheLen returns the number of cached query embeddings for Prometheus telemetry.
func (s *Searcher) QueryCacheLen() int {
	if s == nil || s.embedCache == nil {
		return 0
	}
	return s.embedCache.Len()
}

// Search runs FTS + 384d text_vec + 768d image_vec recall in parallel and fuses via RRF (k=60).
// If py-intel EncodeQuery exceeds encodeTimeout (e.g. cold model reload), Go returns immediate
// FTS-only results with search_mode="fts_degraded" while triggering ONE detached background warmup.
func (s *Searcher) Search(ctx context.Context, p QueryParams) (Response, error) {
	t0 := time.Now()
	q := strings.TrimSpace(p.Query)
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 30
	}
	if q == "" {
		return Response{
			Query:      q,
			SearchMode: ModeHybrid,
			Hits:       []Hit{},
		}, nil
	}

	var textVec []float32
	var imageVec []float32
	searchMode := ModeHybrid
	degraded := false
	cacheHit := false

	if s.intel == nil {
		searchMode = ModeFTSDegraded
		degraded = true
	} else if s.embedCache != nil {
		if tv, iv, ok := s.embedCache.Get(q); ok {
			textVec = tv
			imageVec = iv
			cacheHit = true
		}
	}

	if s.intel != nil && !cacheHit {
		encCtx, cancel := context.WithTimeout(ctx, s.encodeTimeout)
		encResp, err := s.intel.EncodeQuery(encCtx, &intelv1.EncodeQueryRequest{
			Query:             q,
			IncludeImageSpace: true,
		})
		cancel()
		if err != nil {
			s.logger.Warn("py-intel EncodeQuery degraded to FTS-only", "timeout", s.encodeTimeout, "error", err)
			searchMode = ModeFTSDegraded
			degraded = true
			// Launch one detached background warmup so repeated 380ms cancellations never starve model loading.
			s.triggerBackgroundWarmup()
		} else {
			textVec = encResp.GetTextVec()
			imageVec = encResp.GetImageVec()
			if s.embedCache != nil {
				s.embedCache.Put(q, textVec, imageVec)
			}
		}
	}

	const candidateLimit = 50
	var ftsIDs, textIDs, imageIDs []string

	eg, gCtx := errgroup.WithContext(ctx)

	// Channel 1: Bilingual FTS (pure Go tokenized query matching fts_document GIN index)
	eg.Go(func() error {
		ids, err := s.recallFTS(gCtx, p.UserID, q, p.Kind, p.LinkStatus, candidateLimit)
		if err != nil {
			return fmt.Errorf("fts recall: %w", err)
		}
		ftsIDs = ids
		return nil
	})

	// Channel 2: 384-dim text_vec HNSW inside its OWN short read-only transaction with SET LOCAL iterative_scan
	if len(textVec) > 0 {
		eg.Go(func() error {
			ids, err := s.recallVector(gCtx, "text_vec", p.UserID, textVec, p.Kind, p.LinkStatus, candidateLimit, -1.0)
			if err != nil {
				return fmt.Errorf("text_vec recall: %w", err)
			}
			textIDs = ids
			return nil
		})
	}

	// Channel 3: 768-dim SigLIP 2 image_vec HNSW inside its OWN short read-only transaction with SET LOCAL iterative_scan
	// Uses low noise-floor gate (MinImageCosineSim=0.08) + capped candidate depth + modality-normalized RRF.
	if len(imageVec) > 0 {
		eg.Go(func() error {
			ids, err := s.recallVector(gCtx, "image_vec", p.UserID, imageVec, p.Kind, p.LinkStatus, MaxImageCandidates, MinImageCosineSim)
			if err != nil {
				return fmt.Errorf("image_vec recall: %w", err)
			}
			imageIDs = ids
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return Response{}, err
	}

	fused := FuseRRF(ftsIDs, textIDs, imageIDs, DefaultRRFWeights, DefaultRRFK)
	if len(fused) > p.Limit {
		fused = fused[:p.Limit]
	}

	idsToHydrate := make([]string, len(fused))
	for i, c := range fused {
		idsToHydrate[i] = c.ItemID
	}

	itemsByID, err := s.repo.GetItemsByIDs(ctx, p.UserID, idsToHydrate)
	if err != nil {
		return Response{}, fmt.Errorf("hydrate search hits: %w", err)
	}

	hits := make([]Hit, 0, len(fused))
	for _, c := range fused {
		item, ok := itemsByID[c.ItemID]
		if !ok {
			continue
		}
		sources := c.MatchedSources
		// Enrich "fts" badge with "ocr" if the matched item actually carries OCR text.
		if containsStr(sources, "fts") && strings.TrimSpace(item.OCRTextPreview) != "" {
			sources = append(append([]string(nil), sources...), "ocr")
		}
		snippet := item.SummarySnippet
		if snippet == "" {
			snippet = item.OCRTextPreview
		}
		hits = append(hits, Hit{
			Item:             item,
			Score:            c.Score,
			MatchedSources:   sources,
			HighlightSnippet: snippet,
		})
	}

	elapsed := time.Since(t0)
	metrics.Default.ObserveSearch(searchMode, cacheHit, elapsed)

	return Response{
		Query:           q,
		SearchMode:      searchMode,
		DegradedFTSOnly: degraded,
		CacheHit:        cacheHit,
		LatencyMS:       elapsed.Milliseconds(),
		Hits:            hits,
	}, nil
}

func (s *Searcher) recallFTS(ctx context.Context, userID, rawQuery, kind, linkStatus string, limit int) ([]string, error) {
	tsq := ingest.BuildTSQuery(rawQuery)
	if tsq == "" {
		return nil, nil
	}
	rows, err := s.repo.Pool().Query(ctx, `
		SELECT i.id::text
		FROM item_contents c
		JOIN items i ON i.id = c.item_id
		WHERE i.user_id = $1
		  AND ($2 = '' OR i.kind = $2)
		  AND ($3 = '' OR i.link_status = $3)
		  AND c.fts_document @@ to_tsquery('simple', $4)
		ORDER BY ts_rank_cd(c.fts_document, to_tsquery('simple', $4)) DESC, i.created_at DESC
		LIMIT $5
	`, userID, kind, linkStatus, tsq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// recallVector executes a filtered pgvector HNSW query inside its OWN dedicated short read-only
// transaction so `SET LOCAL hnsw.iterative_scan = 'relaxed_order'` is guaranteed active and scoped.
func (s *Searcher) recallVector(
	ctx context.Context,
	column string,
	userID string,
	vec []float32,
	kind string,
	linkStatus string,
	limit int,
	minCosineSim float64,
) ([]string, error) {
	if column != "text_vec" && column != "image_vec" {
		return nil, fmt.Errorf("invalid vector column %q", column)
	}

	tx, err := s.repo.Pool().BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin vector read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Mandatory per-transaction pgvector 0.8+ iterative scan for filtered HNSW queries.
	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = 'relaxed_order'"); err != nil {
		return nil, fmt.Errorf("set hnsw.iterative_scan: %w", err)
	}

	querySQL := fmt.Sprintf(`
		SELECT e.item_id::text, 1.0 - (e.%s <=> $4) AS cos_sim
		FROM item_embeddings e
		JOIN items i ON i.id = e.item_id
		WHERE e.user_id = $1
		  AND e.%s IS NOT NULL
		  AND ($2 = '' OR i.kind = $2)
		  AND ($3 = '' OR i.link_status = $3)
		ORDER BY e.%s <=> $4
		LIMIT $5
	`, column, column, column)

	rows, err := tx.Query(ctx, querySQL, userID, kind, linkStatus, pgvec.NewVector(vec), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		var sim float64
		if err := rows.Scan(&id, &sim); err != nil {
			return nil, err
		}
		if minCosineSim > -1.0 && sim < minCosineSim {
			continue
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Searcher) triggerBackgroundWarmup() {
	if s.intel == nil || !s.warmupRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.warmupRunning.Store(false)
		warmCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		s.logger.Info("starting detached background py-intel model warmup")
		if _, err := s.intel.EncodeQuery(warmCtx, &intelv1.EncodeQueryRequest{
			Query:             "warmup",
			IncludeImageSpace: true,
		}); err != nil {
			s.logger.Warn("background py-intel warmup failed", "error", err)
			return
		}
		s.logger.Info("background py-intel model warmup complete")
	}()
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}
