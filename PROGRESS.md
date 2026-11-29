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

## Next Up — Step 1b (`services/go-core`)
- Embedded SQL migration runner (`000001_init.sql`) + PostgreSQL `pgxpool` storage repo + local blob store abstraction.
- Auth & Security: Argon2id first-run setup & login, `rv_pat_` SHA-256 PAT tokens, 30s HMAC short tickets, `DEMO_MODE=true` support, SSRF-protected outbound HTTP dialer, HTML sanitizer.
- Ingestion pipeline: SHA-256 instant dedup (`/direct/v1/ingest/check-hash`), pure-Go JPEG thumbnailer (`x/image/webp` decode + `x/image/draw` resize + `sync.Pool` RGBA buffer reuse), `singleflight` URL fetcher, Netscape `bookmarks.html` importer.
- Dual-priority Valkey Streams (`stream:ingest:realtime` & `stream:ingest:bulk`) + DLQ + Lua rate limiting + adaptive backpressure via `GetWorkerTelemetry` + gRPC `AnalyzeBatch` worker.
- Hybrid RRF Search (Go CJK+EN bilingual FTS tokenizer + `text_vec` HNSW + `image_vec` HNSW) + SSE real-time progress fan-out hub with slow-client eviction + `--mode=all | gateway | worker`.
- End-to-end integration test against live Postgres + Valkey + `py-intel` gRPC!
