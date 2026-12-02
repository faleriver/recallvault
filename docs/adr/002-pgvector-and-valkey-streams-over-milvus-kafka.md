# ADR-002: PostgreSQL (`pgvector`) and Valkey Streams Over Dedicated Vector DBs and Kafka

- **Status**: Accepted
- **Date**: 2026-11-29
- **Decision Makers**: RecallVault Core Engineering

## Context

RecallVault requires three storage and messaging capabilities on a **2C4G single-node host** (`< 1 GiB` total compressed image pull, `< 600 MiB` idle RAM):

1. **Bilingual (ZH + EN) Full-Text Search** over titles, OCR output, sanitized webpage text, and code identifiers (`ECONNREFUSED`, `err_connection_reset`, `NullPointerException`).
2. **Filtered Dual-Space Vector Recall** combining 384-dim semantic text embeddings (`multilingual-e5-small`) and 768-dim cross-modal visual-text embeddings (`SigLIP 2`), scoped strictly by `user_id` plus optional `kind` and `link_status` filters.
3. **Priority-Aware Async Ingestion Queue** separating interactive single captures (`< 2 s` P95 target) from high-volume folder/bookmark imports, with crash recovery, dead-letter auditing, rate limiting, and real-time SSE fan-out.

Deploying Elasticsearch + Milvus + Kafka would add 3–5 JVM/distributed processes, consume `> 3 GiB` RAM before ingesting a single item, introduce dual-write consistency bugs between relational metadata and vector indexes, and violate our single-node operational budget.

## Decision

We consolidate relational metadata, bilingual FTS, and dual-space HNSW vector indexing into **PostgreSQL 16 (`pgvector 0.8.7`)**, and consolidate queueing, crash recovery, rate limiting, distributed locks, and SSE fan-out into **Valkey 8** (`valkey:8-alpine`, `192 MiB` `--maxmemory`, `noeviction`, AOF persistence).

### 1. Bilingual FTS Without External Analyzers

Stock PostgreSQL's `to_tsvector('simple', ...)` fails on unsegmented Chinese because it treats entire CJK sentences as single tokens. Rather than maintaining custom C Postgres extensions (`zhparser`/`pg_jieba`), Go runs a pure-Go bilingual tokenizer (`services/go-core/internal/ingest/tokenizer.go`) identically on write and query:

- Emits overlapping CJK bigrams (e.g., `"数据库连接"` -> `数据 据库 库连 连接`).
- Preserves exact ASCII/code identifiers while also splitting `snake_case`, `kebab-case`, and `camelCase` sub-tokens.
- Writes space-separated tokens into `item_contents.fts_tokens`, materialized by a `STORED` generated `TSVECTOR` column indexed with `GIN` (`idx_item_contents_fts`).
- Strips hostile `tsquery` operators (`!`, `(`, `)`, `:`, `*`, `'`, `"`) in `BuildTSQuery`.

### 2. Filtered HNSW With Per-Transaction Iterative Scan and Rank-Only RRF

Standard HNSW post-filtering suffers recall starvation when selective predicates (`user_id`, `kind`, `link_status`) discard most graph neighbors. We address this with three schema and query invariants (`migrations/000001_init.sql`, `internal/search/searcher.go`):

- **Denormalized `user_id` + Partial HNSW Indexes**: `item_embeddings` stores `user_id`, `text_vec VECTOR(384)`, and `image_vec VECTOR(768)` with separate partial HNSW indexes (`WHERE text_vec IS NOT NULL`, `WHERE image_vec IS NOT NULL`).
- **Dedicated Short Read-Only Transaction per Vector Channel**: In Go's parallel 3-way `errgroup` recall, each vector goroutine opens its own `pgx.ReadOnly` transaction and executes `SET LOCAL hnsw.iterative_scan = 'relaxed_order'` (supported in `pgvector >= 0.8.0`) before `ORDER BY e.<col> <=> $4 LIMIT 50`. Using per-goroutine `SET LOCAL` guarantees transaction-scoped isolation across pooled connections.
- **Modality-Normalized Reciprocal Rank Fusion (`k = 60`)**: SigLIP 2 is trained with a sigmoid contrastive loss rather than softmax InfoNCE; strong cross-modal matches sit at **`0.10–0.17` cosine similarity** (whereas E5-Small matches sit at `0.80–0.88`). Furthermore, our 40-query offline IR ablation (`benchmarks/eval/`) uncovered a classic **sparse-modality presence bias** in naive 3-way additive RRF: because only screenshots carry `image_vec` while notes/webpages have `image_vec IS NULL`, unconditionally adding a third RRF channel (`w_img = 0.9`) gave unrelated screenshots a free `+0.0148` bonus that outranked `#1` text notes (crashing Chinese paraphrase `nDCG@10` from `0.771` to `0.167`). Combining semantic channels via **Modality-Normalized RRF** (`rrf_fts + max(rrf_text, rrf_img) + 0.15 * min(rrf_text, rrf_img)`) with a low noise-floor gate (`MinImageCosineSim = 0.08`, top-10 visual candidates) eliminates presence bias while retaining multimodal agreement boosts.
- **Query Embedding LRU+TTL Cache & Cold-Model Graceful Degradation**: Interactive `Cmd+K` caches normalized query vectors in a bounded concurrency-safe LRU+TTL cache (`256` entries, `5m` TTL, cutting repeat searches from `56 ms` to `2 ms`) and enforces a `380 ms` deadline on `py-intel.EncodeQuery`. On timeout (e.g., after 10-minute idle model unload), Go immediately returns `search_mode: "fts_degraded"` while spawning **at most one** detached background warmup goroutine (`atomic.Bool` CAS), preventing repeated 380 ms client cancellations from starving model load.

### 3. Valkey Streams Dual-Priority Queues Over Kafka

`services/go-core/internal/queue/streams.go` uses Valkey 8 Streams with a single shared consumer group (`cg:workers`):

- **Two Priority Streams**: `stream:ingest:realtime` (interactive screenshots, `Alt+S`, paste) is drained strictly ahead of `stream:ingest:bulk` (folder drops, `bookmarks.html` imports).
- **Adaptive RSS Backpressure**: Before reading `stream:ingest:bulk`, Go Worker polls `py-intel.GetWorkerTelemetry`; if subprocess tree RSS exceeds `1250 MiB`, bulk polling pauses while `stream:ingest:realtime` stays responsive.
- **Crash Recovery & Poison-Pill Isolation**: Workers periodically invoke `XAUTOCLAIM` (`min_idle = 30 s`) to reclaim orphaned Pending Entry List (PEL) jobs left by crashed peers. After 3 failed attempts, items move to `stream:ingest:dlq` and `ingest_jobs.status = 'dlq'` with `XAck`.
- **Same Valkey Instance, Zero Extra Brokers**: Atomic Lua sliding-window rate limiting (`internal/queue/ratelimit.go`), HDBSCAN distributed mutex (`rv:lock:recluster:<user_id>`), and cross-instance SSE Pub/Sub fan-out reuse the same `valkey:8-alpine` process.

## Empirical Evidence

All metrics measured directly in this repository (`benchmarks/onnx/spike_baseline.json`, `benchmarks/k6/`, and live stack telemetry):

- **SigLIP 2 vs. E5-Small Cosine Calibration** (`benchmarks/onnx/spike_baseline.json`):
  - E5-Small cross-lingual (ZH query -> EN error log): **`0.8608`** vs. unrelated **`0.7280`**.
  - SigLIP 2 EN (`"dark terminal error screenshot with red border"`): **`0.1734`** vs. unrelated **`0.0232`** (**7.5x margin**).
  - SigLIP 2 ZH (`"蓝天黄太阳绿草地"`): **`0.1048`** vs. unrelated **`0.0291`** (**3.6x margin**).
- **Live Bilingual Hybrid Search (`benchmarks/k6/search_hybrid.js`, 85 items, 4 VUs, 526 requests)**:
  - **`14.94 QPS`**, **`0.00%` error rate**, **`100.0%` `mode=hybrid`** (`526/526`, zero FTS degradation once warm).
  - End-to-end HTTP latency: **P50 `200.09 ms`**, **P95 `226.42 ms`**, **P99 `239.11 ms`** (Go server P50 `195 ms`, P95 `221 ms`, P99 `233.75 ms`; single-request warm EN search `66–68 ms`, ZH search `168 ms`).
  - Cold-start resilience verified live: first request after 10-minute idle unload returned `search_mode: "fts_degraded"` in `391 ms` while detached background warmup completed in `~4.1 s`.
- **Offline IR Retrieval Quality & Ablation (`benchmarks/eval/results.json`, 40 bilingual queries / 85 items)**:
  - `fts_only`: `Hit@1 = 0.250`, `MRR@10 = 0.250`, `nDCG@10 = 0.231`.
  - `e5_text_only`: `Hit@1 = 0.550`, `MRR@10 = 0.687`, `nDCG@10 = 0.726`.
  - `fts_plus_e5`: `Hit@1 = 0.575`, `MRR@10 = 0.700`, `nDCG@10 = 0.739`.
  - Naive 3-way additive RRF (pre-fix): `nDCG@10 = 0.576` (`semantic_paraphrase_zh` crashed to `0.167`).
  - **Production Modality-Normalized RRF (`k = 60`)**: **`Hit@1 = 0.650`**, **`Recall@10 = 0.856`**, **`MRR@10 = 0.745`**, **`nDCG@10 = 0.765`** (`exact_code_error` `nDCG@10 = 0.992`, `visual_and_multimodal` `nDCG@10 = 0.943`, `semantic_paraphrase_zh` `0.712`); `k = 60` beat both `k = 20` (`0.761`) and `k = 100` (`0.725`).
- **`pgvector` 10k → 100k Scale-Out Benchmark (`benchmarks/scale/results.json`, 384d, 10% tenant selectivity, 2C4G `384 MiB` PG cap)**:
  - **10k vectors**: HNSW `19.5 MiB`, build `0.67 s`, filtered P50/P95/P99 **`0.64 / 0.96 / 1.17 ms`**, Recall@10 **`96.5%`**.
  - **50k vectors**: HNSW `97.7 MiB` (> `maintenance_work_mem=64MB`), build `12.82 s`, filtered P50/P95/P99 **`4.10 / 7.81 / 11.11 ms`**, Recall@10 **`90.5%`**.
  - **100k vectors**: HNSW `195.3 MiB` (> `shared_buffers=128MB`), build `87.46 s`, filtered P50/P95/P99 **`53.03 / 62.05 / 63.83 ms`** (unfiltered P95 `1.96 ms`), Recall@10 **`86.5%`**.
- **Resource Footprint** (`deploy/docker-compose.yml`):
  - `pgvector/pgvector:pg16` idle RAM: **`30.67 MiB`** (`153.1 MiB` compressed pull); `valkey:8-alpine` idle RAM: **`5.57 MiB`** (`16.6 MiB` compressed pull).
  - Concurrent `XAUTOCLAIM` recovery, DLQ routing, and atomic Lua rate-limit enforcement verified under `CGO_ENABLED=1 go test -race` and live `k6` burst testing.

## Trade-offs & Migration Thresholds

### Trade-offs Accepted

- **CJK Bigram Index Size**: Overlapping bigrams produce ~2x more lexemes per Chinese paragraph than morphological segmentation and can introduce rare cross-word boundary false positives. In practice, RRF fusion with E5-Small (`384d`) demotes bigram-only false hits well below true semantic matches, while eliminating native C tokenizer deployment risk.
- **HNSW Memory Residency in PostgreSQL**: pgvector HNSW graphs perform best when hot graph pages stay in `shared_buffers` / OS page cache. On 2C4G (`shared_buffers=128MB`), up to ~50k–100k personal items fit comfortably; beyond that, index build time and RAM pressure rise noticeably.
- **Valkey Streams Retention Semantics**: Unlike Kafka, Valkey Streams are RAM-backed (bounded by `192 MiB` `maxmemory`) and lack multi-consumer independent log replay across days. RecallVault only requires work-queue delivery (`cg:workers`), short-lived PEL recovery, and a small DLQ; durable audit history lives in PostgreSQL `ingest_jobs`.

### Quantified Migration Thresholds

| Subsystem | Stay on Current Design | Migrate When Exceeding | Target Architecture |
| :--- | :--- | :--- | :--- |
| **Vector Search (`pgvector`)** | `< 200,000` vectors per node (`< 1.5 GiB` HNSW graph RAM), single-digit to low-tens QPS | `> 500,000` vectors, `> 100` concurrent search QPS, or HNSW P99 recall latency `> 150 ms` on Postgres | Dedicated vector engine (**Qdrant** or **Milvus**) fed asynchronously via transactional outbox from Go Worker |
| **Full-Text Search (PG GIN)** | `< 500,000` documents, personal/team vaults | `> 1,000,000` documents, complex faceted aggregations, or need for custom synonyms/BM25 field boosting | **Meilisearch** or **OpenSearch** synchronized via Go Worker |
| **Queueing (Valkey Streams)** | `< 2,000` ingest msgs/sec, transient work queue (`< 100k` backlog), single consumer group | `> 10,000` msgs/sec, multi-day replayable event log, or multiple independent downstream analytical consumers | **NATS JetStream** or **Kafka/Redpanda** replacing `queue.StreamsQueue` behind Go's queue interface |
