# ADR-003: Single-Binary Dual-Mode Deployment and Zero-Overhead Observability

- **Status**: Accepted
- **Date**: 2026-11-29
- **Decision Makers**: RecallVault Core Engineering

## Context

Self-hosted personal infrastructure spans two conflicting deployment realities:

1. **Default 2C4G Single-Node Footprint**: Most users run RecallVault on a small VPS or homelab machine and expect `docker compose up -d` in `< 30 s`, `< 600 MiB` idle RAM, and zero extra sidecar containers (no always-on Jaeger, Prometheus, or microservice mesh eating memory when idle).
2. **Horizontal Scaling & Deep Debugging When Needed**: Power users ingesting thousands of screenshots or hosting a shared demo instance need to scale ingestion workers independently from the HTTP gateway, trace latency across asynchronous Valkey Streams and gRPC hops, and inspect Go CPU/heap/goroutine profiles without rebuilding custom binaries.

Maintaining separate codebases for single-node vs. cluster deployments causes configuration drift, while unconditionally loading OpenTelemetry SDKs and collectors wastes RAM and inflates browser bundles.

## Decision

### 1. Single Pure-Go (`CGO_ENABLED=0`) Binary With Three Execution Modes

`services/go-core/cmd/server` compiles into a single static Linux binary (`distroless/static-debian12:nonroot`, **`10.2 MiB`** compressed pull) controlled by `--mode`:

- **`--mode=all` (default, `deploy/docker-compose.yml`)**: Runs the HTTP/SSE gateway, Valkey Streams worker loop, HDBSCAN auto-clustering loop, and anti-rot 404 link checker in one process (`256 MiB` limit).
- **`--mode=gateway` (`deploy/docker-compose.cluster.yml`)**: Runs only the HTTP API gateway, SSE hub + Valkey Pub/Sub subscriber, and hybrid searcher (`192 MiB` limit). Zero background stream consumption or cron loops.
- **`--mode=worker` (`deploy/docker-compose.cluster.yml`, `replicas: 2`)**: Opens no public HTTP listener; runs only the Valkey Streams `cg:workers` consumer, `XAUTOCLAIM` recovery, HDBSCAN auto-clustering (coordinated via Redis lock `rv:lock:recluster:<user_id>`), and anti-rot 404 checker (`192 MiB` limit per replica).

All cross-process state already flows through PostgreSQL, Valkey Streams, Valkey Pub/Sub (`realtime.Hub.RunPubSubBridge`), and shared blob volume—so splitting from single-node to `1 gateway + N workers` requires **zero application code changes**, only swapping compose files (`./deploy/install.sh --cluster`).

### 2. Zero-Overhead Optional OpenTelemetry Across All Three Runtimes

Distributed tracing is gated strictly by a single environment variable: `OTEL_EXPORTER_OTLP_ENDPOINT`.

- **When Unset (Default 2C4G Mode)**:
  - **Go** (`services/go-core/internal/telemetry/otel.go`): Registers `noop.NewTracerProvider()`. `HTTPMiddleware` and `UnaryClientInterceptor` execute an atomic bool check (`!IsEnabled()`) and pass through directly with zero span allocations; SSE streams (`/events/stream`) are always excluded from span wrapping.
  - **Python** (`services/py-intel/app/otel_tracing.py`): Returns early before importing `opentelemetry.*` modules, paying **0 MiB RAM** and zero startup latency.
  - **Next.js** (`apps/web/src/instrumentation.ts`, `next.config.ts`): Declares all `@opentelemetry/*` packages in `serverExternalPackages` and dynamically imports `@opentelemetry/api` in `tracedGoFetch` only when `OTEL_EXPORTER_OTLP_ENDPOINT` is non-empty (**0 bytes** in client JS bundles).
- **When Enabled (`./deploy/install.sh --cluster --observability`)**:
  - Starts Jaeger (`jaegertracing/all-in-one:1.62.0`, `--profile observability`, OTLP HTTP `:4318`, UI `:16686`).
  - Propagates W3C `traceparent` / `tracestate` across every hop:
    1. **Sync Search Path**: Next.js BFF (`tracedGoFetch`) -> Go Gateway HTTP (`HTTPMiddleware`) -> Python gRPC (`UnaryClientInterceptor` metadata -> `py_intel.EncodeQuery`).
    2. **Async Ingest Path**: Go Gateway HTTP -> Valkey Streams message fields (`traceparent`, `tracestate` via `InjectTraceFields`) -> Go Worker (`ExtractTraceFields`) -> Python gRPC metadata -> `py_intel.AnalyzeBatch`.

### 3. Strictly Opt-In Isolated `pprof` Debug Listener

`services/go-core/cmd/server/pprof.go` supports runtime profiling **only** when `PPROF_ADDR` (e.g., `127.0.0.1:6060`) is explicitly configured:

- Disabled by default (`PPROF_ADDR=""` starts zero listeners and zero goroutines).
- Mounted on its own dedicated `http.NewServeMux()`, isolated from the main API router (`api.Server` returns `404` on `/debug/pprof/`) and never proxied by Caddy (`deploy/Caddyfile` / `deploy/Caddyfile.cluster`).

## Empirical Evidence

Measured across live single-node and 9-container cluster deployments in this repository:

- **Default Single-Node Idle Footprint (`--mode=all`, OTel Noop, `PPROF_ADDR` unset)**:
  - Total 6-container idle RAM: **`153.8 MiB`** (`edge 17.42 + web 54.85 + go-core 8.38 + py-intel 36.92 + postgres 30.67 + redis 5.57`), well below the `600 MiB` budget.
  - `deploy-go-core` compressed pull size: **`10.2 MiB`** (`statically linked`, `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`).
  - `GET http://127.0.0.1:8080/debug/pprof/` returns **`HTTP 404`** by default; unit test `TestPprofDefaultDisabledAndOptInIsolated` confirms zero leakage on the main API mux and clean shutdown on `ctx.Done()`.
- **Cluster Split + Live Jaeger End-to-End Trace Verification (`deploy/docker-compose.cluster.yml --profile observability`)**:
  - 9-container cluster (`go-gateway`, 2x `go-worker`, `web`, `edge`, `py-intel`, `postgres`, `redis`, `jaeger`) booted healthy in **`6.7 s`**.
  - **Single Ingest TraceID** (`f570017935b3005d64973ac5ab6a39fd`, **4 spans**) spanned `recallvault-go-gateway -> Valkey Streams -> recallvault-go-worker -> recallvault-py-intel (py_intel.AnalyzeBatch)`.
  - **Single Search TraceID** (`7793bf9cd39c6140808c364957cbcc09`, **9 spans**) spanned `recallvault-web -> recallvault-go-gateway -> recallvault-py-intel (py_intel.EncodeQuery)`.
- **Zero Client Bundle Leakage**: Next.js production build verified **0 bytes** of `@opentelemetry/*` in `.next/static/chunks/`.

## Trade-offs & Migration Thresholds

### Trade-offs Accepted

- **Single Binary Contains Both Gateway and Worker Code**: A `--mode=worker` container ships the unused HTTP handler code (~2–3 MB inside the static binary). Since `go-core` compresses to only `10.2 MiB` total and never allocates gateway structs in worker mode, the operational simplicity of one image outweighs saving ~2 MB.
- **No Always-On Metrics Time-Series DB**: Without Prometheus/Grafana by default, historical latency trends are not stored unless `--profile observability` is enabled or JSON logs (`slog.NewJSONHandler`) are scraped externally. Live operational health is still exposed cheaply via `GET /direct/v1/health` (including `py-intel` RSS and pending batch telemetry).
- **100% Sampling When Tracing Is Enabled**: OTLP uses `AlwaysSample()` when opted in, which is ideal for debugging personal/homelab or staging bursts but must be dialed down under sustained high QPS.

### Quantified Migration Thresholds

| Concern | Stay on Current Design | Migrate When Exceeding | Target Evolution |
| :--- | :--- | :--- | :--- |
| **Trace Sampling & Backend** | `AlwaysSample()` -> single Jaeger in-memory (`MEMORY_MAX_TRACES=5000`) | Sustained `> 50` QPS with tracing enabled or need for `> 24 h` trace retention | Head/tail sampling (`ParentBased(TraceIDRatioBased(0.05))`) -> OpenTelemetry Collector -> Grafana Tempo / ClickHouse |
| **Metrics & Alerting** | Structured JSON logs + `/direct/v1/health` polling | Multi-node cluster requiring SLA dashboards and automated paging | Expose opt-in Prometheus `/metrics` on the internal debug listener (`METRICS_ADDR`) scraped by VictoriaMetrics/Prometheus |
| **Orchestration** | `deploy/install.sh` + Docker Compose (`--mode=all` or `--cluster`) | `> 3` physical hosts, multi-AZ failover, or automated rolling upgrades | Kubernetes Deployment (`go-gateway`) + HPA-scaled worker Deployment (`go-worker`) + StatefulSet Postgres/Valkey |
