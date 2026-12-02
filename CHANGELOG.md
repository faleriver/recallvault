# Changelog

All notable changes to RecallVault are documented in this file.

## [0.1.0] - 2026-12-02

### Architecture & Data Plane (`services/go-core`)
- Pure-Go (`CGO_ENABLED=0`) dual-mode binary (`--mode=all | gateway | worker`) and cross-compiled `recall-agent` local screenshot watcher (`6.3–6.9 MB` static binaries for Linux, macOS arm64, Windows).
- Content-addressed streaming blob store (`ab/cd/<sha256>`) with magic-byte validation, pure-Go 480px JPEG thumbnails (`sync.Pool` bounded pool), and startup/periodic orphan `.tmp/` garbage collection.
- Valkey 8 dual-priority Streams (`realtime` / `bulk` / `dlq`) with `XAUTOCLAIM` crash recovery, Lua sliding-window rate limiting, and Valkey Pub/Sub-bridged SSE fan-out with slow-client eviction.
- Parallel 3-way bilingual hybrid search (CJK bigram FTS + 384-dim E5-small + 768-dim SigLIP 2 via `SET LOCAL hnsw.iterative_scan = 'relaxed_order'`) fused with RRF (`k=60`), 380ms cold-model graceful FTS degradation, and a bounded LRU+TTL query embedding cache.
- Anti-rot background 404 dead-link checker with SSRF-safe post-DNS `DialContext`, `HEAD` -> limited `GET` fallback, and anti-false-positive WAF (`403`/`429`) guards.
- Security & SRE observability: Argon2id auth, revocable `rv_pat_` PATs, 30s upload/SSE & 15m `blob:read` HMAC tickets, per-IP login brute-force rate limiting (`10 req/min`), internal Prometheus `/metrics`, opt-in OpenTelemetry OTLP tracing, and opt-in isolated `pprof`.

### Local Intelligence Pool (`services/py-intel`)
- Stateless Python 3.12 gRPC + ONNX Runtime CPU pool running RapidOCR (ZH+EN), `multilingual-e5-small`, `SigLIP 2`, and `scikit-learn` HDBSCAN auto-clustering.
- Dual-cap dynamic micro-batching (`TEXT_MAX_BATCH=16`, `VISION_MAX_BATCH=4`, `15ms` window), native `sentencepiece` tokenizers (`-475 MB` peak RAM vs. `tokenizer.json`), and `spawn` subprocess isolation with `os._exit(0)` idle unload (`-913 MiB` reclaimed in `<5 ms`).

### Web Control Plane & Browser Extension (`apps/web`, `apps/extension`)
- Next.js 15 App Router UI with Obsidian Dark & Warm Archival Paper themes, 60fps 3-mode virtualized feed (Masonry / Grid / List), slide-over Quick Preview Drawer (`←`/`→`), Memos-style Quick Markdown Notes (`N`), 12-week activity heatmap, interactive cursor-tracking login mascots, and Linear-style keyboard shortcuts (`?`).
- Server-only RSC sanitized reader with Shiki dual-theme syntax highlighting (`0 bytes` client leak enforced in CI), Omnivore-style `Aa` typography popover + reading progress bar + fullscreen image lightbox, and offline bilingual `next/og` collection cards.
- Defense-in-depth security: production fail-fast `SESSION_SECRET`, CSRF `Origin`/`Sec-Fetch-Site` middleware, Caddy CSP/security headers, and Manifest V3 browser extension (`Alt+S` minimal-privilege DOM capture).

### Verification, Benchmarks & Documentation
- Reproducible `k6` load tests, live Go `pprof` profiles, 40-query offline IR retrieval ablation study (Recall@5 / MRR@10 / nDCG@10), and 10k/100k `pgvector` HNSW scale benchmarks.
- 4 English Architecture Decision Records (`docs/adr/001..004`), idempotent `deploy/install.sh`, cluster-split compose manifest, and full CI with live Postgres (`pgvector`) + Valkey service containers.
