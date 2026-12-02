# Security Policy & Threat Model

RecallVault is designed as a privacy-first, self-hosted personal knowledge vault. Security boundaries are enforced across all three runtimes (`apps/web`, `services/go-core`, `services/py-intel`) and the `Caddy 2` edge proxy.

## Trust Boundaries & Defense-in-Depth Controls

| Layer | Threat Mitigated | Implemented Control |
| :--- | :--- | :--- |
| **Edge (`Caddyfile`)** | Clickjacking, MIME sniffing, XSS exfiltration | Strips `Server` banner; enforces `Content-Security-Policy`, `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy`. Routes ONLY `/direct/*` to Go; internal endpoints (`/internal/*`, `/metrics`) are unreachable from external ports. |
| **Control Plane (`apps/web`)** | Session forgery, token theft, CSRF | `HttpOnly; SameSite=Lax` HMAC-SHA256 cookies; zero auth tokens in `localStorage`; production fail-fast if `SESSION_SECRET` is unset, `< 16` bytes, or left at the dev default; Next.js `middleware.ts` rejects cross-site mutations via `Sec-Fetch-Site` + `Origin` vs `Host`/`X-Forwarded-Host` checks (`403`). |
| **Authentication (`go-core`)** | Password cracking, credential stuffing, leaked PATs | Argon2id (`m=64 MiB, t=3, p=2`) password hashes with constant-time comparison; per-IP brute-force rate limiting (`10 req/min`, `429 Retry-After`) on `/api/v1/auth/login` and `/api/v1/auth/setup`; PATs (`rv_pat_`) stored strictly as SHA-256 digests with scoped permissions (`read`, `ingest:write`) and instant revocation; 30s HMAC tickets for upload/SSE and 15m scoped `blob:read` tickets. |
| **Outbound Fetching & Dead-Link Checker** | SSRF, DNS rebinding, memory exhaustion | Custom `DialContext` + `CheckRedirect` validate resolved IP addresses **after DNS lookup**, blocking loopback, RFC1918, CGNAT, link-local, AWS/GCP/Azure metadata (`169.254.169.254`), and IPv6 ULA/mapped ranges; strict `10 MiB` body cap via `io.LimitReader`. |
| **Blob Storage & Archived HTML** | Path traversal, polyglot uploads, stored XSS | Content-addressed sharded keys (`ab/cd/<sha256>`) validated against strict regex + `filepath.Rel`; streaming upload (`http.MaxBytesReader` + magic byte check, zero `io.ReadAll`); HTML sanitized via `bluemonday` and rendered server-side via RSC + Shiki (`0 bytes` of Shiki in client JS); raw attachments served with `X-Content-Type-Options: nosniff`. |
| **Inference Pool (`py-intel`)** | Lateral movement, unintended exposure | Zero public ports; internal Docker network gRPC only; never reads Valkey Streams and never connects to PostgreSQL. |
| **Diagnostics (`pprof`, `/metrics`)** | Memory/goroutine info disclosure | `pprof` is disabled by default (`PPROF_ADDR=""`) and binds only when explicitly opted in; `/metrics` is served internally on `go-core:8081` and never proxied by Caddy. |

## Reporting a Vulnerability

Please **do not** open a public GitHub Issue for security vulnerabilities. Instead, report privately via GitHub Security Advisories on [`faleriver/recallvault`](https://github.com/faleriver/recallvault/security/advisories/new) with reproduction steps, affected component/commit, and impact assessment.

We aim to acknowledge reports within 48 hours and publish a coordinated fix + advisory once verified.
