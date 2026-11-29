# AGENTS.md — RecallVault Engineering Constitution

RecallVault is a privacy-first, zero-manual-organization personal fragment memory & anti-rot knowledge vault built as a self-hosted open-source product targeting **2C4G single-node deployment** (`docker compose up -d` in <30s, <1 GB image pull, <600 MB idle RAM, offline-capable).

## Three-Runtime Physical Boundaries (Strict Redlines)

1. **Control Plane & Heavy Interactive Web (`apps/web`, Next.js / TypeScript / React)**
   - Owns UI, 60fps virtualized masonry feed, `Cmd+K` hybrid search UI, RSC sanitized reader + Shiki code highlighting (0 KB client parsing bundle), `next/og` public collection share cards, HttpOnly session auth, and 30-second HMAC short-ticket issuance.
   - **REDLINE**: NEVER proxy large file uploads, image/thumbnail binary streams, or long-lived SSE connections through Next.js. All `/direct/*` traffic routes via Caddy straight to `go-core`.

2. **Data Plane & Concurrency Hub (`services/go-core`, Pure Go `CGO_ENABLED=0`)**
   - Owns multi-channel ingestion gateway, SHA-256 deduplication, `singleflight` URL fetching (with SSRF protection), bounded goroutine pool thumbnail transcoding, Valkey/Redis Streams dual-priority queues (`stream:ingest:realtime` & `stream:ingest:bulk`) + DLQ + Lua rate limiting, PostgreSQL hybrid search (FTS + 2-vector HNSW + RRF fusion), SSE fan-out with slow-client eviction, dead-link checker, and standalone `recall-agent` local screenshot watcher daemon.
   - Single binary dual mode: `--mode=all` (default 2C4G single-container) and `--mode=gateway | worker` (cluster split).
   - Go Worker is the **sole consumer** of Redis Streams and **sole writer** to PostgreSQL core business tables.
   - **REDLINE**: NEVER run deep learning inference in Go or link C/C++ vision libraries via CGo. `CGO_ENABLED=0` is mandatory for both `server` and `recall-agent`.

3. **Local Intelligence Pool (`services/py-intel`, Python 3.12 + gRPC + ONNX Runtime CPU)**
   - Stateless gRPC compute service invoked by Go Worker (`AnalyzeBatch`, `EncodeQuery`, `ReclusterItems`, `GetWorkerTelemetry`).
   - Runs RapidOCR (ZH+EN), `multilingual-e5-small` (384-dim, `"query: "` / `"passage: "` prefixes), SigLIP 2 cross-modal vision+text (768-dim), and `scikit-learn` HDBSCAN auto-clustering.
   - Dynamic micro-batching (`max_batch=16`, `max_wait=15ms`), lazy model loading (never block container startup healthcheck), and **10-minute idle unload via isolated worker subprocess (`multiprocessing` spawn)** so Linux OS reclaims 100% of RSS memory (avoiding glibc malloc arena retention).
   - **REDLINE**: NEVER expose public ports, NEVER consume Redis Streams directly, and NEVER write directly to PostgreSQL business tables.

## Infrastructure & Non-Goals

- **Allowed infra ONLY**: PostgreSQL 16 (`pgvector`), Valkey/Redis 8, Caddy 2.
- **FORBIDDEN**: Kafka, Elasticsearch, Milvus, MinIO, PyTorch/CUDA in production images, external commercial LLM APIs, CGo, OS accessibility/screen-recording hooks.

## Critical Engineering Safeguards

- **Chinese + English Full-Text Search**: Never rely on raw `to_tsvector('simple', raw_chinese)`. Go MUST tokenize `title + ocr_text + clean_markdown` (CJK bigrams + EN/code identifier splitting) into `item_contents.fts_tokens`, queried with the identical tokenizer.
- **pgvector Filtered HNSW**: Always denormalize `user_id` into `item_embeddings`, use partial HNSW indexes (`WHERE text_vec IS NOT NULL` / `WHERE image_vec IS NOT NULL`), and set `SET LOCAL hnsw.iterative_scan = 'relaxed_order'` inside search transactions.
- **Cold-Model Graceful Degradation**: If `py-intel` is warming up models or times out (>300ms on interactive search), Go MUST degrade gracefully to FTS-only results rather than failing `Cmd+K`.
- **gRPC Batch Sizing**: Resize analysis images in Go Worker to max 1600px JPEG (~120 KB) before `AnalyzeBatch`, and configure gRPC `MaxRecvMsgSize = 32 MiB`.
- **Security**:
  - Enforce SSRF IP filtering (block loopback/RFC1918/link-local/metadata IPs after DNS resolution) + 10 MB body cap on all outbound URL fetches and dead-link checks.
  - Strictly sanitize captured webpage DOM HTML on the server and serve raw attachments with `X-Content-Type-Options: nosniff`.
- **Python Environment**: Pin Python **3.12** via `uv` (`services/py-intel/.python-version` and `python:3.12-slim` in Dockerfile). Avoid system Python 3.14.

## Monorepo Layout & Commands

- `apps/web` — Next.js App Router frontend & BFF
- `apps/extension` — Manifest V3 browser extension (`Alt+S` DOM snapshot)
- `services/go-core` — Go core server + `recall-agent` + embedded SQL migrations
- `services/py-intel` — Python gRPC + ONNX Runtime inference engine
- `proto/` — `intel/v1/intel.proto` (gRPC) & `openapi/v1/api.yaml` (REST/SSE)
- `deploy/` — `docker-compose.yml`, `docker-compose.cluster.yml`, `Caddyfile`, `install.sh`
- `benchmarks/` — `k6/`, `pprof/`, `onnx/`
- `docs/adr/` — 4 English Architecture Decision Records

Common verification commands:
- `make proto` — Lint and regenerate Go & Python gRPC bindings from `proto/intel/v1/intel.proto`
- `make build-go` — Build static Go binaries with `CGO_ENABLED=0`
- `make test-go` — Run pure `CGO_ENABLED=0 go test` + `CGO_ENABLED=1 go test -race`
- `make lint-go` — Run `golangci-lint run ./...` in `services/go-core`
- `make test-py` — Run `uv run pytest` in `services/py-intel`
- `make lint-py` — Run `uv run ruff check .` in `services/py-intel`

## Confirmed Implementation Decisions

- **Go Module**: `services/go-core/go.mod` uses `module github.com/faleriver/recallvault/services/go-core`. Generated gRPC package: `github.com/faleriver/recallvault/services/go-core/gen/intel/v1;intelv1`.
- **Thumbnails**: Pure Go only (`CGO_ENABLED=0`). Decode JPEG/PNG/WebP (`golang.org/x/image/webp`), resize via `golang.org/x/image/draw`, and encode 480px thumbnails as pure Go JPEG (quality 82). Do NOT use CGo or WASM WebP.
- **Cross-Modal Model**: Use `onnx-community/siglip2-base-patch16-224-ONNX` (768-dim bilingual EN/ZH). Load `vision_model_quantized.onnx` (NEVER `vision_model_int8.onnx` due to CPU EP ConvInteger incompatibility) and quantized text encoder. `item_embeddings.image_vec` MUST be `VECTOR(768)` and `intel.proto` `image_vec` is 768-dim.
- **Auth & First-Run**: Single local admin account (Argon2id) created via First-Run Setup Wizard (keeping `user_id` on all tables for future multi-tenancy). Support revocable PAT tokens (`rv_pat_` prefix, SHA-256 hashed in DB) for `recall-agent` and browser extension. Support optional 1-click loading of 80 bilingual demo items, plus a `DEMO_MODE=true` env flag for zero-login public sandbox hosting.
