# ADR-001: Three-Runtime Physical Boundaries and Control/Data Plane Split

- **Status**: Accepted
- **Date**: 2026-11-29
- **Decision Makers**: RecallVault Core Engineering

## Context

RecallVault is a self-hosted, privacy-first personal fragment memory and anti-rot knowledge vault targeting a **2C4G single-node host** (`docker compose up -d` in `< 30 s`, `< 1 GiB` compressed image pull, `< 600 MiB` idle RAM, offline-capable after initial model cache).

A single-language stack breaks down under the competing constraints of this workload:

1. **Node.js / Next.js** excels at interactive App Router UI, React Server Components (RSC), server-side syntax highlighting, and dynamic OpenGraph image cards, but suffers heavy heap growth and event-loop stalls if forced to stream 25 MiB multipart uploads, decode/resize multi-megapixel images, or maintain long-lived Server-Sent Events (SSE) connections.
2. **Go** excels at constant-memory streaming I/O, bounded concurrency, pure-static cross-compilation, and sub-millisecond reverse-proxied data paths, but lacks a mature, pure-Go (`CGO_ENABLED=0`) ecosystem for ONNX Runtime CPU inference, bilingual OCR, and HDBSCAN clustering.
3. **Python** is the de facto runtime for ONNX Runtime, RapidOCR, SentencePiece, and `scikit-learn` HDBSCAN, but is poor at serving public HTTP traffic safely and retains glibc malloc arenas unless isolated.

Mixing concerns across runtimes (for example, proxying uploads through Next.js API routes or allowing Python inference workers to write directly to PostgreSQL) creates tight coupling, memory spikes, and unpredictable failure domains.

## Decision

We enforce strict **physical boundaries across three specialized runtimes** behind a single Caddy 2 edge port (`:8080`), separating the **Control Plane** from the **Data Plane** and the **Local Intelligence Pool**:

| Runtime | Plane | Owns | Strict Redlines |
| :--- | :--- | :--- | :--- |
| **Next.js 15 App Router** (`apps/web`) | Control Plane & Interactive UI | Virtualized 60fps masonry, `Cmd+K` search UI, RSC sanitized reader + Shiki highlighting, bilingual `next/og` cards, `HttpOnly` `rv_session` auth cookie, and BFF short-ticket minting | **Never** proxies large file uploads, thumbnail/raw binary streams, or long-lived SSE connections; **zero** `localStorage` tokens; **zero** Shiki or OTel SDK bytes in client bundles (`serverExternalPackages`) |
| **Pure Go (`CGO_ENABLED=0`)** (`services/go-core`) | Data Plane & Concurrency Hub | Direct multipart streaming uploads (`http.MaxBytesReader` + `MultipartReader` + `io.TeeReader` SHA-256), `singleflight` SSRF-safe URL fetching, pure-Go JPEG thumbnailing, Valkey Streams queues/DLQ/Lua rate limits, PostgreSQL hybrid RRF search, SSE hub, anti-rot 404 checker, `recall-agent` daemon | **Sole consumer** of Valkey Streams and **sole writer** to PostgreSQL business tables; **never** runs ML inference or links C/C++ libraries via CGo |
| **Python 3.12 + gRPC + ONNX CPU** (`services/py-intel`) | Stateless Local Intelligence Pool | `AnalyzeBatch` (RapidOCR ZH+EN, 384d E5-Small, 768d SigLIP 2), `EncodeQuery`, `ReclusterItems` (HDBSCAN), `GetWorkerTelemetry`; isolated `spawn` worker with 10-minute idle unload | **Internal Docker network only** (zero public ports); **never** consumes Valkey Streams directly; **never** opens a PostgreSQL connection |

### Edge Routing & Scoped Credential Flow

Caddy (`deploy/Caddyfile`) splits traffic strictly by path prefix:

- **`/direct/*` -> `go-core:8081`** (`flush_interval -1` for SSE): handles `/direct/v1/ingest/*`, `/direct/v1/blobs/{id}/thumb|raw`, `/direct/v1/events/stream`, `/direct/v1/auth/verify`, and `/direct/v1/health`.
- **`/*` -> `web:3000`**: handles RSC pages and lightweight JSON control-plane BFF handlers (`/api/v1/*`).

Authentication across the split never exposes long-lived credentials to browser JavaScript:

1. **Browser Session (`rv_session`)**: HMAC-SHA256 signed `HttpOnly; SameSite=Lax; Path=/` cookie read only by Next.js server routes (`apps/web/src/lib/server/session.ts`).
2. **BFF -> Go Control Calls**: Authenticated over the internal Docker bridge via constant-time `X-Internal-Secret` + `X-User-ID`.
3. **30-Second Scoped Short Tickets (`upload`, `sse`)**: Browser requests a 30s HMAC ticket from Next.js BFF (`POST /api/v1/tickets`), which calls Go's internal `POST /internal/v1/tickets`. The browser then sends the multipart file or opens the SSE stream **directly to Caddy `/direct/*` -> Go**, keeping Next.js memory flat.
4. **15-Minute Scoped `blob:read` Tickets**: Go signs `thumb_url` and `storage_url` responses with a dedicated 15-minute `blob:read` scope so long masonry scrolling sessions never break with `401` images while preventing a read ticket from uploading or subscribing to SSE.
5. **Revocable Personal Access Tokens (`rv_pat_`)**: SHA-256 hashed in `api_tokens` for headless clients (`recall-agent` and Manifest V3 extension) talking directly to `/direct/*`.

## Empirical Evidence

Measured on the live 6-container production stack (`deploy/docker-compose.yml`, single port `:8080`):

- **Zero Client Bundle Leakage**: Production `.next/static/chunks/` audit confirmed **0 bytes** of `shiki`, `oniguruma`, or `@opentelemetry/*` in browser JS chunks; route JS payloads are **`1.4 kB`** for `/items/[id]` and **`610 B`** for `/share/[slug]`.
- **Offline Bilingual OG Cards**: `/api/og` embeds `DroidSansFallbackFull.ttf` (`apk add font-droid-nonlatin`) and renders crisp 1200x630 ZH+EN share cards (`135 KB` `image/png`) without login or external font fetches.
- **Control vs. Data Plane Overhead**: Under live `k6` bilingual hybrid search (`benchmarks/k6/search_hybrid.js`, 4 VUs, 526 requests through Caddy -> Next.js BFF -> Go -> Postgres + `py-intel`), end-to-end HTTP P50 was **`200.09 ms`** against Go's internal P50 of **`195 ms`** (~`5 ms` combined Caddy + Next.js BFF JSON proxy overhead).
- **Direct Data-Plane Throughput**: Bypassing Next.js via Caddy `/direct/*` let `POST /direct/v1/ingest/check-hash` sustain **`1,158.17 QPS`** (`6.30 ms` P50, `21.85 ms` P95, `35.02 ms` P99, `0.00%` error rate across `13,898` requests / `23,163` hashes/s) and batch webpage ingestion sustain `7.96 ms` P50 (`17.79 ms` P99) with `go-core` idling at **`8.38 MiB`** RAM and `web` idling at **`54.85 MiB`** RAM (full 6-container idle footprint: **`153.8 MiB`**, total compressed image pull: **`486.5 MiB`**, startup time: **`6.5 s`**).
- **Zero-Touch Security Headers**: Raw attachments and thumbnails served directly by Go include `X-Content-Type-Options: nosniff`, `Content-Security-Policy: sandbox`, and `Cache-Control: private, max-age=86400, immutable`.

## Trade-offs & Migration Thresholds

### Trade-offs Accepted

- **Three Toolchains in One Monorepo**: Contributors build across TypeScript (`pnpm`), Go (`1.24+`), and Python (`3.12` via `uv`). Mitigated by single-command `make check`, pinned Protobuf/OpenAPI contracts (`proto/`), and isolated Docker build contexts.
- **Extra BFF Hop for Short Tickets**: Browser uploads incur one lightweight JSON round-trip (~`5 ms`) to mint a 30s ticket before streaming directly to Go. This is negligible relative to upload I/O and avoids sharing the `rv_session` signing key or exposing cookies on `/direct/*`.
- **Single-Writer Serialization Through Go Worker**: Python cannot lazily mutate Postgres rows directly; all inference results return over gRPC (`MaxRecvMsgSize = 32 MiB`) and commit in Go transactions. This keeps schema migrations, FTS tokenization, and SSE event ordering strictly consistent.

### Quantified Migration Thresholds

| Boundary | Current Architecture | Trigger Threshold to Evolve | Target Evolution |
| :--- | :--- | :--- | :--- |
| **Control/Data Auth** | Shared symmetric `TICKET_SECRET` & `INTERNAL_SECRET` | Multiple independent downstream services or third-party OAuth federation | Asymmetric Ed25519 JWT short tickets with JWKS rotation |
| **Blob Storage** | Content-addressed local disk (`ab/cd/<sha256>`) served via Go | Multi-node gateway replicas without shared POSIX storage or `> 500 GB` local assets | S3-compatible object store with Go-minted presigned URLs (keeping `/direct/*` contract) |
| **Python gRPC Pool** | Single `py-intel` container (`1536 MiB` cap) | Sustained ingest queue depth `> 500` items/min or `> 20` concurrent `Cmd+K` search users | Horizontal `py-intel` replicas behind gRPC L7 load balancing (Envoy/headless DNS) or GPU ONNX ExecutionProvider |
