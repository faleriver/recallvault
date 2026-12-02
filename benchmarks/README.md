# RecallVault Reproducible Benchmarks

All numbers in this repository (README, ADRs, and progress logs) are generated from real live executions on this host—zero synthetic estimates. Every suite below can be reproduced with a single command.

**Test Hardware & Runtime**: Ubuntu 26.04.1 LTS, 13th Gen Intel Core i7-13700HX (host), Docker Compose 6-container 2C4G-budgeted stack (`ONNX_INTRA_THREADS=2`, `THUMB_WORKERS=4`, `RATE_LIMIT_PER_MIN=180`), `k6 v2.4.0` (`grafana/k6`), Go `CGO_ENABLED=0` static binary, Python `3.12.15` + ONNX Runtime `1.32.0`.

---

## 1. Bilingual `Cmd+K` Hybrid Search (`benchmarks/k6/search_hybrid.js`)

Targets the full 4-hop live path on `:8080` (**Caddy → Next.js BFF → Go Gateway → parallel PostgreSQL FTS + `text_vec` HNSW + `image_vec` HNSW + `py-intel` ONNX CPU `EncodeQuery` → RRF `k=60`**) against the warmed 85-item bilingual vault (35 notes, 18 OCR+SigLIP screenshots, 20 webpages, 12 bookmarks) across 14 ZH+EN queries.

| Metric | Measured Value | Artifact |
| :--- | :--- | :--- |
| Concurrency / Stages | `4` VUs (`5s` ramp-up, `25s` steady, `5s` ramp-down, `50ms` think time) | [search_hybrid_summary.json](./k6/search_hybrid_summary.json) |
| Total Requests / Throughput | **`526` requests (`14.94 QPS`)** | [search_hybrid_output.txt](./k6/search_hybrid_output.txt) |
| Error Rate | **`0.00%`** (`0` failures) | — |
| `mode=hybrid` Ratio | **`100.0%`** (`526/526` hybrid, `0` FTS degraded once warm) | — |
| End-to-End HTTP Latency (P50 / P95 / P99 / Max) | **`200.09 ms` / `226.42 ms` / `239.11 ms` / `244.00 ms`** | Avg `182.40 ms` |
| Go Server Latency (P50 / P95 / P99) | **`195 ms` / `221 ms` / `233.75 ms`** | Caddy + Next.js BFF adds ~`5 ms` |
| Avg Hits per Query | `20.0` | — |

### Reproduce in One Command

```bash
docker run --rm --network host \
  -v "$(pwd)/benchmarks/k6:/scripts" \
  -e BASE_URL=http://127.0.0.1:8080 \
  -e USERNAME=admin -e PASSWORD="<your-password>" \
  -e VUS=4 -e DURATION=25s \
  -e SUMMARY_OUT=/scripts/search_hybrid_summary.json \
  grafana/k6:latest run /scripts/search_hybrid.js
```
*(In `DEMO_MODE=true`, omit `USERNAME` and `PASSWORD`.)*

---

## 2. Direct Ingestion, Instant SHA-256 Dedup, `singleflight` & Rate Limiting (`benchmarks/k6/ingest_and_dedup.js`)

Targets Caddy `/direct/* → go-core` directly (bypassing Next.js completely) with `Authorization: Bearer rv_pat_...`.

### 2a. Live `k6` Data-Plane Load Test

| Scenario | Metric | Measured Value | Artifact |
| :--- | :--- | :--- | :--- |
| **Instant SHA-256 Dedup** (`POST /direct/v1/ingest/check-hash`, 10 VUs x 12s, 20 hashes/batch) | Throughput | **`1,158.17 QPS`** (`13,898` reqs / **`23,163` hashes/sec**) | [ingest_and_dedup_summary.json](./k6/ingest_and_dedup_summary.json) |
| | Latency (P50 / P95 / P99) | **`6.30 ms` / `21.85 ms` / `35.02 ms`** (`0.00%` errors) | [ingest_and_dedup_output.txt](./k6/ingest_and_dedup_output.txt) |
| | Matched Existing Hashes | `138,980` exact vault hits | — |
| **Batch Webpage Capture** (`POST /direct/v1/ingest/webpage`, 8 VUs, 30 unique + 30 canonical duplicates) | Accepted (`202`) / Deduped (`200`) | **`30` created / `150` deduped** (incl. burst before cap; `0` race errors via Postgres `ON CONFLICT DO NOTHING`) | — |
| | Batch Latency (P50 / P95 / P99) | **`7.96 ms` / `16.24 ms` / `17.79 ms`** | — |
| **Valkey Lua Rate Limiter** (160-req burst exceeding `180 req/min` cap) | Rejected (`429 Too Many Requests`) | **`40/40`** with `Retry-After` header (`0` unexpected errors) | — |

> **Real Bug Caught During Benchmarking**: The initial concurrent k6 run exposed a classic check-then-insert race in `Repo.CreateOrGetItem` (`23505` unique constraint violation when 8 VUs inserted the same canonical URL simultaneously). Replacing it with atomic `INSERT ... ON CONFLICT (user_id, content_hash) DO NOTHING` eliminated all race errors (`0` unexpected errors).

### 2b. `singleflight` Hot-URL Coalescing Proof (50 Concurrent Requests -> 1 Origin Fetch)

Verified under `-race` with 50 concurrent goroutines requesting the same hot URL carrying varied `utm_source` and fragment tracking parameters against an 80 ms mock origin (`benchmarks/pprof/go_microbench.txt`):

- **Concurrent callers**: `50`
- **Upstream origin hits**: **`1`** (`98%` origin load shed)
- **Total wall time**: **`81 ms`** (vs. `80 ms` origin RTT; XSS `<script>` stripped by `bluemonday`)

### Reproduce in One Command

```bash
# Live k6 check-hash + webpage batch + Valkey Lua 429 guard:
docker run --rm --network host \
  -v "$(pwd)/benchmarks/k6:/scripts" \
  -e BASE_URL=http://127.0.0.1:8080 \
  -e RECALL_PAT="rv_pat_<your-token>" \
  -e SUMMARY_OUT=/scripts/ingest_and_dedup_summary.json \
  grafana/k6:latest run /scripts/ingest_and_dedup.js

# 50-way concurrent singleflight verification:
cd services/go-core && CGO_ENABLED=1 go test -count=1 -race -v -run TestSingleflightCoalesces50ConcurrentHotURL ./internal/ingest
```

---

## 3. Live Go `pprof` Profiling Under Concurrent PNG Upload + Thumbnail Load (`benchmarks/pprof/`)

`services/go-core` exposes profiling **only** when `PPROF_ADDR` is explicitly set (disabled by default; isolated mux never mounted on the API server and never proxied by Caddy). The harness (`./benchmarks/pprof/run_pprof.sh`) runs an ephemeral `deploy-go-core` container with `PPROF_ADDR=0.0.0.0:6060` bound strictly to host `127.0.0.1:6060` and uploads unique `1280x720` PNG screenshots across 10 concurrent writers (`THUMB_WORKERS=4`).

| Dimension | Measured Value | Artifact |
| :--- | :--- | :--- |
| Upload Load (`10` writers, `1280x720` unique PNGs, `31.5 KB` avg) | **`2,230` uploads in `22.08 s` (`100.98 QPS`, `0` errors)**; P50 **`98.45 ms`**, P95 **`121.55 ms`**, P99 **`132.31 ms`** | [upload_load_summary.txt](./pprof/upload_load_summary.txt) |
| CPU Profile (`15 s`, `64.66 s` total CPU across 4 workers) | `x/image/draw.BiLinear` `40.56%` flat (`scaleX` `29.55%` + `scaleY` `11.01%`), `image/png` `36.05%` cum, `image/jpeg` `6.12%` cum, **GC `runtime.scanObject` only `0.76%` cum** | [cpu_top.txt](./pprof/cpu_top.txt) |
| Heap `alloc_space` (`26.49 GB` transient across 2,230 PNGs) | `ThumbnailPool` `sync.Pool` RGBA slices = only `4.32%` (`bufPool` `< 0.5%`, absent from top 25); transient decode/scaler buffers dominate (`x/image/draw.makeTmpBuf` `70.12%`, `image.NewRGBA` `23.41%`) | [heap_alloc_space_top.txt](./pprof/heap_alloc_space_top.txt) |
| Heap Live `inuse_space` (Peak Saturation -> Post-Drain GC) | **`51.55 MB` peak** -> **`6.18 MB` post-drain** (`6,177.53 kB`, well inside `256 MiB` container limit) | [heap_inuse_space_top.txt](./pprof/heap_inuse_space_top.txt), [heap_post_drain_inuse_top.txt](./pprof/heap_post_drain_inuse_top.txt) |
| Goroutines After Load Drain | **Exactly `18` goroutines** (HTTP/pprof listeners, gRPC client, pgxpool healthcheck, Valkey Pub/Sub, signal handlers — **zero leaked upload/worker goroutines**) | [goroutine_drained.txt](./pprof/goroutine_drained.txt) |
| Microbenchmark (`BenchmarkThumbnailPool`, 1280x720 PNG -> 480px JPEG) | `7.16 ms/op` parallel (`507` ops / 3s), `35 allocs/op` | [go_microbench.txt](./pprof/go_microbench.txt) |

### Reproduce in One Command

```bash
./benchmarks/pprof/run_pprof.sh
```

---

## 4. Python ONNX Runtime CPU Memory Engineering (`benchmarks/onnx/spike_baseline.json`)

Full details and methodology are in [benchmarks/onnx/README.md](./onnx/README.md) and [spike_baseline.json](./onnx/spike_baseline.json).

| Metric | Baseline (Untuned) | Tuned Production (`services/py-intel`) |
| :--- | :--- | :--- |
| Tokenizer RAM (E5 + SigLIP 2 combined) | `559 MB` peak / `362 MB` resident (`tokenizer.json`, `50 MB` disk) | **`83.7 MB`** (`sentencepiece` `.model`, `9.3 MB` disk, 100% token ID parity) |
| 8x concurrent `2560x1440` peak RSS | `1572.4 MB` (OOMs `1536 MiB` limit) | **`1046–1099 MB`** pytest / **`~945 MB`** standalone |
| Idle Unload RSS Reclaim (`spawn` + `os._exit(0)`) | `688.0 MB` retained (glibc arena retention) | **`-913.1 MB` reclaimed in `< 5 ms`** (parent `36.9–51.4 MB`) |
| Warm Query Encoding Latency (2 CPU threads) | — | E5 `4.8 ms` + SigLIP 2 text `37.8 ms` = **`42.6 ms`** |
| Warm Vision / OCR Latency (2 CPU threads) | — | RapidOCR `338.1 ms` (`1280x720`), SigLIP 2 vision `199.7 ms` |
| Docker Image Compressed Pull (`deploy-py-intel`) | `1.64 GB` unpacked (duplicate `chown -R` layer + OpenCV GUI) | **`198.4 MiB`** pull (`574 MB` unpacked, `has_torch=False`, zero baked weights) |
| SigLIP 2 Cross-Modal Calibration Margin | — | EN `0.1734` vs `0.0232` (**7.5x**), ZH `0.1048` vs `0.0291` (**3.6x**) |

### Reproduce in One Command

```bash
cd services/py-intel && uv run python ../../benchmarks/onnx/spike_models.py
```

---

## 5. Offline IR Retrieval Quality & Ablation Study (`benchmarks/eval/`)

Evaluates exact production bilingual FTS (`ingest.BuildTSQuery`), 384-dim `multilingual-e5-small`, 768-dim `SigLIP 2`, and Modality-Normalized RRF (`search.FuseRRF`, `k=60`) across **40 curated bilingual queries** (4 categories × 10 queries) over the 85-item production corpus. Full per-category breakdown and `k`-sensitivity table in [benchmarks/eval/README.md](./eval/README.md) and [results.json](./eval/results.json).

| Retrieval Strategy | Hit@1 | Recall@5 | Recall@10 | MRR@10 | nDCG@10 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| `fts_only` (PostgreSQL GIN CJK Bigram) | `0.250` | `0.225` | `0.225` | `0.250` | `0.231` |
| `siglip2_visual_only` (768d SigLIP 2) | `0.175` | `0.325` | `0.369` | `0.254` | `0.262` |
| `e5_text_only` (384d E5-Small) | `0.550` | `0.819` | `0.865` | `0.687` | `0.726` |
| `fts_plus_e5` (No Visual Channel) | `0.575` | `0.819` | `0.865` | `0.700` | `0.739` |
| Naive 3-Way Additive RRF (*exposed sparse-modality bias*) | `0.575` | `0.538` | `0.617` | `0.597` | `0.576` |
| **`hybrid_rrf_all` (Production Modality-Normalized RRF, `k=60`)** | **`0.650`** | **`0.792`** | **`0.856`** | **`0.745`** | **`0.765`** |

- **Query Embedding LRU+TTL Cache (`services/go-core/internal/search/query_cache.go`)**: Live repeat `Cmd+K` hybrid query latency dropped from **`56 ms`** (cache miss, live ONNX encode) to **`2 ms`** (`cache_hit: true`, 28× speedup).

---

## 6. `pgvector` HNSW Scale-Out Benchmark: 10k → 100k Vectors (`benchmarks/scale/`)

Isolated schema benchmark inside the actual **2C4G `384 MiB` PostgreSQL 16 (`pgvector 0.8.7`)** container (`shared_buffers=128MB`, `maintenance_work_mem=64MB`, 10% tenant filter selectivity, `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`). Full details in [benchmarks/scale/README.md](./scale/README.md) and [results.json](./scale/results.json).

| Vectors (384d) | HNSW Index (`m=16, ef=64`) | Build Time | Unfiltered P95 | **Filtered (10% tenant) P50 / P95 / P99** | **Filtered Recall@10** |
| ---: | ---: | ---: | ---: | :---: | :---: |
| **10,000** | `19.5 MiB` | `0.67 s` | `0.64 ms` | **`0.64` / `0.96` / `1.17 ms`** | **`96.5%`** |
| **50,000** | `97.7 MiB` | `12.82 s` | `3.13 ms` | **`4.10` / `7.81` / `11.11 ms`** | **`90.5%`** |
| **100,000** | `195.3 MiB` | `87.46 s` | `1.96 ms` | **`53.03` / `62.05` / `63.83 ms`** | **`86.5%`** |
