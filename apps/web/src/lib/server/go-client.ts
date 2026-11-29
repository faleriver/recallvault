import type { SetupStatus, TicketResponse } from "@/lib/api-client";
import { getServerSession } from "./session";

export function getGoInternalUrl(): string {
  return (process.env.GO_INTERNAL_URL || "http://127.0.0.1:8081").replace(/\/+$/, "");
}

export function getInternalSecret(): string {
  return process.env.INTERNAL_SECRET || "dev-internal-secret-change-me-32b";
}

export function isDemoModeEnv(): boolean {
  const v = (process.env.DEMO_MODE || "").trim().toLowerCase();
  return v === "true" || v === "1" || v === "yes";
}

export interface ResolvedAuthContext {
  userId: string;
  username: string;
  role: "admin" | "demo";
  isDemo: boolean;
}

/**
 * Injects W3C traceparent/tracestate headers into outgoing BFF -> go-core fetch calls
 * ONLY when OTEL_EXPORTER_OTLP_ENDPOINT is configured (zero overhead when disabled).
 */
export async function tracedGoFetch(url: string, init: RequestInit = {}): Promise<Response> {
  if (!(process.env.OTEL_EXPORTER_OTLP_ENDPOINT || "").trim()) {
    return fetch(url, { ...init, cache: "no-store" });
  }

  const { SpanKind, SpanStatusCode, context, propagation, trace } = await import(
    "@opentelemetry/api"
  );
  const tracer = trace.getTracer("recallvault/web-bff");
  const method = (init.method || "GET").toUpperCase();
  const parsedPath = (() => {
    try {
      return new URL(url).pathname;
    } catch {
      return url;
    }
  })();

  return tracer.startActiveSpan(
    `bff -> go ${method} ${parsedPath}`,
    {
      kind: SpanKind.CLIENT,
      attributes: {
        "http.method": method,
        "url.path": parsedPath,
      },
    },
    async (span) => {
      try {
        const headers = new Headers(init.headers);
        const carrier: Record<string, string> = {};
        propagation.inject(context.active(), carrier);
        for (const [k, v] of Object.entries(carrier)) {
          headers.set(k, v);
        }
        const resp = await fetch(url, { ...init, headers, cache: "no-store" });
        span.setAttribute("http.response.status_code", resp.status);
        if (resp.status >= 500) {
          span.setStatus({ code: SpanStatusCode.ERROR });
        }
        return resp;
      } catch (err) {
        span.setStatus({
          code: SpanStatusCode.ERROR,
          message: err instanceof Error ? err.message : "fetch error",
        });
        throw err;
      } finally {
        span.end();
      }
    },
  );
}

/**
 * Calls go-core over internal Docker network, attaching X-Internal-Secret and optional X-User-ID.
 * Used strictly for control-plane JSON APIs (NEVER for large file uploads or SSE streams).
 */
export async function goInternalFetch(
  path: string,
  init: RequestInit = {},
  userId?: string,
): Promise<Response> {
  const headers = new Headers(init.headers);
  headers.set("X-Internal-Secret", getInternalSecret());
  if (userId) {
    headers.set("X-User-ID", userId);
  }
  return tracedGoFetch(`${getGoInternalUrl()}${path}`, {
    ...init,
    headers,
  });
}

export async function fetchSetupStatus(): Promise<SetupStatus> {
  const res = await fetch(`${getGoInternalUrl()}/api/v1/auth/status`, {
    cache: "no-store",
  });
  if (!res.ok) {
    return { initialized: false, demo_mode: isDemoModeEnv(), demo_loaded: false };
  }
  return (await res.json()) as SetupStatus;
}

export async function resolveServerAuth(): Promise<ResolvedAuthContext | null> {
  const session = await getServerSession();
  if (session) {
    return {
      userId: session.uid,
      username: session.username,
      role: session.role,
      isDemo: session.role === "demo",
    };
  }

  // Zero-login DEMO_MODE sandbox support
  if (isDemoModeEnv()) {
    return {
      userId: "", // Empty userId lets go-core resolve the EnsureDemoUser automatically
      username: "demo",
      role: "demo",
      isDemo: true,
    };
  }
  const status = await fetchSetupStatus();
  if (status.demo_mode) {
    return {
      userId: "",
      username: "demo",
      role: "demo",
      isDemo: true,
    };
  }
  return null;
}

/**
 * Calls go-core POST /internal/v1/tickets with X-Internal-Secret to mint a 30s HMAC short ticket
 * for direct browser-to-Go file upload or SSE connection.
 */
export async function mintShortTicket(
  scope: "upload" | "sse" | "all",
): Promise<{ status: number; data?: TicketResponse; error?: string }> {
  const auth = await resolveServerAuth();
  if (!auth) {
    return { status: 401, error: "authentication required" };
  }

  const targetUserId = auth.userId || (auth.isDemo ? "demo" : "");
  if (!targetUserId) {
    return { status: 401, error: "authentication required" };
  }

  const res = await goInternalFetch("/internal/v1/tickets", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ user_id: targetUserId, scope }),
  });
  if (!res.ok) {
    const text = await res.text();
    return { status: res.status, error: text };
  }
  return { status: 200, data: (await res.json()) as TicketResponse };
}
