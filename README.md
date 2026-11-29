# RecallVault

Privacy-first, zero-manual-organization personal fragment memory & anti-rot knowledge vault.

Designed for **2C4G single-node self-hosting** (`docker compose up -d` in <30s, <1 GB image pull, <600 MB idle RAM, offline-capable).

## Architecture

- **`apps/web`** — Next.js App Router (TypeScript / React): 60fps virtualized masonry, `Cmd+K` multimodal search, RSC sanitized reader + Shiki, `next/og` share cards, HttpOnly auth & 30s short-ticket BFF.
- **`apps/extension`** — Manifest V3 browser extension (`Alt+S` rendered DOM capture behind login walls).
- **`services/go-core`** — Pure Go (`CGO_ENABLED=0`) dual-mode engine (`--mode=all | gateway | worker`): SHA-256 instant dedup, `singleflight` SSRF-safe fetcher, pure-Go JPEG thumbnailer, dual-priority Valkey Streams + DLQ, hybrid RRF search, SSE hub, and `recall-agent` local screenshot daemon.
- **`services/py-intel`** — Stateless Python 3.12 gRPC + ONNX Runtime CPU pool: RapidOCR (ZH+EN), `multilingual-e5-small` (384-dim), SigLIP 2 (`onnx-community/siglip2-base-patch16-224-ONNX`, 768-dim bilingual), `scikit-learn` HDBSCAN auto-clustering, dynamic micro-batching, and 10-minute idle subprocess unload.

## Quick Dev Commands

```bash
make dev-deps-up   # Start local PostgreSQL 16 (pgvector) + Valkey 8
make proto         # Lint intel.proto and regenerate Go + Python gRPC stubs
make build-go      # Build static CGO_ENABLED=0 Go binaries
make check         # Run proto lint + Go/Python linters and tests
```

See [AGENTS.md](./AGENTS.md) for architectural boundaries and confirmed implementation decisions.
