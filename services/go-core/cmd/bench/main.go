// Command bench runs reproducible offline IR retrieval evaluations (ablation study)
// and isolated pgvector HNSW scale benchmarks (10k / 100k vectors) using RecallVault's
// exact production tokenizer, SQL queries, gRPC client, and RRF fusion implementation.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/search"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	pgvec "github.com/pgvector/pgvector-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bench <ir-eval|pgvector-scale> [flags]")
		os.Exit(2)
	}
	sub := os.Args[1]
	var err error
	switch sub {
	case "ir-eval":
		err = runIREval(os.Args[2:])
	case "pgvector-scale":
		err = runPgvectorScale(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q (want ir-eval | pgvector-scale)\n", sub)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench %s failed: %v\n", sub, err)
		os.Exit(1)
	}
}

type evalQuerySpec struct {
	ID                    string   `json:"id"`
	Category              string   `json:"category"`
	Query                 string   `json:"query"`
	RelevantTitlePrefixes []string `json:"relevant_title_prefixes"`
}

type metricSummary struct {
	Queries  int     `json:"queries"`
	HitAt1   float64 `json:"hit_at_1"`
	Recall5  float64 `json:"recall_at_5"`
	Recall10 float64 `json:"recall_at_10"`
	MRR10    float64 `json:"mrr_at_10"`
	NDCG10   float64 `json:"ndcg_at_10"`
}

type evalReport struct {
	Timestamp     string                              `json:"timestamp"`
	CorpusItems   int                                 `json:"corpus_items"`
	TotalQueries  int                                 `json:"total_queries"`
	Overall       map[string]metricSummary            `json:"overall"`
	ByCategory    map[string]map[string]metricSummary `json:"by_category"`
	RRFKAblation  map[string]metricSummary            `json:"rrf_k_ablation"`
	AvgEncodeMS   float64                             `json:"avg_encode_ms"`
	QueryTimings  map[string]float64                  `json:"avg_query_ms_by_channel"`
	PerQueryDebug []map[string]any                    `json:"per_query_debug,omitempty"`
}

func runIREval(args []string) error {
	fs := flag.NewFlagSet("ir-eval", flag.ExitOnError)
	dbURL := fs.String("db", "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable", "PostgreSQL DSN")
	grpcAddr := fs.String("grpc", "127.0.0.1:50051", "py-intel gRPC address")
	queriesPath := fs.String("queries", "../../benchmarks/eval/eval_queries.json", "path to eval_queries.json")
	outPath := fs.String("out", "../../benchmarks/eval/results.json", "output JSON path")
	// Pick the user with the most embedded items (or specified username).
	username := fs.String("username", "", "optional username to evaluate (defaults to user with most embedded items)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rawQueries, err := os.ReadFile(*queriesPath)
	if err != nil {
		return fmt.Errorf("read queries: %w", err)
	}
	var specs []evalQuerySpec
	if err := json.Unmarshal(rawQueries, &specs); err != nil {
		return fmt.Errorf("parse queries: %w", err)
	}

	ctx := context.Background()
	pool, err := storage.OpenPool(ctx, *dbURL)
	if err != nil {
		return fmt.Errorf("open postgres: %w", err)
	}
	defer pool.Close()

	var userID string
	var corpusCount int
	if strings.TrimSpace(*username) != "" {
		err = pool.QueryRow(ctx, `
			SELECT u.id::text, count(i.id)
			FROM users u
			JOIN items i ON i.user_id = u.id
			WHERE u.username = $1
			GROUP BY u.id
		`, strings.TrimSpace(*username)).Scan(&userID, &corpusCount)
	} else {
		err = pool.QueryRow(ctx, `
			SELECT user_id::text, count(*)
			FROM items
			GROUP BY user_id
			ORDER BY count(*) DESC
			LIMIT 1
		`).Scan(&userID, &corpusCount)
	}
	if err != nil {
		return fmt.Errorf("find target user: %w", err)
	}

	rows, err := pool.Query(ctx, `SELECT id::text, title FROM items WHERE user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("load corpus items: %w", err)
	}
	type corpusDoc struct {
		ID    string
		Title string
	}
	var docs []corpusDoc
	titleByID := make(map[string]string, corpusCount)
	for rows.Next() {
		var d corpusDoc
		if err := rows.Scan(&d.ID, &d.Title); err != nil {
			rows.Close()
			return err
		}
		docs = append(docs, d)
		titleByID[d.ID] = d.Title
	}
	rows.Close()

	conn, err := grpc.NewClient(
		*grpcAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(32<<20)),
	)
	if err != nil {
		return fmt.Errorf("dial py-intel: %w", err)
	}
	defer func() { _ = conn.Close() }()
	intel := intelv1.NewIntelligenceServiceClient(conn)

	// Warm up both E5 and SigLIP 2 text encoders once before timing.
	warmCtx, warmCancel := context.WithTimeout(ctx, 2*time.Minute)
	if _, err := intel.EncodeQuery(warmCtx, &intelv1.EncodeQueryRequest{
		Query:             "warmup",
		IncludeImageSpace: true,
	}); err != nil {
		warmCancel()
		return fmt.Errorf("warmup EncodeQuery: %w", err)
	}
	warmCancel()

	type vecHit struct {
		ID  string
		Sim float64
	}
	type queryChannels struct {
		spec      evalQuerySpec
		relevant  map[string]struct{}
		ftsIDs    []string
		textIDs   []string
		imageHits []vecHit
	}

	var evaluated []queryChannels
	var sumEncodeMS, sumFTSMS, sumTextMS, sumImageMS float64

	for _, sp := range specs {
		rel := make(map[string]struct{})
		for _, doc := range docs {
			for _, prefix := range sp.RelevantTitlePrefixes {
				if strings.HasPrefix(doc.Title, prefix) {
					rel[doc.ID] = struct{}{}
					break
				}
			}
		}
		if len(rel) == 0 {
			return fmt.Errorf("query %s (%q) matched 0 ground-truth docs for prefixes %v", sp.ID, sp.Query, sp.RelevantTitlePrefixes)
		}

		tEnc := time.Now()
		encCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		encResp, err := intel.EncodeQuery(encCtx, &intelv1.EncodeQueryRequest{
			Query:             sp.Query,
			IncludeImageSpace: true,
		})
		cancel()
		if err != nil {
			return fmt.Errorf("EncodeQuery %s: %w", sp.ID, err)
		}
		sumEncodeMS += float64(time.Since(tEnc).Microseconds()) / 1000.0

		tFTS := time.Now()
		ftsIDs, err := evalRecallFTS(ctx, pool, userID, sp.Query, 50)
		if err != nil {
			return fmt.Errorf("FTS %s: %w", sp.ID, err)
		}
		sumFTSMS += float64(time.Since(tFTS).Microseconds()) / 1000.0

		tText := time.Now()
		textHits, err := evalRecallVec(ctx, pool, "text_vec", userID, encResp.GetTextVec(), 50)
		if err != nil {
			return fmt.Errorf("text_vec %s: %w", sp.ID, err)
		}
		sumTextMS += float64(time.Since(tText).Microseconds()) / 1000.0
		textIDs := make([]string, len(textHits))
		for i, h := range textHits {
			textIDs[i] = h.ID
		}

		tImg := time.Now()
		imgHits, err := evalRecallVec(ctx, pool, "image_vec", userID, encResp.GetImageVec(), 50)
		if err != nil {
			return fmt.Errorf("image_vec %s: %w", sp.ID, err)
		}
		sumImageMS += float64(time.Since(tImg).Microseconds()) / 1000.0
		typedImgHits := make([]vecHit, len(imgHits))
		for i, h := range imgHits {
			typedImgHits[i] = vecHit(h)
		}

		evaluated = append(evaluated, queryChannels{
			spec:      sp,
			relevant:  rel,
			ftsIDs:    ftsIDs,
			textIDs:   textIDs,
			imageHits: typedImgHits,
		})
	}

	// Inspect real SigLIP 2 cosine similarity distribution across visual vs non-visual categories.
	var visTopSims, nonVisTopSims []float64
	for _, q := range evaluated {
		if len(q.imageHits) == 0 {
			continue
		}
		if q.spec.Category == "visual_and_multimodal" {
			visTopSims = append(visTopSims, q.imageHits[0].Sim)
		} else {
			nonVisTopSims = append(nonVisTopSims, q.imageHits[0].Sim)
		}
	}
	fmt.Printf("SigLIP 2 top-1 cosine sim: visual P50=%.4f (min=%.4f max=%.4f) | non-visual P50=%.4f (min=%.4f max=%.4f)\n",
		percentile(visTopSims, 50), percentile(visTopSims, 1), percentile(visTopSims, 100),
		percentile(nonVisTopSims, 50), percentile(nonVisTopSims, 1), percentile(nonVisTopSims, 100))

	filterImg := func(hits []vecHit, minSim float64, maxK int) []string {
		out := make([]string, 0, min(len(hits), maxK))
		for _, h := range hits {
			if h.Sim < minSim {
				break
			}
			out = append(out, h.ID)
			if len(out) >= maxK {
				break
			}
		}
		return out
	}

	strategies := map[string]func(q queryChannels) []string{
		"fts_only":     func(q queryChannels) []string { return q.ftsIDs },
		"e5_text_only": func(q queryChannels) []string { return q.textIDs },
		"siglip2_visual_only": func(q queryChannels) []string {
			return filterImg(q.imageHits, -1.0, 50)
		},
		"fts_plus_e5": func(q queryChannels) []string {
			return candidateIDs(search.FuseRRF(q.ftsIDs, q.textIDs, nil, search.DefaultRRFWeights, search.DefaultRRFK))
		},
		"hybrid_uncalibrated_baseline": func(q queryChannels) []string {
			return candidateIDs(search.FuseNaiveAdditiveRRF(q.ftsIDs, q.textIDs, filterImg(q.imageHits, -1.0, 50), search.RRFWeights{FTS: 1.2, Text: 1.0, Image: 0.9}, search.DefaultRRFK))
		},
		"hybrid_rrf_all": func(q queryChannels) []string {
			return candidateIDs(search.FuseRRF(q.ftsIDs, q.textIDs, filterImg(q.imageHits, search.MinImageCosineSim, search.MaxImageCandidates), search.DefaultRRFWeights, search.DefaultRRFK))
		},
	}

	overall := make(map[string]metricSummary, len(strategies))
	byCat := make(map[string]map[string]metricSummary)

	for name, rankFn := range strategies {
		var allAcc accMetrics
		catAcc := make(map[string]*accMetrics)
		for _, q := range evaluated {
			ranked := rankFn(q)
			m := scoreQuery(ranked, q.relevant)
			allAcc.add(m)
			if catAcc[q.spec.Category] == nil {
				catAcc[q.spec.Category] = &accMetrics{}
			}
			catAcc[q.spec.Category].add(m)
		}
		overall[name] = allAcc.finalize()
		for cat, ca := range catAcc {
			if byCat[cat] == nil {
				byCat[cat] = make(map[string]metricSummary)
			}
			byCat[cat][name] = ca.finalize()
		}
	}

	kAblation := make(map[string]metricSummary)
	for _, kVal := range []float64{20, 60, 100} {
		var acc accMetrics
		for _, q := range evaluated {
			ranked := candidateIDs(search.FuseRRF(q.ftsIDs, q.textIDs, filterImg(q.imageHits, search.MinImageCosineSim, search.MaxImageCandidates), search.DefaultRRFWeights, kVal))
			acc.add(scoreQuery(ranked, q.relevant))
		}
		kAblation[fmt.Sprintf("k=%d", int(kVal))] = acc.finalize()
	}

	nQ := float64(len(evaluated))
	report := evalReport{
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		CorpusItems:  len(docs),
		TotalQueries: len(evaluated),
		Overall:      overall,
		ByCategory:   byCat,
		RRFKAblation: kAblation,
		AvgEncodeMS:  round2(sumEncodeMS / nQ),
		QueryTimings: map[string]float64{
			"fts_ms":      round2(sumFTSMS / nQ),
			"text_vec_ms": round2(sumTextMS / nQ),
			"img_vec_ms":  round2(sumImageMS / nQ),
		},
	}

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, encoded, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", *outPath, err)
	}

	fmt.Printf("Offline IR Eval complete (%d queries over %d items) -> %s\n", len(evaluated), len(docs), *outPath)
	for _, key := range []string{"fts_only", "siglip2_visual_only", "e5_text_only", "fts_plus_e5", "hybrid_uncalibrated_baseline", "hybrid_rrf_all"} {
		m := overall[key]
		fmt.Printf("  %-28s Hit@1=%.3f  Recall@5=%.3f  Recall@10=%.3f  MRR@10=%.3f  nDCG@10=%.3f\n",
			key, m.HitAt1, m.Recall5, m.Recall10, m.MRR10, m.NDCG10)
	}
	return nil
}

type scoredVecHit struct {
	ID  string
	Sim float64
}

func evalRecallFTS(ctx context.Context, pool *pgxpool.Pool, userID, rawQuery string, limit int) ([]string, error) {
	tsq := ingest.BuildTSQuery(rawQuery)
	if tsq == "" {
		return nil, nil
	}
	rows, err := pool.Query(ctx, `
		SELECT i.id::text
		FROM item_contents c
		JOIN items i ON i.id = c.item_id
		WHERE i.user_id = $1
		  AND c.fts_document @@ to_tsquery('simple', $2)
		ORDER BY ts_rank_cd(c.fts_document, to_tsquery('simple', $2)) DESC, i.created_at DESC
		LIMIT $3
	`, userID, tsq, limit)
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

func evalRecallVec(ctx context.Context, pool *pgxpool.Pool, col, userID string, vec []float32, limit int) ([]scoredVecHit, error) {
	if len(vec) == 0 {
		return nil, nil
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = 'relaxed_order'"); err != nil {
		return nil, err
	}
	qSQL := fmt.Sprintf(`
		SELECT item_id::text, 1.0 - (%s <=> $2) AS cos_sim
		FROM item_embeddings
		WHERE user_id = $1 AND %s IS NOT NULL
		ORDER BY %s <=> $2
		LIMIT $3
	`, col, col, col)
	rows, err := tx.Query(ctx, qSQL, userID, pgvec.NewVector(vec), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []scoredVecHit
	for rows.Next() {
		var h scoredVecHit
		if err := rows.Scan(&h.ID, &h.Sim); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = tx.Commit(ctx)
	return hits, nil
}

func candidateIDs(in []search.RankedCandidate) []string {
	out := make([]string, len(in))
	for i, c := range in {
		out[i] = c.ItemID
	}
	return out
}

type queryScore struct {
	hit1     float64
	recall5  float64
	recall10 float64
	mrr10    float64
	ndcg10   float64
}

func scoreQuery(ranked []string, rel map[string]struct{}) queryScore {
	if len(rel) == 0 {
		return queryScore{}
	}
	var qs queryScore
	if len(ranked) > 0 {
		if _, ok := rel[ranked[0]]; ok {
			qs.hit1 = 1
		}
	}
	hits5 := 0
	hits10 := 0
	dcg := 0.0
	for i, id := range ranked {
		if i >= 10 {
			break
		}
		if _, ok := rel[id]; ok {
			if i < 5 {
				hits5++
			}
			hits10++
			if qs.mrr10 == 0 {
				qs.mrr10 = 1.0 / float64(i+1)
			}
			dcg += 1.0 / math.Log2(float64(i+2))
		}
	}
	denom5 := float64(min(len(rel), 5))
	denom10 := float64(min(len(rel), 10))
	qs.recall5 = float64(hits5) / denom5
	qs.recall10 = float64(hits10) / denom10

	idcg := 0.0
	for i := 0; i < min(len(rel), 10); i++ {
		idcg += 1.0 / math.Log2(float64(i+2))
	}
	if idcg > 0 {
		qs.ndcg10 = dcg / idcg
	}
	return qs
}

type accMetrics struct {
	n        int
	hit1     float64
	recall5  float64
	recall10 float64
	mrr10    float64
	ndcg10   float64
}

func (a *accMetrics) add(q queryScore) {
	a.n++
	a.hit1 += q.hit1
	a.recall5 += q.recall5
	a.recall10 += q.recall10
	a.mrr10 += q.mrr10
	a.ndcg10 += q.ndcg10
}

func (a *accMetrics) finalize() metricSummary {
	if a.n == 0 {
		return metricSummary{}
	}
	f := float64(a.n)
	return metricSummary{
		Queries:  a.n,
		HitAt1:   round4(a.hit1 / f),
		Recall5:  round4(a.recall5 / f),
		Recall10: round4(a.recall10 / f),
		MRR10:    round4(a.mrr10 / f),
		NDCG10:   round4(a.ndcg10 / f),
	}
}

type scaleTierResult struct {
	Vectors              int     `json:"vectors"`
	Tenants              int     `json:"tenants"`
	FilterSelectivityPct float64 `json:"filter_selectivity_pct"`
	CopyLoadSec          float64 `json:"copy_load_sec"`
	HNSWBuildSec         float64 `json:"hnsw_build_sec"`
	TableSizeMiB         float64 `json:"table_size_mib"`
	HNSWIndexSizeMiB     float64 `json:"hnsw_index_size_mib"`
	FilteredP50MS        float64 `json:"filtered_p50_ms"`
	FilteredP95MS        float64 `json:"filtered_p95_ms"`
	FilteredP99MS        float64 `json:"filtered_p99_ms"`
	UnfilteredP50MS      float64 `json:"unfiltered_p50_ms"`
	UnfilteredP95MS      float64 `json:"unfiltered_p95_ms"`
	RecallAt10Filtered   float64 `json:"recall_at_10_filtered"`
}

type scaleReport struct {
	Timestamp  string            `json:"timestamp"`
	Dimensions int               `json:"dimensions"`
	HNSWParams string            `json:"hnsw_params"`
	ScanMode   string            `json:"scan_mode"`
	Tiers      []scaleTierResult `json:"tiers"`
}

func runPgvectorScale(args []string) error {
	fs := flag.NewFlagSet("pgvector-scale", flag.ExitOnError)
	dbURL := fs.String("db", "postgres://recall:recall_dev_pass@127.0.0.1:5432/recall?sslmode=disable", "PostgreSQL DSN")
	sizesFlag := fs.String("sizes", "10000,100000", "comma-separated vector counts to benchmark")
	outPath := fs.String("out", "../../benchmarks/scale/results.json", "output JSON path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var sizes []int
	for _, part := range strings.Split(*sizesFlag, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil || v <= 0 {
			return fmt.Errorf("invalid size %q", part)
		}
		sizes = append(sizes, v)
	}

	ctx := context.Background()
	pool, err := storage.OpenPool(ctx, *dbURL)
	if err != nil {
		return fmt.Errorf("open postgres: %w", err)
	}
	defer pool.Close()

	const dims = 384
	const tenants = 10 // 10% tenant selectivity to stress filtered iterative_scan

	report := scaleReport{
		Timestamp:  time.Now().UTC().Format(time.RFC3339),
		Dimensions: dims,
		HNSWParams: "m=16, ef_construction=64, vector_cosine_ops",
		ScanMode:   "SET LOCAL hnsw.iterative_scan = 'relaxed_order'",
	}

	rng := rand.New(rand.NewSource(42))

	for _, nVecs := range sizes {
		schema := "bench_scale_tmp"
		_, _ = pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
			return fmt.Errorf("create temp schema: %w", err)
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(`
			CREATE TABLE %s.vecs (
				id INT PRIMARY KEY,
				tenant_id INT NOT NULL,
				vec vector(%d) NOT NULL
			)
		`, schema, dims)); err != nil {
			return fmt.Errorf("create temp table: %w", err)
		}

		// Bulk load clustered+noisy unit vectors via binary COPY in chunks of 5,000.
		tCopy := time.Now()
		centroids := make([][]float32, 32)
		for c := range centroids {
			centroids[c] = randomUnitVec(rng, dims)
		}
		const chunkSize = 5000
		for start := 0; start < nVecs; start += chunkSize {
			end := min(start+chunkSize, nVecs)
			rows := make([][]any, 0, end-start)
			for i := start; i < end; i++ {
				// Use sigma=0.05 across 384 dims (noise L2 norm ~0.98) to model realistic clustered embeddings
				// rather than isotropic high-dimensional white noise.
				v := perturbUnitVec(rng, centroids[i%len(centroids)], 0.05)
				rows = append(rows, []any{i + 1, (i % tenants) + 1, pgvec.NewVector(v)})
			}
			_, err := pool.CopyFrom(
				ctx,
				pgx.Identifier{schema, "vecs"},
				[]string{"id", "tenant_id", "vec"},
				pgx.CopyFromRows(rows),
			)
			if err != nil {
				return fmt.Errorf("copy chunk %d: %w", start, err)
			}
		}
		copySec := time.Since(tCopy).Seconds()

		// Build exact production HNSW index (m=16, ef_construction=64) + tenant btree.
		tIdx := time.Now()
		if _, err := pool.Exec(ctx, fmt.Sprintf(`
			CREATE INDEX idx_bench_hnsw ON %s.vecs
			USING hnsw (vec vector_cosine_ops) WITH (m = 16, ef_construction = 64)
		`, schema)); err != nil {
			return fmt.Errorf("create hnsw index (%d): %w", nVecs, err)
		}
		idxSec := time.Since(tIdx).Seconds()
		_, _ = pool.Exec(ctx, fmt.Sprintf("ANALYZE %s.vecs", schema))

		var tableBytes, idxBytes int64
		_ = pool.QueryRow(ctx, fmt.Sprintf("SELECT pg_relation_size('%s.vecs'), pg_relation_size('%s.idx_bench_hnsw')", schema, schema)).Scan(&tableBytes, &idxBytes)

		// Prepare 100 query vectors.
		const numQueries = 100
		qVecs := make([]pgvec.Vector, numQueries)
		for i := 0; i < numQueries; i++ {
			qVecs[i] = pgvec.NewVector(perturbUnitVec(rng, centroids[i%len(centroids)], 0.05))
		}

		// Warmup 10 queries.
		for i := 0; i < 10; i++ {
			_, _ = benchVecQuery(ctx, pool, schema, qVecs[i], 1, true, 50)
		}

		// Measure 100 filtered iterative_scan queries (10% selectivity) + 100 unfiltered.
		filteredLat := make([]float64, 0, numQueries)
		unfilteredLat := make([]float64, 0, numQueries)
		for i := 0; i < numQueries; i++ {
			t0 := time.Now()
			if _, err := benchVecQuery(ctx, pool, schema, qVecs[i], (i%tenants)+1, true, 50); err != nil {
				return err
			}
			filteredLat = append(filteredLat, float64(time.Since(t0).Microseconds())/1000.0)

			t1 := time.Now()
			if _, err := benchVecQuery(ctx, pool, schema, qVecs[i], 0, false, 50); err != nil {
				return err
			}
			unfilteredLat = append(unfilteredLat, float64(time.Since(t1).Microseconds())/1000.0)
		}

		// Compute Recall@10 vs exact brute-force scan across 20 filtered queries.
		const recallSamples = 20
		var recallSum float64
		for i := 0; i < recallSamples; i++ {
			tenant := (i % tenants) + 1
			approx, err := benchVecQuery(ctx, pool, schema, qVecs[i], tenant, true, 10)
			if err != nil {
				return err
			}
			exact, err := benchExactQuery(ctx, pool, schema, qVecs[i], tenant, 10)
			if err != nil {
				return err
			}
			exactSet := make(map[int]struct{}, len(exact))
			for _, id := range exact {
				exactSet[id] = struct{}{}
			}
			hits := 0
			for _, id := range approx {
				if _, ok := exactSet[id]; ok {
					hits++
				}
			}
			recallSum += float64(hits) / float64(max(1, len(exact)))
		}

		tier := scaleTierResult{
			Vectors:              nVecs,
			Tenants:              tenants,
			FilterSelectivityPct: 100.0 / float64(tenants),
			CopyLoadSec:          round2(copySec),
			HNSWBuildSec:         round2(idxSec),
			TableSizeMiB:         round2(float64(tableBytes) / (1024 * 1024)),
			HNSWIndexSizeMiB:     round2(float64(idxBytes) / (1024 * 1024)),
			FilteredP50MS:        round2(percentile(filteredLat, 50)),
			FilteredP95MS:        round2(percentile(filteredLat, 95)),
			FilteredP99MS:        round2(percentile(filteredLat, 99)),
			UnfilteredP50MS:      round2(percentile(unfilteredLat, 50)),
			UnfilteredP95MS:      round2(percentile(unfilteredLat, 95)),
			RecallAt10Filtered:   round4(recallSum / float64(recallSamples)),
		}
		report.Tiers = append(report.Tiers, tier)
		fmt.Printf("Scale %d vecs: build=%.2fs table=%.1fMiB hnsw=%.1fMiB filtered P50=%.2fms P95=%.2fms P99=%.2fms Recall@10=%.4f\n",
			tier.Vectors, tier.HNSWBuildSec, tier.TableSizeMiB, tier.HNSWIndexSizeMiB,
			tier.FilteredP50MS, tier.FilteredP95MS, tier.FilteredP99MS, tier.RecallAt10Filtered)

		_, _ = pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	}

	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, encoded, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", *outPath, err)
	}
	fmt.Printf("Scale benchmark complete -> %s\n", *outPath)
	return nil
}

func benchVecQuery(ctx context.Context, pool *pgxpool.Pool, schema string, q pgvec.Vector, tenant int, filtered bool, limit int) ([]int, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = 'relaxed_order'"); err != nil {
		return nil, err
	}
	var rows pgx.Rows
	if filtered {
		rows, err = tx.Query(ctx, fmt.Sprintf(`
			SELECT id FROM %s.vecs
			WHERE tenant_id = $1
			ORDER BY vec <=> $2
			LIMIT $3
		`, schema), tenant, q, limit)
	} else {
		rows, err = tx.Query(ctx, fmt.Sprintf(`
			SELECT id FROM %s.vecs
			ORDER BY vec <=> $1
			LIMIT $2
		`, schema), q, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, 0, limit)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	_ = tx.Commit(ctx)
	return out, rows.Err()
}

func benchExactQuery(ctx context.Context, pool *pgxpool.Pool, schema string, q pgvec.Vector, tenant int, limit int) ([]int, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL enable_indexscan = off; SET LOCAL enable_bitmapscan = off;"); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(`
		SELECT id FROM %s.vecs
		WHERE tenant_id = $1
		ORDER BY vec <=> $2
		LIMIT $3
	`, schema), tenant, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, 0, limit)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	_ = tx.Commit(ctx)
	return out, rows.Err()
}

func randomUnitVec(rng *rand.Rand, dims int) []float32 {
	v := make([]float32, dims)
	var sumSq float64
	for i := 0; i < dims; i++ {
		x := rng.NormFloat64()
		v[i] = float32(x)
		sumSq += x * x
	}
	norm := float32(math.Sqrt(sumSq))
	if norm == 0 {
		norm = 1
	}
	for i := range v {
		v[i] /= norm
	}
	return v
}

func perturbUnitVec(rng *rand.Rand, base []float32, noise float64) []float32 {
	v := make([]float32, len(base))
	var sumSq float64
	for i, b := range base {
		x := float64(b) + rng.NormFloat64()*noise
		v[i] = float32(x)
		sumSq += x * x
	}
	norm := float32(math.Sqrt(sumSq))
	if norm == 0 {
		norm = 1
	}
	for i := range v {
		v[i] /= norm
	}
	return v
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(math.Ceil((p/100.0)*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
