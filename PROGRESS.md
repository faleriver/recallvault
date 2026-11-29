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

### Step 2b — `apps/web` Next.js App Router + BFF + Full 6-Container Docker Compose Verification
Implemented complete Next.js 15 App Router frontend & control-plane BFF in `apps/web/` plus supporting Go 15-minute `blob:read` signed URLs and dynamic 80-item bilingual demo generator (`services/go-core/internal/seed/demo.go`):
- **Control Plane / Data Plane Split & Auth**:
  - HttpOnly `rv_session` cookie (`HttpOnly; SameSite=Lax; Path=/`, HMAC-SHA256 signed in `src/lib/server/session.ts`); **zero `localStorage` tokens**.
  - BFF Route Handlers (`src/app/api/v1/**`) mint 30s HMAC short tickets (`upload`, `sse`) via Go's `X-Internal-Secret`-protected `/internal/v1/tickets`; browser uploads (`/direct/v1/ingest/file`), blob/thumbnail streams (`/direct/v1/blobs/*`), and SSE (`/direct/v1/events/stream`) go **directly through Caddy to Go**.
  - Go signs `thumb_url` & `storage_url` with dedicated **15-minute `blob:read` scoped tickets** so long masonry browsing sessions never hit 401 broken images while preventing `blob:read` tickets from uploading or subscribing to SSE.
- **OpenAPI Strongly-Typed Client**:
  - Auto-generated `apps/web/src/lib/api-client/schema.d.ts` from `proto/openapi/v1/api.yaml` via `openapi-typescript`, wrapped in `openapi-fetch` (`src/lib/api-client/index.ts`).
- **RSC Zero Client Bundle for Shiki & Bilingual `next/og`**:
  - `/items/[id]` (`src/app/items/[id]/page.tsx`) runs `renderSanitizedMarkdownWithShiki` (`src/lib/server/markdown.ts`) strictly on the Node server (`serverExternalPackages: ["shiki"]`).
  - Audited `.next/static/chunks/`: **0 bytes** of `shiki` / `oniguruma` in client JS chunks (`/items/[id]` route JS is **1.4 kB**, `/share/[slug]` is **610 B**).
  - `/api/og` (`src/app/api/og/route.tsx`) loads `DroidSansFallbackFull.ttf` (`apk add font-droid-nonlatin` in `apps/web/Dockerfile`) for crisp offline bilingual Chinese + English 1200×630 PNG share cards with zero tofu boxes.
- **Minimalist Linear/Raycast UX**:
  - Dark (default) + Light theme toggle, 60fps virtualized masonry (`@tanstack/react-virtual`) with aspect-ratio preservation (`width`/`height`, CLS=0) and live Go SSE card status badges (`Processing`, `OCR`, `404 Dead Link`).
  - Global `Cmd+K` hybrid search modal displaying `Hybrid (FTS + E5 + SigLIP 2)` vs `FTS Degraded` status, latency, and per-hit signal pills (`OCR`, `Visual`, `Text`, `FTS`).
  - Zero-friction ingestion: global `Ctrl+V` screenshot/URL paste, folder drag-and-drop with **dedicated Web Worker SHA-256** (`src/workers/hash.worker.ts`) → batch `check-hash` instant dedup → max 4 concurrent direct Go uploads + progress widget, and `bookmarks.html` direct import.
  - First-Run Setup Wizard (`/setup`), Login (`/login`), Settings & `rv_pat_` PAT manager (`/settings`), and dynamic 80-item bilingual EN/ZH demo generator (14 synthesized PNG screenshots + 60 technical notes/webpages + 6 archived 404 dead links + 2 public collections; zero binary image blobs committed to Git), with full `DEMO_MODE=true` protection.

#### Verified Full 6-Container Production Stack Metrics (`deploy/docker-compose.yml`)
- **Startup time (`docker compose up -d`)**: **`6.5s`** (target `< 30s` ✅)
- **Total 6-Image Compressed Pull Equivalent**: **`486.5 MiB`** (target `< 1 GB` ✅):
  - `deploy-go-core`: `10.2 MiB` | `valkey:8-alpine`: `16.6 MiB` | `caddy:2-alpine`: `23.6 MiB`
  - `deploy-web`: `84.6 MiB` | `pgvector:pg16`: `153.1 MiB` | `deploy-py-intel`: `198.4 MiB`
- **6-Container Idle RAM**: **`138.0 MiB`** total (`edge 12.6 + web 44.3 + go-core 7.4 + py-intel 43.4 + postgres 25.1 + redis 5.2`; target `< 600 MB` ✅)
- **6-Container Active All-Hot RAM** (80 items + RapidOCR + E5 + SigLIP 2 + Next.js RSC + `next/og`): **`1,067.4 MiB`** (`~1.04 GiB`, `< 27%` of a 4 GB host ✅)
- **Live Single-Port Caddy `:8080` 9/9 E2E Smoke Suite**:
  - First-run setup + `HttpOnly` cookie + 80 bilingual items seeded (`201`) ✅
  - `rv_pat_` PAT minted + 30s short tickets minted ✅
  - Direct upload `/direct/v1/ingest/file` + 15m signed JPEG thumbnail (`nosniff`) + live SSE `item.ready` through Caddy ✅
  - Bilingual `Cmd+K` hybrid search (`ZH: 168ms hybrid`, `EN: 68ms hybrid`) ✅
  - RSC `/items/[id]` server-rendered Shiki HTML verified ✅
  - Public `/share/systems-architecture-vault` + `/api/og` bilingual 1200×630 PNG (`135 KB`, `image/png`) verified without login ✅

---

### Step 2a — Pure-Go `recall-agent` Daemon & Manifest V3 Browser Extension
Implemented zero-friction local screenshot syncing and authenticated DOM snapshot clipping directly against `go-core` via `rv_pat_` Personal Access Tokens:
- **Pure-Go Local Screenshot Watcher (`services/go-core/cmd/recall-agent` & `internal/agent/`)**:
  - Cross-platform `fsnotify` (`Create | Write | Rename`) monitoring with strict file filtering (`filter.go`): ignores dotfiles (`.` prefix) and temp suffixes (`.tmp`, `.part`, `.crdownload`), accepting only `.png`, `.jpg`, `.jpeg`, `.webp`.
  - 500ms write-burst debounce + secondary file-size/mtime stability verification (`watcher.go`) preventing partial-write screenshot reads; race-free `stopped` + `sync.WaitGroup` shutdown draining.
  - Default new-files-only mode with explicit `--scan-existing` flag + persisted `path + size + mtime` local state cache (`state.go`) avoiding duplicate API traffic on restarts.
  - Constant-memory streaming pipeline (`client.go`, zero `os.ReadFile` on image bytes): `StreamSHA256` → `POST /direct/v1/ingest/check-hash` (0-byte instant dedup skip) → `io.Pipe` streaming multipart upload to `POST /direct/v1/ingest/file` with `Authorization: Bearer rv_pat_...`.
  - Bounded concurrency semaphore + exponential backoff retries honoring `429 Retry-After`; immediate non-retryable abort with clear error diagnostics on `401`/`403`/`400`/`413`/`415`.
  - Secure credential loading (`config.go`): `RECALL_PAT` / `RECALL_SERVER_URL` env vars + `~/.config/recall-agent/config.json` enforcing strict `0600` permissions (`--init-config` helper).
- **Manifest V3 Browser Extension (`apps/extension/`)**:
  - Minimal-privilege `manifest.json`: `permissions: ["activeTab", "scripting", "storage"]`, `optional_host_permissions: ["http://*/*", "https://*/*"]` (zero `<all_urls>` at install), dual Chrome `service_worker` + Firefox Gecko 121+ `scripts` (`type: "module"`).
  - Popup UI (`popup.html`, `popup.css`, `src/popup.js`): self-hosted server URL + `rv_pat_` config, on-demand `chrome.permissions.request` scoped strictly to configured server origin, and one-click "Test Connection" against `GET /direct/v1/auth/verify`.
  - `Alt+S` shortcut & click capture (`src/background.js`, `src/extractor.js`): gracefully ignores `chrome://`/`edge://`/`about:`/`file://` internal pages, strips scripts/styles/noscript/iframes/inline handlers, caps total JSON payload strictly `<= 2 MiB`, extracts `title`/`url`/`og_image`/`selected_text`/`html_snapshot`, posts directly to Go `/direct/v1/ingest/webpage` with `Bearer rv_pat_`, and surfaces badge states (`...`/`✓`/`!`) + 2-second closed Shadow DOM Toast.
- **Go Backend & Contract Sync**:
  - Added `GET /direct/v1/auth/verify` (`handleVerifyDirectAuth`) and inline `html_snapshot` / `selected_text` / `og_image` handling in `handleIngestWebpage` (skipping outbound origin fetch completely when authenticated DOM HTML is supplied).
  - Updated `proto/openapi/v1/api.yaml`, regenerated `apps/web/src/lib/api-client/schema.d.ts`, added `make build-agent` & `make test-ext`, and added the `extension` job to `.github/workflows/ci.yml`.

#### Verified Step 2a Gates & Live `:8080` PAT E2E Results
- **3-Platform Pure Static Cross-Compilation (`make build-agent`, `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`, target `< 10 MB`)**:
  - `recall-agent-darwin-arm64`: **`6.3 MB`** (`Mach-O 64-bit arm64`) ✅
  - `recall-agent-linux-amd64`: **`6.7 MB`** (`ELF 64-bit x86-64, statically linked, stripped`) ✅
  - `recall-agent-windows-amd64.exe`: **`6.9 MB`** (`PE32+ x86-64 Windows console`) ✅
- **Unit, Race & Extension Suites**:
  - `golangci-lint v2` **0 issues**; `CGO_ENABLED=0 go test ./...` PASS; `CGO_ENABLED=1 go test -race -v ./...` PASS (including `internal/agent` debounce/dedup/401/429/0600 tests + `TestPATAndInlineHTMLSnapshotNeverRefetchesOrigin`).
  - `make test-ext` (`node --test apps/extension/tests/*.test.mjs`): **4/4 PASS** (MV3 minimal permissions + Firefox dual declaration, blocked internal schemes, XSS/noise stripping + 2 MiB cap, `rv_pat_` payload builder).
- **Live 12-Step PAT E2E Suite Against Running 6-Container Stack (`http://127.0.0.1:8080`)**:
  - Admin login → minted real `rv_pat_` via `/api/v1/tokens` → `/direct/v1/auth/verify` valid `200` / invalid `401` ✅
  - Ran `recall-agent-linux-amd64` on temp watch dir → dropped bilingual EN+ZH error PNG → synced (`deduplicated=false`) → dropped identical second copy → 0-byte `check-hash` instant dedup (`deduplicated=true`, same `item_id`) → graceful `SIGTERM` exit (`rc=0`) ✅
  - Live Go Worker + `py-intel` RapidOCR extracted both EN (`ConnectionPoolExhausted`) & ZH (`数据库连接池耗尽告警请检查最大连接数上限`) → `Cmd+K` search hit uploaded screenshot in **`mode=hybrid`** for both EN & ZH queries ✅
  - Ran real Manifest V3 `extractor.js` (`buildIngestRequest`) with `Bearer rv_pat_` against unreachable `.invalid` login-wall URL → `POST /direct/v1/ingest/webpage` `202 Accepted` (zero origin refetch) → RSC offline reader `GET /items/<id>` returned `200 OK` with bilingual content rendered and `<script>` / `onclick=` stripped ✅
  - Revoked PAT via `DELETE /api/v1/tokens/<id>` → `/direct/v1/auth/verify` immediately returned `401` ✅

---

### Step 3a — HDBSCAN Auto-Clustering Loop, 404 Anti-Rot Checker, Cluster Split, Optional OTel & `install.sh`
Completed all zero-manual-organization intelligence loops, anti-rot dead-link monitoring, horizontal cluster split, zero-overhead OpenTelemetry tracing across all three runtimes, and idempotent one-command deployment:
- **HDBSCAN Zero-Organization Auto-Clustering (`services/go-core/internal/cluster/service.go`, `services/py-intel/app/pipelines/cluster.py`, `apps/web/src/components/VaultWorkspace.tsx`)**:
  - Added distributed Redis/Valkey lock (`rv:lock:recluster:<user_id>` with Lua safe unlock) preventing concurrent recluster storms (`409 Conflict`), plus gentle `DEMO_MODE` cooldown (`429 Too Many Requests` with `Retry-After` propagated through Next.js BFF).
  - Atomic single-transaction Postgres replacement of `auto_clusters` + `item_clusters` followed by `clusters.updated` SSE broadcast.
  - Added debounced post-batch automatic triggering (`RecordIngested` hook in `queue.Worker`) and periodic stale-cluster sweep loop in `--mode=all` / `--mode=worker`.
  - Refined `HDBSCAN` (`cluster_selection_method="leaf"`, case-preserving bilingual topic labels, unbroken CJK tokens) and enhanced `VaultWorkspace.tsx` with Auto-Topic filter chips, clear-filter pill, live `clusters.updated` SSE refresh, and `429`/`409` handling.
- **Anti-Rot 404 Dead-Link Periodic Checker (`services/go-core/internal/linkcheck/checker.go`, `migrations/000002_link_check_failures.sql`)**:
  - Low-priority background worker in `--mode=all` / `--mode=worker` querying items with `original_url` past cooldown via `idx_items_link_check`, enforcing polite per-domain spacing and mandatory `ingest.NewSSRFSafeHTTPClient` protection.
  - Automatic `HEAD` → bounded `GET` (`4 KiB` `io.LimitReader`) fallback on `405`/`501`.
  - Strict anti-false-positive state machine: `2xx`/`3xx` → `alive` (resets failures); **`403`/`429` anti-bot/WAF NEVER marks `dead_404`**; `5xx`/network errors → `unreachable`; `404`/`410` transitions to `dead_404` only after consecutive confirmation (`ConfirmThreshold=2`) and broadcasts real-time `item.link_status` SSE updates to live UI cards.
- **Cluster Split + Optional Zero-Overhead OpenTelemetry (`deploy/docker-compose.cluster.yml`, `deploy/Caddyfile.cluster`, `internal/telemetry/otel.go`, `app/otel_tracing.py`, `apps/web/src/instrumentation.ts`)**:
  - Split single Go binary into `go-gateway` (`--mode=gateway`) and 2× `go-worker` (`--mode=worker`) with optional `--profile observability` (`jaegertracing/all-in-one:1.62.0`, OTLP `:4318`, Query UI `:16686`).
  - Default mode (`OTEL_EXPORTER_OTLP_ENDPOINT` unset) stays strictly Noop across Go, Python (lazy import skipped), and Next.js (`0 KB` client JS leak verified).
  - Enabled mode propagates W3C `traceparent` across **Next.js BFF → Go Gateway HTTP → Valkey Streams message fields → Go Worker → Python gRPC metadata**.
- **Idempotent One-Command Installer (`deploy/install.sh`)**:
  - Validates Docker & Compose v2, creates `0600` `.env` with strong random `DB_PASSWORD`, `SESSION_SECRET`, `TICKET_SECRET`, `INTERNAL_API_SECRET` (`umask 077`), strictly preserves existing secrets on repeat runs, supports `--demo` / `--cluster` / `--observability` / `--port`, and polls `/direct/v1/health` until `200 OK`.

#### Verified Step 3a Gates & Live Benchmarks
- **Gate (a) — Live 85-Item Bilingual HDBSCAN Auto-Clustering on `:8080`**:
  - `POST /api/v1/clusters/recluster` discovered **20 cohesive bilingual Auto-Topics** (`Memory`, `ECONNREFUSED`, `HDBSCAN / Density-Based / Clustering`, `SigLIP / Multilingual / Vision-Language`, `ONNX / Runtime / session.disable_prepacking`, `Docker / OverlayFS / 避坑`, `Web / Worker / 离线计算`, `Go / 并发模式 / 有界协程池防止图片解码`, etc.) ✅
  - Verified `GET /api/v1/items?cluster_id=...` exact item-count filtering and SSR HTML rendering of Auto-Topics ✅
- **Gate (b) — Live Cluster Split (`go-gateway` + 2× `go-worker`) + Jaeger Single-TraceID Verification (`:18080` + `:16686`)**:
  - Booted 9-container cluster (`go-gateway`, 2× `go-worker`, `web`, `edge`, `py-intel`, `postgres`, `redis`, `jaeger`) in **`6.7s`** with `DEMO_MODE=true` (`/setup` blocked `403`, 2nd recluster `429` with `Retry-After: 60`) ✅
  - Single Jaeger Ingest TraceID (`f570017935b3005d64973ac5ab6a39fd`, 4 spans) spanned **`recallvault-go-gateway` → Valkey Streams → `recallvault-go-worker` → `recallvault-py-intel` (`py_intel.AnalyzeBatch`)** ✅
  - Single Jaeger Search TraceID (`7793bf9cd39c6140808c364957cbcc09`, 9 spans) spanned **`recallvault-web` → `recallvault-go-gateway` → `recallvault-py-intel` (`py_intel.EncodeQuery`)** ✅
- **Gate (c) — `deploy/install.sh` Idempotency + Default Single-Node Idle RAM**:
  - Live 2× `./deploy/install.sh --demo --port 18081` verified `perm=600`, `idempotent=YES` (identical `.env` SHA-256 across repeat runs), and `/direct/v1/health` HTTP `200` polling ✅
  - Default single-node 6-container idle RAM (OTel Noop): **`153.8 MiB`** (`edge 17.42 + web 54.85 + go-core 8.38 + py-intel 36.92 + postgres 30.67 + redis 5.57`, target `< 250 MiB` ✅)
- **Full Monorepo `make check`**: `buf lint` 0 issues, `golangci-lint` 0 issues, Go no-cgo + `-race` all PASS (including `internal/telemetry`, `internal/cluster`, `internal/linkcheck`), Python `ruff` 0 issues + `9/9 pytest` PASS, Next.js `tsc`/`eslint`/`build` PASS (`0 B` OTel & Shiki client bundle leak), Extension `4/4` PASS ✅

---

### Step 3b — Real Benchmarks, 4 English ADRs, Bilingual Open-Source README & Final Release Audit
Completed all reproducible benchmarks (`k6` + live Go `pprof`), 4 senior-engineer English ADRs citing verified repository telemetry, bilingual open-source documentation, and final security/hygiene release audit:
- **Reproducible `k6` Load Tests (`benchmarks/k6/`)**:
  - `search_hybrid.js` (live 4-hop `:8080/api/v1/search` across 85 bilingual items, 14 ZH+EN queries, 4 VUs): **`526` requests (`14.94 QPS`)**, **`0.00%` error rate**, **`100.0%` `mode=hybrid`** (`526/526`, 0 degraded once warm), end-to-end HTTP **P50 `200.09 ms` / P95 `226.42 ms` / P99 `239.11 ms`** (Go server P50 `195 ms`, P95 `221 ms`, P99 `233.75 ms`).
  - `ingest_and_dedup.js` (direct Caddy `/direct/*` → Go):
    - `POST /direct/v1/ingest/check-hash` (10 VUs × 12s, 20 hashes/batch): **`1,158.17 QPS`** (`13,898` reqs / **`23,163` hashes/s**), **`0.00%` errors**, **P50 `6.30 ms` / P95 `21.85 ms` / P99 `35.02 ms`**, `138,980` dedup matches.
    - `POST /direct/v1/ingest/webpage` batch + Valkey Lua sliding-window rate-limit burst (`180/min` cap): **`30` `202` accepted**, **`150` `200` deduplicated**, **`40/40` `429 Too Many Requests` with `Retry-After`**, **`0` unexpected errors** (caught and fixed a real concurrent `23505` race in `Repo.CreateOrGetItem` via atomic `ON CONFLICT (user_id, content_hash) DO NOTHING`); batch ingest **P50 `7.96 ms` / P95 `16.24 ms` / P99 `17.79 ms`**.
  - 50-way concurrent hot-URL `singleflight` proof (`TestSingleflightCoalesces50ConcurrentHotURL` under `-race`): **`50` callers → `1` upstream origin hit** (`81 ms` wall time vs. `80 ms` origin RTT, XSS stripped).
- **Opt-In Isolated `pprof` Listener & Live Upload/Thumbnail Profiling (`services/go-core/cmd/server/pprof.go`, `benchmarks/pprof/`)**:
  - Added strictly opt-in `PPROF_ADDR` listener (`internal/config/config.go`, `cmd/server/pprof.go`), disabled by default (`""`), mounted on a dedicated `http.ServeMux` (never on main API mux, never proxied by Caddy; verified `HTTP 404` on `:8080/debug/pprof/` and port `6060` closed).
  - Live `run_pprof.sh` under `10` concurrent writers uploading **`2,230` unique `1280×720` PNGs in `22.08 s`** (`100.98 QPS`, `0` errors; P50 `98.45 ms`, P95 `121.55 ms`, P99 `132.31 ms`, `THUMB_WORKERS=4`):
    - CPU (`cpu_top.txt`): `x/image/draw.BiLinear` `40.56%` flat, `image/png` `36.05%` cum, `image/jpeg` `6.12%` cum, **GC `runtime.scanObject` only `0.76%` cum**.
    - Heap (`heap_alloc_space_top.txt`, `heap_inuse_space_top.txt`, `heap_post_drain_inuse_top.txt`): `ThumbnailPool` `sync.Pool` RGBA slices = `4.32%` of `alloc_space` (`bufPool` `< 0.5%`); peak live `inuse_space` capped at **`51.55 MB`**, draining cleanly to **`6.18 MB`** post-GC.
    - Goroutines (`goroutine_drained.txt`): settled cleanly to **`18` goroutines** post-drain (**0 leaks**).
  - Consolidated all `k6`, `pprof`, `singleflight`, and `ONNX` results with single-command reproduction instructions in `benchmarks/README.md`.
- **4 Senior-Engineer English ADRs (`docs/adr/001..004`)**:
  - `001-three-runtime-boundaries-and-control-data-split.md`
  - `002-pgvector-and-valkey-streams-over-milvus-kafka.md`
  - `003-single-binary-dual-mode-and-zero-overhead-observability.md`
  - `004-pure-go-media-and-isolated-onnx-memory-engineering.md`
- **Open-Source Release Docs & License**:
  - Authored release-grade bilingual `README.md` (English primary with `English | 简体中文` switcher) and `README.zh-CN.md` (Mermaid architecture/split diagram, full measured resource & benchmark tables, 30s `install.sh` quick start, `recall-agent` & MV3 extension setup, ADR index, explicit Non-Goals) plus root MIT `LICENSE`.
- **Final Open-Source Release Audit**:
  - `git ls-files` audit confirmed zero `.env`, zero real secrets, zero `.onnx`/model weights, zero binaries or files `> 500 KB`, and zero `pprof` exposure in `deploy/` or live `:8080`.
  - Full monorepo `make build-go && make check` 100% green (`buf lint`, `golangci-lint`, Go static build + `-race`, Python `ruff` + `pytest`, Web `typecheck` + `lint` + `build`, Extension tests).

---

## Status: All Milestones Complete (Release Ready)
All planned engineering milestones (**Step 0 → Step 1a → Step 1b → Step 2b → Step 2a → Step 3a → Step 3b**) are implemented, benchmarked against live containers, documented, and verified green.



