<div align="center">

# RecallVault

**Privacy-first, zero-manual-organization personal fragment memory & anti-rot knowledge vault.**

Engineered to self-host on a **2 vCPU / 4 GB RAM single node** — `docker compose up -d` in **6.5 s**, **486.5 MiB** total compressed image pull, **153.8 MiB** idle RAM, offline-capable, zero external LLM APIs.

**English** | [简体中文](./README.zh-CN.md)

[![CI](https://github.com/faleriver/recallvault/actions/workflows/ci.yml/badge.svg)](https://github.com/faleriver/recallvault/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/faleriver/recallvault?include_prereleases&label=Release)](https://github.com/faleriver/recallvault/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go Pure Static](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8.svg)](./services/go-core)
[![Python 3.12 ONNX CPU](https://img.shields.io/badge/Python-3.12%20ONNX%20CPU-3776AB.svg)](./services/py-intel)
[![Next.js 15 App Router](https://img.shields.io/badge/Next.js-15%20App%20Router-000000.svg)](./apps/web)

</div>

---

## Interface Showcase

<p align="center">
  <img src="./docs/assets/vault-dark-masonry.png" alt="RecallVault Obsidian Dark Workspace — Virtualized Masonry, Auto-Topics, and 12-Week Activity Heatmap" width="100%" />
</p>

<table>
  <tr>
    <td width="50%">
      <img src="./docs/assets/cmdk-hybrid-search.png" alt="Cmd+K Bilingual Multimodal Hybrid Search (FTS + E5 + SigLIP 2 + OCR)" />
      <p align="center"><sub><b>Cmd+K Bilingual Hybrid Search</b> — 4-signal fusion (<code>FTS</code> / <code>Semantic</code> / <code>Visual</code> / <code>OCR</code>) with <code>2 ms</code> LRU cache hits &amp; 380 ms cold-model degradation</sub></p>
    </td>
    <td width="50%">
      <img src="./docs/assets/quick-preview-drawer.png" alt="Slide-Over Quick Preview Drawer with RapidOCR Extracted Text" />
      <p align="center"><sub><b>Non-Destructive Slide-Over Preview</b> — Full-res lightbox, 1-click RapidOCR copy, and <code>← / →</code> keyboard traversal without losing scroll state</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="./docs/assets/reader-light-shiki.png" alt="Warm Archival Paper Editorial Reader with RSC Shiki and Aa Typography Popover" />
      <p align="center"><sub><b>Editorial Anti-Rot Reader (Light Mode)</b> — Server-only RSC Shiki highlighting (<code>0 bytes</code> client Shiki), <code>Aa</code> typography controls, and reading progress bar</sub></p>
    </td>
    <td width="50%">
      <img src="./docs/assets/login-mascot-stage.png" alt="Interactive Cursor-Tracking Mascot Auth Stage" />
      <p align="center"><sub><b>Self-Hosted Auth Stage</b> — Interactive cursor-tracking mascots, Argon2id credentials, and strict HttpOnly sessions (zero <code>localStorage</code> tokens)</sub></p>
    </td>
  </tr>
</table>

---

## Core Capabilities

- **Zero-Friction Capture**: Global `Ctrl+V` screenshot/URL paste, `N` quick Markdown note composer, folder drag-and-drop with Web Worker SHA-256 instant deduplication, Netscape `bookmarks.html` bulk import, a pure-static **`recall-agent`** local screenshot daemon (`6.3–6.9 MB`, zero libc), and a minimal-privilege **Manifest V3 browser extension** (`Alt+S` rendered DOM capture behind login walls).
- **Bilingual Multimodal `Cmd+K` Search**: Parallel 3-way recall across PostgreSQL GIN FTS (pure-Go CJK bigrams + code identifier splitting), 384-dim `multilingual-e5-small` text embeddings, and 768-dim `SigLIP 2` cross-modal visual embeddings—fused via **Modality-Normalized RRF (`k = 60`)** (verified via 40-query offline IR ablation to eliminate sparse-modality presence bias), backed by a bounded LRU+TTL query embedding cache (`56 ms → 2 ms` repeat queries) and `380 ms` cold-model FTS graceful degradation.
- **Zero-Manual-Organization Auto-Clustering & Multi-View Workspace**: Unsupervised `HDBSCAN` clustering over normalized 384-dim embeddings automatically groups fragments into bilingual Auto-Topics broadcast over SSE, paired with 60fps virtualized **Masonry / Grid / List** (`1/2/3`) views and a 12-week capture heatmap.
- **Anti-Rot Offline Archive & 404 Monitoring**: Captures sanitized DOM HTML snapshots rendered server-side via Next.js RSC + Shiki (`0 bytes` client leak enforced automatically in CI), pairs them with a polite SSRF-safe dead-link checker (never misclassifying `403`/`429` WAF blocks as `404`), and serves public collections with offline bilingual `next/og` cards.
- **Defense-in-Depth Security & Single-Binary Cluster Split**: One `CGO_ENABLED=0` Go binary runs either `--mode=all` (`153.8 MiB` 6-container idle RAM) or split `--mode=gateway` + multiple `--mode=worker` replicas, with strict Caddy CSP/security headers, CSRF Origin/Fetch-Metadata middleware, production `SESSION_SECRET` fail-fast, per-IP login brute-force rate limiting, internal Prometheus `/metrics`, and opt-in OpenTelemetry + Jaeger tracing (see [SECURITY.md](./SECURITY.md)).

---

## System Architecture & Traffic Split

```mermaid
flowchart LR
    Browser["Browser UI / Cmd+K / Ctrl+V / N"] --> Caddy["Caddy 2 Edge (:8080, CSP + Headers)"]
    Agent["recall-agent (6.3-6.9 MB static)"] -->|Bearer rv_pat_| Caddy
    Ext["MV3 Extension (Alt+S DOM)"] -->|Bearer rv_pat_| Caddy

    Caddy -->|"/* (Control Plane, CSRF Middleware & RSC)"| Web["Next.js 15 App Router (apps/web)"]
    Caddy -->|"/direct/* (Uploads, Blobs, SSE)"| Go["Go Core Data Plane (CGO_ENABLED=0)"]

    Web -->|"X-Internal-Secret JSON + 30s Tickets"| Go
    Go -->|"PG16 pgvector 0.8.7 (FTS + HNSW)"| PG[("PostgreSQL 16")]
    Go -->|"Streams (realtime/bulk/dlq), Lua RL, Pub/Sub"| Valkey[("Valkey 8")]
    Go -->|"Content-Addressed Blobs & 480px JPEGs"| Disk[("Local Disk")]
    Go -->|"Internal gRPC (32 MiB max, W3C traceparent)"| Py["Python 3.12 ONNX Pool (services/py-intel)"]
    Py -->|"spawn subprocess (os._exit idle reclaim)"| Models["RapidOCR + E5-Small + SigLIP 2 + HDBSCAN"]
```

- **Strict Control / Data Split**: Next.js never touches file uploads, thumbnails, or SSE streams; it issues `HttpOnly` sessions and 30-second HMAC short tickets while Caddy routes `/direct/*` straight to Go (`15m` scoped `blob:read` tickets with automatic tab renewal).
- **Internal-Only Intelligence Pool & Telemetry**: `py-intel` exposes zero public ports, never reads Valkey Streams, and never connects to PostgreSQL. Prometheus `/metrics` and opt-in `pprof` stay strictly internal (`404` externally via Caddy).

---

## Measured Resource, Quality & Scale Benchmarks

Every metric below is measured live on this repository's production containers—zero estimates. Full raw artifacts and single-command reproduction instructions live in [benchmarks/README.md](./benchmarks/README.md).

### 1. Offline IR Retrieval Quality & Ablation Study ([benchmarks/eval/](./benchmarks/eval/))

Evaluated with RecallVault's exact production tokenizer, `pgvector` SQL, `py-intel` gRPC encoders, and RRF ranker across **40 curated bilingual queries** (10 exact code/error, 10 Chinese semantic paraphrase, 10 cross-lingual EN↔ZH, 10 visual/multimodal screenshot queries) over the 85-item production vault:

| Retrieval Strategy | Hit@1 | Recall@5 | Recall@10 | MRR@10 | nDCG@10 | Notes |
| :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| `fts_only` (PG GIN CJK Bigram) | `0.250` | `0.225` | `0.225` | `0.250` | `0.231` | Strong on exact code (`0.923`), `0.000` on cross-lingual / paraphrase |
| `siglip2_visual_only` (768d SigLIP 2) | `0.175` | `0.325` | `0.369` | `0.254` | `0.262` | Targets screenshots only (`0.613` on visual queries) |
| `e5_text_only` (384d E5-Small) | `0.550` | `0.819` | `0.865` | `0.687` | `0.726` | Strong bilingual semantics, weaker visual precision (`0.300` visual Hit@1) |
| `fts_plus_e5` (No Visual Channel) | `0.575` | `0.819` | `0.865` | `0.700` | `0.739` | `1.000` on exact code, misses pure visual cue boost |
| Naive 3-Way Additive RRF (*before fix*) | `0.575` | `0.538` | `0.617` | `0.597` | `0.576` | Exposed sparse-modality presence bias (`zh` dropped `0.771 → 0.167`) |
| **`hybrid_rrf_all` (Modality-Normalized RRF, `k=60`)** | **`0.650`** | **`0.792`** | **`0.856`** | **`0.745`** | **`0.765`** | **Best overall `Hit@1`, `MRR@10`, `nDCG@10`** (`0.992` code, `0.943` visual, `0.712` ZH) |

### 2. `pgvector` HNSW Scale-Out Benchmark: 10k → 100k Vectors ([benchmarks/scale/](./benchmarks/scale/))

Measured inside the actual **2C4G `384 MiB` PostgreSQL 16 (`pgvector 0.8.7`)** container (`shared_buffers=128MB`, `maintenance_work_mem=64MB`, 384-dim clustered embeddings, **10% tenant filter selectivity**, `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`):

| Scale (384d Vectors) | HNSW Index (`m=16, ef=64`) | Build Time | Unfiltered P95 | **Filtered (10% tenant) P50 / P95 / P99** | **Filtered Recall@10** | Physical Regime |
| ---: | ---: | ---: | ---: | :---: | :---: | :--- |
| **10,000** | `19.5 MiB` | `0.67 s` | `0.64 ms` | **`0.64` / `0.96` / `1.17 ms`** | **`96.5%`** | Fits inside `maintenance_work_mem` (`64 MB`) & `shared_buffers` (`128 MB`) |
| **50,000** | `97.7 MiB` | `12.82 s` | `3.13 ms` | **`4.10` / `7.81` / `11.11 ms`** | **`90.5%`** | Build spills past `64 MB`; hot search stays `< 12 ms` P99 |
| **100,000** | `195.3 MiB` | `87.46 s` | `1.96 ms` | **`53.03` / `62.05` / `63.83 ms`** | **`86.5%`** | Exceeds `shared_buffers=128MB` — empirical inflection point for `halfvec` / Qdrant |

### 3. Deployment Footprint (`deploy/docker-compose.yml`)

| Metric | Measured Value | 2C4G Target |
| :--- | :--- | :--- |
| Cold stack startup (`docker compose up -d`) | **`6.5 s`** (`6.7 s` 9-container cluster) | `< 30 s` |
| Total 6-image compressed pull | **`486.5 MiB`** (`go-core` 10.2, `valkey` 16.6, `caddy` 23.6, `web` 84.6, `pgvector` 153.1, `py-intel` 198.4) | `< 1 GiB` |
| 6-container idle RAM (OTel Noop, post-unload) | **`153.8 MiB`** (`go-core` 8.4, `py-intel` 36.9, `web` 54.9, `pg` 30.7, `edge` 17.4, `valkey` 5.6) | `< 600 MiB` |
| 6-container active all-hot RAM (80+ items, all 3 models resident) | **`1,067.4 MiB`** (`~1.04 GiB`) | `< 2.5 GiB` |
| Client JS bundle leak (`shiki` + `oniguruma` + `@opentelemetry/sdk-trace-node`) | **`0 bytes`** (automated CI gate; `/items/[id]` `4.92 kB`, `/share/[slug]` `677 B`) | `0 bytes` |

### 4. Load Tests (`k6`), Live Go `pprof` & ONNX Memory Engineering

| Benchmark | Workload | Throughput | Latency (P50 / P95 / P99) | Key Verification |
| :--- | :--- | :--- | :--- | :--- |
| **Bilingual Hybrid Search** (`k6`) | 4 VUs, 85 items, 14 ZH+EN queries via `:8080/api/v1/search` | **`14.94 QPS`** (`526` reqs) | **`200.09` / `226.42` / `239.11 ms`** (cache hit **`2 ms`** vs `56 ms` miss) | **`100.0%` `mode=hybrid`**, `0.00%` error rate |
| **Instant SHA-256 Dedup** (`k6`) | 10 VUs, 20 hashes/batch via `/direct/v1/ingest/check-hash` | **`1,158.17 QPS`** (`23,163` hashes/s) | **`6.30` / `21.85` / `35.02 ms`** | `138,980` vault hits, `0.00%` errors |
| **Webpage Batch + Lua RL** (`k6`) | 220 reqs (`30` unique + dupes + burst vs. `180/min` cap) | — | **`7.96` / `16.24` / `17.79 ms`** | `30` `202` + `150` dedup `200` + `40` `429` (`Retry-After`), `0` errors |
| **Hot-URL `singleflight`** (`go test -race`) | 50 concurrent fetches (varied `utm_*` params) | `50 -> 1` origin hit | **`81 ms`** total wall (vs. `80 ms` origin RTT) | `98%` origin load shed, XSS stripped |
| **Concurrent PNG Upload + Thumbnail** (`pprof`) | 10 writers, 2,230 unique `1280x720` PNGs (`THUMB_WORKERS=4`) | **`100.98 QPS`** (`0` errors) | **`98.45` / `121.55` / `132.31 ms`** | Peak heap **`51.55 MB`** → **`6.18 MB`** post-GC; **`18`** goroutines drained (0 leaks); GC CPU `0.76%` |
| **Python 2C4G ONNX Tuning** (`py-intel`) | `sentencepiece` `.model` + `spawn` `os._exit(0)` idle reaper | — | **`-475 MB`** tokenizer peak RAM (`559 → 83.7 MB`) | **`-913.1 MB`** reclaimed in **`< 5 ms`**; 8× `2560x1440` peak `1046 MB < 1536 MiB` cap |

---

## 30-Second Quick Start

Requires Docker Engine + Docker Compose v2 (`docker compose`). `deploy/install.sh` is strictly idempotent: it generates `0600` random secrets (`SESSION_SECRET`, `TICKET_SECRET`, `INTERNAL_API_SECRET`, `DB_PASSWORD`) on first run and preserves existing secrets on repeat runs.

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

Pre-built static binaries (`linux/amd64`, `darwin/arm64`, `windows/amd64`, `6.3–6.9 MB` each + `SHA256SUMS.txt`) are published on [GitHub Releases](https://github.com/faleriver/recallvault/releases), or build locally:

```bash
make build-agent

RECALL_SERVER_URL=http://localhost:8080 \
RECALL_PAT=rv_pat_your_token_here \
RECALL_WATCH_DIR=~/Pictures/Screenshots \
  ./services/go-core/bin/recall-agent-linux-amd64
```

New `.png`/`.jpg`/`.webp` screenshots are debounced (`500 ms`), hashed via streaming SHA-256, checked against `/direct/v1/ingest/check-hash` for 0-byte dedup, and streamed directly to Go without loading images into RAM. Pass `--scan-existing` to backfill existing screenshots or `--init-config` to create a `0600` config file.

### Manifest V3 Browser Extension (`apps/extension`)

- **Chrome / Edge / Brave**: Open `chrome://extensions` → enable **Developer mode** → **Load unpacked** → select `apps/extension/`.
- **Firefox (121+)**: Open `about:debugging#/runtime/this-firefox` → **Load Temporary Add-on** → select `apps/extension/manifest.json`.
- Enter your server URL and `rv_pat_` token, grant single-origin host permission, click **Test Connection**, and press **`Alt+S`** on any authenticated page to capture its rendered DOM snapshot directly into your vault.

---

## Architecture Decision Records (ADRs) & Engineering Docs

| Document | Topic |
| :--- | :--- |
| [ADR-001](./docs/adr/001-three-runtime-boundaries-and-control-data-split.md) | Three-Runtime Physical Boundaries and Control/Data Plane Split (Next.js vs. Go vs. Python, Caddy `/direct/*`, 30s/15m short tickets) |
| [ADR-002](./docs/adr/002-pgvector-and-valkey-streams-over-milvus-kafka.md) | PostgreSQL (`pgvector` `iterative_scan`, CJK bigram FTS, Modality-Normalized RRF, 100k scale cliff) and Valkey Streams Over Milvus & Kafka |
| [ADR-003](./docs/adr/003-single-binary-dual-mode-and-zero-overhead-observability.md) | Single-Binary Dual-Mode Deployment (`--mode=all` vs. `gateway`/`worker`), Internal Prometheus `/metrics`, Zero-Overhead OTel & Isolated `pprof` |
| [ADR-004](./docs/adr/004-pure-go-media-and-isolated-onnx-memory-engineering.md) | Pure-Go `CGO_ENABLED=0` JPEG Thumbnailing, Static Capture Tooling, and 2C4G Subprocess-Isolated ONNX Memory Engineering |
| [SECURITY.md](./SECURITY.md) | Threat model, CSP/CSRF/SSRF defense-in-depth controls, and vulnerability disclosure |
| [CONTRIBUTING.md](./CONTRIBUTING.md) | Engineering guardrails, local verification workflow, and PR checklist |

---

## Non-Goals

- **No Heavy Distributed Infrastructure by Default**: No Kafka, Elasticsearch, Milvus, MinIO, or Kubernetes required for self-hosting (allowed core infra: PostgreSQL 16 + `pgvector`, Valkey 8, Caddy 2).
- **No PyTorch/CUDA Bloat or External LLM APIs**: Zero cloud AI calls, zero telemetry phone-home, and no PyTorch/GPU runtime baked into production images.
- **No OS Screen Recording or Accessibility Spying**: Never hooks desktop accessibility APIs or continuously records your screen; capture is strictly explicit (`Ctrl+V`, `Alt+S`, `N`, folder drop, or watching an explicit screenshot folder).
- **No CGo Native Media Dependencies**: Both `server` and `recall-agent` strictly enforce `CGO_ENABLED=0`.

---

## Development & Verification

GitHub Actions CI validates every push against live `pgvector/pgvector:pg16` + `valkey/valkey:8-alpine` service containers (`go test -race -coverprofile`, `golangci-lint`, `govulncheck`), Python `ruff` + `pytest`, Next.js `tsc` + `eslint` + `vitest` + `next build` + automated 0-byte client bundle leak gate, `buf lint`, and browser extension tests.

```bash
make dev-deps-up   # Start local PostgreSQL 16 (pgvector) + Valkey 8
make proto         # Lint intel.proto and regenerate Go + Python gRPC stubs
make build-go      # Build static CGO_ENABLED=0 server & recall-agent
make check         # Full gate: buf + Go lint/race + Python ruff/pytest + Web typecheck/lint/vitest/build/leak-gate + Extension tests
```

## License

Released under the [MIT License](./LICENSE).
