<div align="center">

# RecallVault

**Privacy-first, zero-manual-organization personal fragment memory & anti-rot knowledge vault.**

Engineered to self-host on a **2 vCPU / 4 GB RAM single node** — `docker compose up -d` in **6.5 s**, **486.5 MiB** total compressed image pull, **153.8 MiB** idle RAM, offline-capable, zero external LLM APIs.

**English** | [简体中文](./README.zh-CN.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go 1.24+ Pure Static](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8.svg)](./services/go-core)
[![Python 3.12 ONNX CPU](https://img.shields.io/badge/Python-3.12%20ONNX%20CPU-3776AB.svg)](./services/py-intel)
[![Next.js 15 App Router](https://img.shields.io/badge/Next.js-15%20App%20Router-000000.svg)](./apps/web)

</div>

---

## Core Capabilities

- **Zero-Friction Capture**: Global `Ctrl+V` screenshot/URL paste, folder drag-and-drop with Web Worker SHA-256 instant deduplication, Netscape `bookmarks.html` bulk import, a pure-static **`recall-agent`** local screenshot daemon (`6.3–6.9 MB`, zero libc), and a minimal-privilege **Manifest V3 browser extension** (`Alt+S` rendered DOM capture behind login walls).
- **Bilingual Multimodal `Cmd+K` Search**: Parallel 3-way recall across PostgreSQL GIN FTS (pure-Go CJK bigrams + code identifier splitting), 384-dim `multilingual-e5-small` text embeddings, and 768-dim `SigLIP 2` cross-modal visual embeddings—fused strictly by Reciprocal Rank Fusion (`k = 60`) with `380 ms` cold-model FTS graceful degradation.
- **Zero-Manual-Organization Auto-Clustering**: Unsupervised `HDBSCAN` clustering over normalized 384-dim embeddings automatically groups fragments into bilingual Auto-Topics and broadcasts live UI updates over SSE.
- **Anti-Rot Offline Archive & 404 Monitoring**: Captures sanitized DOM HTML snapshots rendered server-side via Next.js RSC + Shiki (`0 bytes` of Shiki in browser JS), pairs them with a polite SSRF-safe dead-link checker (never misclassifying `403`/`429` WAF blocks as `404`), and serves public collections with offline bilingual `next/og` cards.
- **Single-Node to Cluster Without Code Changes**: One `CGO_ENABLED=0` Go binary runs either `--mode=all` (`153.8 MiB` 6-container idle RAM) or split `--mode=gateway` + multiple `--mode=worker` replicas with opt-in OpenTelemetry + Jaeger tracing (`0 MiB` overhead when disabled).

---

## System Architecture & Traffic Split

```mermaid
flowchart LR
    Browser["Browser UI / Cmd+K / Ctrl+V"] --> Caddy["Caddy 2 Edge (:8080)"]
    Agent["recall-agent (6.3-6.9 MB static)"] -->|Bearer rv_pat_| Caddy
    Ext["MV3 Extension (Alt+S DOM)"] -->|Bearer rv_pat_| Caddy

    Caddy -->|"/* (Control Plane & RSC)"| Web["Next.js 15 App Router (apps/web)"]
    Caddy -->|"/direct/* (Uploads, Blobs, SSE)"| Go["Go Core Data Plane (CGO_ENABLED=0)"]

    Web -->|"X-Internal-Secret JSON + 30s Tickets"| Go
    Go -->|"PG16 pgvector 0.8.7 (FTS + HNSW)"| PG[("PostgreSQL 16")]
    Go -->|"Streams (realtime/bulk/dlq), Lua RL, Pub/Sub"| Valkey[("Valkey 8")]
    Go -->|"Content-Addressed Blobs & 480px JPEGs"| Disk[("Local Disk")]
    Go -->|"Internal gRPC (32 MiB max, W3C traceparent)"| Py["Python 3.12 ONNX Pool (services/py-intel)"]
    Py -->|"spawn subprocess (os._exit idle reclaim)"| Models["RapidOCR + E5-Small + SigLIP 2 + HDBSCAN"]
```

- **Strict Control / Data Split**: Next.js never touches file uploads, thumbnails, or SSE streams; it issues `HttpOnly` sessions and 30-second HMAC short tickets while Caddy routes `/direct/*` straight to Go (`15m` scoped `blob:read` tickets for masonry thumbnails).
- **Internal-Only Intelligence Pool**: `py-intel` exposes zero public ports, never reads Valkey Streams, and never connects to PostgreSQL. Go Worker is the sole stream consumer and sole database writer.

---

## Measured Resource & Performance Benchmarks

Every metric below is measured live on this repository's production containers—zero estimates. Full raw outputs and single-command reproduction instructions live in [benchmarks/README.md](./benchmarks/README.md).

### Deployment Footprint (`deploy/docker-compose.yml`)

| Metric | Measured Value | 2C4G Target |
| :--- | :--- | :--- |
| Cold stack startup (`docker compose up -d`) | **`6.5 s`** (`6.7 s` 9-container cluster) | `< 30 s` |
| Total 6-image compressed pull | **`486.5 MiB`** (`go-core` 10.2, `valkey` 16.6, `caddy` 23.6, `web` 84.6, `pgvector` 153.1, `py-intel` 198.4) | `< 1 GiB` |
| 6-container idle RAM (OTel Noop, post-unload) | **`153.8 MiB`** (`go-core` 8.4, `py-intel` 36.9, `web` 54.9, `pg` 30.7, `edge` 17.4, `valkey` 5.6) | `< 600 MiB` |
| 6-container active all-hot RAM (80+ items, all 3 models resident) | **`1,067.4 MiB`** (`~1.04 GiB`) | `< 2.5 GiB` |
| Client JS bundle leak (`shiki` + `@opentelemetry/*`) | **`0 bytes`** (`/items/[id]` `1.4 kB`, `/share/[slug]` `610 B`) | `0 bytes` |

### Load Tests (`k6`) & Live Go `pprof`

| Benchmark | Workload | Throughput | Latency (P50 / P95 / P99) | Key Verification |
| :--- | :--- | :--- | :--- | :--- |
| **Bilingual Hybrid Search** (`k6`) | 4 VUs, 85 items, 14 ZH+EN queries via `:8080/api/v1/search` | **`14.94 QPS`** (`526` reqs) | **`200.09` / `226.42` / `239.11 ms`** (Go server P50 `195 ms`) | **`100.0%` `mode=hybrid`**, `0.00%` error rate |
| **Instant SHA-256 Dedup** (`k6`) | 10 VUs, 20 hashes/batch via `/direct/v1/ingest/check-hash` | **`1,158.17 QPS`** (`23,163` hashes/s) | **`6.30` / `21.85` / `35.02 ms`** | `138,980` vault hits, `0.00%` errors |
| **Webpage Batch + Lua RL** (`k6`) | 220 reqs (`30` unique + dupes + burst vs. `180/min` cap) | — | **`7.96` / `16.24` / `17.79 ms`** | `30` `202` + `150` dedup `200` + `40` `429` (`Retry-After`), `0` errors |
| **Hot-URL `singleflight`** (`go test -race`) | 50 concurrent fetches (varied `utm_*` params) | `50 -> 1` origin hit | **`81 ms`** total wall (vs. `80 ms` origin RTT) | `98%` origin load shed, XSS stripped |
| **Concurrent PNG Upload + Thumbnail** (`pprof`) | 10 writers, 2,230 unique `1280x720` PNGs (`THUMB_WORKERS=4`) | **`100.98 QPS`** (`0` errors) | **`98.45` / `121.55` / `132.31 ms`** | Peak live heap **`51.55 MB`** -> **`6.18 MB`** post-GC; **`18`** goroutines drained (0 leaks); GC CPU `0.76%` |

### Python 2C4G ONNX Memory Tuning (`services/py-intel`)

| Optimization | Before | After | Impact |
| :--- | :--- | :--- | :--- |
| Tokenizer RAM (E5 + SigLIP 2) | `559 MB` peak (`tokenizer.json`, `50 MB` disk) | **`83.7 MB`** (`sentencepiece` `.model`, `9.3 MB` disk) | **`-475 MB` peak**, 100% token ID parity |
| 8x concurrent `2560x1440` peak RSS | `1572.4 MB` (OOMs `1536 MiB` limit) | **`1046–1099 MB`** pytest / **`~945 MB`** standalone | Safe inside `1536 MiB` cap |
| Idle unload (`spawn` + `os._exit(0)`) | `688.0 MB` retained (glibc arenas) | **`-913.1 MB` reclaimed in `< 5 ms`** | Returns to `36.9–51.4 MB` idle RSS |
| `deploy-py-intel` image size | `1.64 GB` unpacked (OverlayFS `chown` dup) | **`198.4 MiB`** pull (`574 MB` rootfs) | Zero PyTorch, zero baked weights |

---

## 30-Second Quick Start

Requires Docker Engine + Docker Compose v2 (`docker compose`). `deploy/install.sh` is strictly idempotent: it generates `0600` random secrets on first run and preserves existing secrets on repeat runs.

```bash
git clone https://github.com/faleriver/recallvault.git
cd recallvault

# 1. Default 2C4G single-node stack on http://localhost:8080
./deploy/install.sh
# -> Open http://localhost:8080/setup to create your local admin account
#    (optionally click "Load 80 Bilingual Demo Items" to explore immediately)

# 2. Zero-login public portfolio sandbox (80 preloaded bilingual items)
./deploy/install.sh --demo

# 3. Horizontal cluster split (go-gateway + 2x go-worker) with Jaeger OTLP tracing (:16686)
./deploy/install.sh --cluster --observability
```

---

## `recall-agent` & Browser Extension Quick Start

1. Open **Settings** (`/settings`) in RecallVault and mint a revocable Personal Access Token (`rv_pat_...`).

### Local Screenshot Watcher (`recall-agent`)

```bash
# Build pure-static binaries for Linux / macOS arm64 / Windows (6.3-6.9 MB each)
make build-agent

# Option A: Environment variables
RECALL_SERVER_URL=http://localhost:8080 \
RECALL_PAT=rv_pat_your_token_here \
RECALL_WATCH_DIR=~/Pictures/Screenshots \
  ./services/go-core/bin/recall-agent-linux-amd64

# Option B: Generate a 0600 config file (~/.config/recall-agent/config.json)
./services/go-core/bin/recall-agent-linux-amd64 --init-config --watch-dir ~/Pictures/Screenshots
```

New `.png`/`.jpg`/`.webp` screenshots are debounced (`500 ms`), hashed via streaming SHA-256, checked against `/direct/v1/ingest/check-hash` for 0-byte dedup, and streamed directly to Go without loading images into RAM. Pass `--scan-existing` to backfill existing screenshots.

### Manifest V3 Browser Extension (`apps/extension`)

- **Chrome / Edge / Brave**: Open `chrome://extensions`, enable **Developer mode**, click **Load unpacked**, and select `apps/extension/`.
- **Firefox (121+)**: Open `about:debugging#/runtime/this-firefox`, click **Load Temporary Add-on**, and select `apps/extension/manifest.json`.
- Click the **RecallVault Clipper** toolbar icon, enter your server URL (`http://localhost:8080`) and `rv_pat_` token, grant the single-origin host permission, click **Test Connection**, and press **`Alt+S`** on any authenticated page to capture its rendered DOM snapshot directly into your vault.

---

## Architecture Decision Records (ADRs)

| ADR | Topic |
| :--- | :--- |
| [ADR-001](./docs/adr/001-three-runtime-boundaries-and-control-data-split.md) | Three-Runtime Physical Boundaries and Control/Data Plane Split (Next.js vs. Go vs. Python, Caddy `/direct/*`, 30s/15m short tickets) |
| [ADR-002](./docs/adr/002-pgvector-and-valkey-streams-over-milvus-kafka.md) | PostgreSQL (`pgvector` `iterative_scan`, CJK bigram FTS, SigLIP 2 RRF) and Valkey Streams (`XAUTOCLAIM`, Lua RL) Over Milvus & Kafka |
| [ADR-003](./docs/adr/003-single-binary-dual-mode-and-zero-overhead-observability.md) | Single-Binary Dual-Mode Deployment (`--mode=all` vs. `gateway`/`worker`) and Zero-Overhead Optional OpenTelemetry + Isolated `pprof` |
| [ADR-004](./docs/adr/004-pure-go-media-and-isolated-onnx-memory-engineering.md) | Pure-Go `CGO_ENABLED=0` JPEG Thumbnailing, Static Capture Tooling, and 2C4G Subprocess-Isolated ONNX Memory Engineering |

---

## Non-Goals

RecallVault intentionally omits the following to keep self-hosting lean, private, and auditable:

- **No Heavy Distributed Infrastructure by Default**: No Kafka, Elasticsearch, Milvus, MinIO, or Kubernetes required for personal/homelab deployment (allowed core infra: PostgreSQL 16 + `pgvector`, Valkey 8, Caddy 2).
- **No PyTorch/CUDA Bloat or External LLM APIs**: Zero cloud AI calls, zero telemetry phone-home, and no PyTorch/GPU runtime baked into production images.
- **No OS Screen Recording or Accessibility Spying**: Never hooks desktop accessibility APIs or continuously records your screen; capture is strictly explicit (`Ctrl+V`, `Alt+S`, folder drop, or watching an explicit screenshot folder).
- **No CGo Native Media Dependencies**: Both `server` and `recall-agent` strictly enforce `CGO_ENABLED=0` for trivial static cross-compilation and minimal CVE surface.
- **No Real-Time Collaborative Rich-Text Editor**: RecallVault is a fast personal/archival knowledge vault and anti-rot snapshot index, not a Notion/Google Docs CRDT clone.

---

## Development & Verification

```bash
make dev-deps-up   # Start local PostgreSQL 16 (pgvector) + Valkey 8
make proto         # Lint intel.proto and regenerate Go + Python gRPC stubs
make build-go      # Build static CGO_ENABLED=0 server & recall-agent
make check         # Full verification gate: buf + Go lint/race + Python ruff/pytest + Web typecheck/lint/build + Extension tests
```

## License

Released under the [MIT License](./LICENSE).
