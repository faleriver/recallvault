# RecallVault Implementation Progress

## Completed Milestones

### Step 0 — Foundation, Contracts, Schema & Day-1 ONNX Spike (`fbabb88`)
- Initialized Git monorepo, `AGENTS.md` (with all 4 confirmed implementation decisions), `.vscode/`, `Makefile`, and GitHub Actions CI.
- Locked cross-language contracts:
  - `proto/intel/v1/intel.proto` (`buf lint` 0 issues; generated Go & Python gRPC stubs; 384-dim E5 + 768-dim SigLIP 2 + centroid vectors + full worker telemetry).
  - `proto/openapi/v1/api.yaml` (Auth/Setup/Demo, `rv_pat_` PATs, 30s HMAC short tickets, direct file/URL/DOM/bookmark ingest, SSE, hybrid search, clusters, public collections).
- Verified `services/go-core/migrations/000001_init.sql` idempotently against live PostgreSQL 16 + `pgvector 0.8.7` (`SET LOCAL hnsw.iterative_scan = 'relaxed_order'` confirmed) and Valkey 8 (`PONG`).
- Verified `CGO_ENABLED=0` static Go binaries (`server`, `recall-agent`), `go test -race`, and `golangci-lint v2` (0 issues).

---

### Step 1a — `services/py-intel` Complete Local ONNX Intelligence Service
Implemented full stateless async gRPC inference pool in `services/py-intel/`:
- **Config & Dual-Cap Dynamic Micro-Batcher** (`app/config.py`, `app/batcher.py`):
  - Enforces split batch limits: `TEXT_MAX_BATCH=16` and `VISION_MAX_BATCH=4` with `15ms` coalescing window so concurrent high-resolution screenshots never OOM a 2C4G container.
  - Per-item error isolation inside batches (corrupt image does not fail healthy batch items).
- **Pipelines** (`app/pipelines/`):
  - `ocr.py`: RapidOCR (ZH+EN) with mandatory **1600px longest-edge proportional downscaling** and explicit `intra_op_num_threads=2, inter_op_num_threads=1` (fixing RapidOCR's default `-1` thread explosion).
  - `embed.py`:
    - `multilingual-e5-small` (`Xenova/multilingual-e5-small`, `onnx/model_quantized.onnx`, 384-dim, mandatory `"passage: "` / `"query: "` prefixes).
    - `SigLIP 2` (`onnx-community/siglip2-base-patch16-224-ONNX`, `onnx/vision_model_quantized.onnx` + `onnx/text_model_quantized.onnx`, 768-dim bilingual EN/ZH; runtime guardrail forbids `vision_model_int8.onnx`).
    - Replaced HuggingFace `tokenizers` JSON parsing (`50 MB` disk, `559 MB` peak / `362 MB` resident RAM) with native C++ `sentencepiece` binary models (`9.3 MB` disk, `83.7 MB` RAM, verified 100% bit-for-bit token ID parity).
    - Applied `enable_cpu_mem_arena=False`, `enable_mem_pattern=False`, `session.disable_prepacking=1`, and `libc.malloc_trim(0)` after model load and inference calls.
  - `cluster.py`: `scikit-learn` `HDBSCAN` over normalized 384-dim vectors returning normalized centroids and bilingual topic labels.
- **Subprocess Isolation, Self-Healing & Telemetry** (`app/worker_proc.py`, `app/model_manager.py`, `app/telemetry.py`, `app/grpc_server.py`):
  - Explicitly uses `multiprocessing.get_context("spawn")` (never `fork`).
  - Automatic crash recovery tested via mid-flight crash (`os._exit(137)`) and external `SIGKILL` — gRPC server survives, returns per-item error, and transparently respawns a fresh worker PID on the next request.
  - 10-minute idle unload reaper terminates worker subprocess via fast `os._exit(0)` (<5ms page unmap by Linux kernel).
  - `GetWorkerTelemetry.rss_memory_bytes` sums **parent + worker subprocess tree RSS** so Go backpressure sees true ONNX memory pressure.
  - gRPC server configured with `32 MiB` max send/recv message size; lazy model loading never blocks container startup.

#### Verified Step 1a Benchmarks & Container Metrics
| Metric | Before Optimization | After Optimization | Target |
| --- | --- | --- | --- |
| 8× concurrent `2560×1440` peak RSS (pytest parent + worker) | `1572.4 MB` | **`1046–1099 MB`** (`~945 MB` standalone) | `< 1450 MB` (container cap `1536 MB`) ✅ |
| Post-unload RSS reclaim (idle reaper) | `688.0 MB` (slow C++ teardown race) | **Instant `<5ms` exit, `-913.1 MB` reclaimed** | 100% worker RSS reclaimed ✅ |
| Tokenizer RAM (E5 + SigLIP 2 combined) | `559 MB` peak / `362 MB` resident (`tokenizer.json`) | **`83.7 MB`** (`sentencepiece` `.model`, 100% ID parity) | Minimal ✅ |
| Docker image compressed pull (`docker save \| gzip`) | — | **`198 MiB` (`208 MB`)** | Contributes `<200 MB` to `<1 GB` stack pull ✅ |
| Docker image `docker images` / unpacked rootfs | `1.64 GB` (duplicate `chown -R` layer + OpenCV 5.1) | **`800 MB` containerd total / `574 MB` unpacked rootfs** (`has_torch=False`, `/data/models=[]`) | Zero torch, zero baked weights ✅ |
| Test & Lint Suite (`make check`) | — | **8/8 pytest PASS (0 warnings), ruff 0 issues, Go 0 issues, buf 0 issues** | 100% green ✅ |

---

## Critical Handover Notes for Step 1b (`services/go-core`)

> **IMPORTANT — SigLIP 2 Cosine Similarity Scale (`item_embeddings.image_vec`)**
>
> SigLIP 2 uses a sigmoid contrastive objective whose strong cross-modal matches naturally sit around **`0.10–0.17` cosine similarity** (unlike E5-small's `~0.80–0.88`), while unrelated images score `~0.01–0.03` (3.5x–7.5x relative margin).
> - **DO NOT** place a high absolute similarity threshold (such as `> 0.5` or `> 0.3`) on `image_vec` in Go's `internal/search` SQL query.
> - Always retrieve top-K candidates ordered by pgvector cosine distance (`image_vec <=> $q`) inside a transaction with `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`, and combine `fts`, `text_vec`, and `image_vec` strictly via **Reciprocal Rank Fusion (RRF, $k = 60$)**.
> - Keep `Cmd+K` search resilient: if `py-intel` is cold-loading or exceeds a ~300ms budget on interactive search, degrade gracefully to FTS-only (`degraded_fts_only: true`).

---

### Step 1b — `services/go-core` Complete Pure-Go Data Plane, Hybrid Search & Real E2E Loop
Implemented full `CGO_ENABLED=0` dual-mode (`--mode=all | gateway | worker`) Go engine in `services/go-core/`:
- **Storage & Migrations** (`internal/storage/`):
  - `db.go`: `pgxpool` with `pgvector-go` registration and Postgres advisory-locked embedded SQL migrations (`migrations/000001_init.sql`).
  - `blob.go`: True streaming upload (`http.MaxBytesReader` 25 MiB + `MultipartReader` + `io.TeeReader` SHA-256, zero `io.ReadAll`), magic byte validation, content-addressed `ab/cd/<sha256>` sharding with strict path-traversal rejection.
  - `repo.go`: Full transactional persistence for `users`, `api_tokens`, `items`, `item_contents`, `item_embeddings`, `ingest_jobs`, `auto_clusters`, `collections`, including `DEMO_MODE` protection against deleting seeded demo items (`source_channel='demo'`).
- **Auth & Security** (`internal/auth/`, `internal/api/`):
  - Argon2id PHC password hashing & constant-time verification (`password.go`), revocable `rv_pat_` SHA-256 PATs (`pat.go`), 30-second HMAC short tickets (`ticket.go`), constant-time `X-Internal-Secret` check on `POST /internal/v1/tickets`, and `DEMO_MODE=true` guardrails (forbids `/api/v1/auth/setup` and demo seed deletion).
- **Ingestion Pipelines** (`internal/ingest/`):
  - `tokenizer.go`: Pure-Go bilingual FTS tokenizer (CJK overlapping bigrams + preserved English/code identifiers + snake/kebab/camelCase sub-tokens + safe `tsquery` builder), used identically for indexing and querying.
  - `thumbnail.go`: Pure-Go `CGO_ENABLED=0` 480px JPEG thumbnail pool (`golang.org/x/image/webp` decode + `x/image/draw` resize + `sync.Pool` RGBA/bytes buffers + bounded semaphore) + 1600px analysis JPEG helper for gRPC.
  - `ssrf.go` & `fetcher.go`: Dual-layer SSRF blocking in custom `DialContext` (post-DNS IP check eliminating DNS rebinding) and `CheckRedirect`, blocking loopback, RFC1918, `169.254.169.254` metadata, CGNAT, and IPv6 ULA/mapped addresses; `singleflight` URL coalescing + 10 MiB `io.LimitReader` + `bluemonday` HTML sanitization + Netscape `bookmarks.html` parser.
- **Valkey Streams & Realtime SSE** (`internal/queue/`, `internal/realtime/`):
  - `ratelimit.go`: Atomic Redis/Valkey Lua sliding-window rate limiter.
  - `streams.go`: Dual-priority `stream:ingest:realtime` & `stream:ingest:bulk`, periodic `XAUTOCLAIM` recovery of crashed workers' orphaned PEL messages, `stream:ingest:dlq` after 3 failed attempts, adaptive bulk backpressure via `GetWorkerTelemetry`, and graceful shutdown drain.
  - `sse.go`: Per-user SSE hub with slow-client eviction and Valkey Pub/Sub bridge for cluster split mode.
- **Hybrid RRF Search** (`internal/search/`):
  - Parallel 3-way recall (`errgroup`): FTS + `text_vec` (384-dim) + `image_vec` (768-dim).
  - Each vector goroutine opens its **own short read-only `pgx.Tx`** executing `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`; zero high cosine cutoff on `image_vec`; unified via `FuseRRF(k=60)`.
  - Interactive `EncodeQuery` deadline (`380ms`): degrades immediately to `search_mode: "fts_degraded"` while spawning ONE detached background warmup goroutine so cold model loading completes without cancellation starvation.

#### Verified Step 1b Gates & Live Full-Stack E2E Results
- **Pure Static Binaries (`CGO_ENABLED=0 -ldflags="-s -w"`)**: `bin/server` (**28 MB**), `bin/recall-agent` (**2.6 MB**), `file` confirmed `statically linked`.
- **Lint & Race Suite**: `golangci-lint v2` **0 issues**; `CGO_ENABLED=0 go test ./...` PASS; `CGO_ENABLED=1 go test -race -v ./...` PASS across all packages (SSRF, Lua rate limiter, `XAUTOCLAIM`, `singleflight`, SSE slow-client eviction, RRF fusion, FTS cold-degradation + detached warmup, `X-Internal-Secret`, `DEMO_MODE` seed protection).
- **Live End-to-End Integration Test (`TestFullStackE2EWithRealPyIntel` against Postgres 16 `pgvector 0.8.7` + Valkey 8 + real `py-intel` gRPC)**:
  - Streamed 960×420 PNG screenshot → pure-Go 480px JPEG thumbnail served with `X-Content-Type-Options: nosniff`.
  - Real `py-intel` OCR extracted exact error text (`ERROR ECONNREFUSED 5432 / PostgreSQL / connection timeout`) + 384d E5 + 768d SigLIP 2 committed to Postgres → real SSE `item.ready` received over Valkey Pub/Sub.
  - Bilingual hybrid search hit #1 across all 4 signals (`[fts text_semantic visual_semantic ocr]`, `mode=hybrid`):
    - Chinese query `"数据库连接超时"` → `mode=hybrid`, `score=0.05082`, `latency=522ms` (first cold SigLIP 2 text load)
    - English query `"ECONNREFUSED"` → `mode=hybrid`, `score=0.05082`, **`latency=66ms`** (warm end-to-end!)

---

## Next Up — Step 2
1. **`cmd/recall-agent`**: Cross-platform pure-Go (`CGO_ENABLED=0`) `fsnotify` local screenshot directory watcher daemon (`rv_pat_` auth, SHA-256 pre-check, exponential retry, <10 MB binary).
2. **`apps/web` (Next.js App Router + TypeScript + React)**: First-Run Setup Wizard / `DEMO_MODE` sandbox, HttpOnly session BFF + 30s short-ticket minting, 60fps virtualized masonry grid, `Cmd+K` hybrid search palette with hit-source badges (`FTS`/`OCR`/`Text`/`Visual`), Web Worker SHA-256 drag-and-drop & `Ctrl+V`, `bookmarks.html` importer, RSC sanitized reader + Shiki, `next/og` public collection share cards.
3. **`apps/extension` (Manifest V3)**: `Alt+S` rendered DOM capture behind login walls.

