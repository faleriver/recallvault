# Contributing to RecallVault

Thank you for your interest in contributing to RecallVault! Please read [AGENTS.md](./AGENTS.md) and the [Architecture Decision Records](./docs/adr/) before opening a pull request so changes respect RecallVault's strict three-runtime physical boundaries and 2C4G resource budget.

## Non-Negotiable Engineering Guardrails

1. **Control / Data Plane Separation**: Never proxy file uploads, binary blobs/thumbnails, or SSE streams through Next.js (`apps/web`). Route heavy binary/streaming traffic via Caddy `/direct/*` straight to `go-core`.
2. **Pure-Go Static Binaries**: Both `services/go-core/cmd/server` and `cmd/recall-agent` must build cleanly with `CGO_ENABLED=0`. Do not introduce CGo media or vision dependencies.
3. **Internal-Only Intelligence Pool**: `services/py-intel` must never expose public ports, consume Valkey Streams, or connect directly to PostgreSQL.
4. **Zero Client Bundle Bloat**: Keep `shiki` and `@opentelemetry/sdk-trace-node` strictly server-side (verified automatically by `pnpm check:leaks`).
5. **Minimal Infrastructure**: Only PostgreSQL 16 (`pgvector`), Valkey 8, and Caddy 2 are allowed core dependencies.

## Local Development Workflow

```bash
# 1. Start local PostgreSQL 16 (pgvector) + Valkey 8
make dev-deps-up

# 2. Run the full verification gate (proto + Go lint/race + Python ruff/pytest + Web tests/build/leak-gate + Extension tests)
make check
```

### Pull Request Checklist

- [ ] `make check` passes locally with zero lint, race, typecheck, or client-bundle leak errors.
- [ ] New API or gRPC fields update `proto/openapi/v1/api.yaml` or `proto/intel/v1/intel.proto` and regenerated stubs (`make proto` / `make gen-openapi`).
- [ ] Security-sensitive changes (auth, SSRF, sanitization, CSRF, rate limits) include dedicated unit/integration tests.
- [ ] Performance claims cite reproducible benchmark commands and measured numbers rather than estimates.
