import http from "k6/http";
import { check, sleep } from "k6";
import { Counter, Rate, Trend } from "k6/metrics";

/**
 * RecallVault Bilingual Cmd+K Hybrid Search Benchmark (FTS + 384d E5 + 768d SigLIP 2 + RRF)
 *
 * Usage (via grafana/k6 container against live :8080 stack):
 *   docker run --rm --network host \
 *     -v "$(pwd)/benchmarks/k6:/scripts" \
 *     -e BASE_URL=http://127.0.0.1:8080 \
 *     -e SESSION_COOKIE="rv_session=..." \
 *     -e SUMMARY_OUT=/scripts/search_hybrid_summary.json \
 *     grafana/k6 run /scripts/search_hybrid.js
 */

const BASE_URL = (__ENV.BASE_URL || "http://127.0.0.1:8080").replace(/\/+$/, "");
const VUS = Number(__ENV.VUS || "6");
const STEADY_DURATION = __ENV.DURATION || "25s";
const THINK_TIME_S = Number(__ENV.THINK_TIME_S || "0.05");

const hybridModeRate = new Rate("hybrid_mode_rate");
const degradedFtsRate = new Rate("degraded_fts_rate");
const searchErrorRate = new Rate("search_error_rate");
const searchDurationMs = new Trend("search_http_duration_ms", true);
const serverLatencyMs = new Trend("search_server_latency_ms", true);
const hitsReturned = new Trend("search_hits_returned");
const hybridTotal = new Counter("hybrid_responses_total");
const degradedTotal = new Counter("degraded_responses_total");

// Bilingual ZH + EN Cmd+K queries spanning OCR screenshots, architecture notes, and webpages.
const QUERIES = [
  "数据库连接超时",
  "ECONNREFUSED",
  "pgvector HNSW iterative_scan",
  "ONNX 内存优化 sentencepiece",
  "Valkey Streams XAUTOCLAIM 死信队列",
  "OverlayFS Docker 镜像体积",
  "HDBSCAN 自动聚类 双语",
  "pure Go JPEG thumbnail sync.Pool",
  "singleflight SSRF protection",
  "Next.js RSC Shiki zero bundle",
  "SigLIP cross-modal cosine",
  "Web Worker SHA-256 deduplication",
  "OpenTelemetry traceparent",
  "anti-rot 404 dead link checker",
];

export const options = {
  summaryTrendStats: ["avg", "min", "med", "p(90)", "p(95)", "p(99)", "max"],
  stages: [
    { duration: "5s", target: VUS },
    { duration: STEADY_DURATION, target: VUS },
    { duration: "5s", target: 0 },
  ],
  thresholds: {
    search_error_rate: ["rate<0.01"],
    hybrid_mode_rate: ["rate>=0.95"],
    search_http_duration_ms: ["p(95)<500"],
  },
};

function resolveCookieHeader() {
  if (__ENV.SESSION_COOKIE) {
    return __ENV.SESSION_COOKIE;
  }
  if (__ENV.USERNAME && __ENV.PASSWORD) {
    const res = http.post(
      `${BASE_URL}/api/v1/auth/login`,
      JSON.stringify({ username: __ENV.USERNAME, password: __ENV.PASSWORD }),
      { headers: { "Content-Type": "application/json" } },
    );
    if (res.status !== 200) {
      throw new Error(`login failed: status=${res.status} body=${res.body}`);
    }
    const setCookie = res.headers["Set-Cookie"] || res.headers["set-cookie"] || "";
    const match = String(setCookie).match(/rv_session=[^;]+/);
    if (!match) {
      throw new Error("rv_session cookie not found in login response");
    }
    return match[0];
  }
  return "";
}

export function setup() {
  const cookie = resolveCookieHeader();
  const headers = cookie ? { Cookie: cookie } : {};

  // Warm up lazy-loaded ONNX models in py-intel so steady-state benchmark measures warm hybrid search.
  let warmed = false;
  for (let attempt = 1; attempt <= 20; attempt++) {
    const r = http.get(
      `${BASE_URL}/api/v1/search?q=${encodeURIComponent("ECONNREFUSED")}&limit=10`,
      { headers, timeout: "30s" },
    );
    if (r.status === 200) {
      try {
        const body = r.json();
        if (body.search_mode === "hybrid") {
          warmed = true;
          break;
        }
      } catch (_) {
        // retry warmup
      }
    }
    sleep(1.5);
  }

  // Prime one Chinese query as well.
  const zhWarm = http.get(
    `${BASE_URL}/api/v1/search?q=${encodeURIComponent("数据库连接超时")}&limit=10`,
    { headers, timeout: "30s" },
  );

  return {
    cookie,
    warmed,
    zhWarmStatus: zhWarm.status,
  };
}

export default function (data) {
  const q = QUERIES[(__VU + __ITER) % QUERIES.length];
  const headers = data.cookie ? { Cookie: data.cookie } : {};
  const url = `${BASE_URL}/api/v1/search?q=${encodeURIComponent(q)}&limit=20`;

  const res = http.get(url, { headers, tags: { endpoint: "search_hybrid" } });
  searchDurationMs.add(res.timings.duration);

  let parsed = null;
  let validJson = false;
  if (res.status === 200) {
    try {
      parsed = res.json();
      validJson = parsed !== null && typeof parsed.search_mode === "string" && Array.isArray(parsed.hits);
    } catch (_) {
      validJson = false;
    }
  }

  const ok = check(res, {
    "status is 200": (r) => r.status === 200,
    "valid search JSON": () => validJson,
  });

  searchErrorRate.add(!ok);

  if (validJson) {
    const isHybrid = parsed.search_mode === "hybrid" && parsed.degraded_fts_only === false;
    hybridModeRate.add(isHybrid);
    degradedFtsRate.add(!isHybrid);
    if (isHybrid) {
      hybridTotal.add(1);
    } else {
      degradedTotal.add(1);
    }
    if (typeof parsed.latency_ms === "number") {
      serverLatencyMs.add(parsed.latency_ms);
    }
    hitsReturned.add(parsed.hits.length);
  }

  if (THINK_TIME_S > 0) {
    sleep(THINK_TIME_S);
  }
}

export function handleSummary(data) {
  const dur = data.metrics.search_http_duration_ms ? data.metrics.search_http_duration_ms.values : {};
  const reqs = data.metrics.iterations ? data.metrics.iterations.values : {};
  const srv = data.metrics.search_server_latency_ms ? data.metrics.search_server_latency_ms.values : {};
  const hyb = data.metrics.hybrid_mode_rate ? data.metrics.hybrid_mode_rate.values : {};
  const err = data.metrics.search_error_rate ? data.metrics.search_error_rate.values : {};
  const hits = data.metrics.search_hits_returned ? data.metrics.search_hits_returned.values : {};

  const summary = {
    benchmark: "search_hybrid",
    timestamp: new Date().toISOString(),
    target: `${BASE_URL}/api/v1/search`,
    config: { vus: VUS, steady_duration: STEADY_DURATION, think_time_s: THINK_TIME_S, queries: QUERIES.length },
    requests_total: reqs.count || 0,
    qps: Number((reqs.rate || 0).toFixed(2)),
    error_rate: Number((err.rate || 0).toFixed(4)),
    hybrid_mode_ratio: Number((hyb.rate || 0).toFixed(4)),
    hybrid_responses: data.metrics.hybrid_responses_total ? data.metrics.hybrid_responses_total.values.count : 0,
    degraded_responses: data.metrics.degraded_responses_total ? data.metrics.degraded_responses_total.values.count : 0,
    http_duration_ms: {
      avg: Number((dur.avg || 0).toFixed(2)),
      p50: Number((dur.med || 0).toFixed(2)),
      p90: Number((dur["p(90)"] || 0).toFixed(2)),
      p95: Number((dur["p(95)"] || 0).toFixed(2)),
      p99: Number((dur["p(99)"] || 0).toFixed(2)),
      max: Number((dur.max || 0).toFixed(2)),
    },
    go_server_latency_ms: {
      avg: Number((srv.avg || 0).toFixed(2)),
      p50: Number((srv.med || 0).toFixed(2)),
      p95: Number((srv["p(95)"] || 0).toFixed(2)),
      p99: Number((srv["p(99)"] || 0).toFixed(2)),
    },
    avg_hits_per_query: Number((hits.avg || 0).toFixed(2)),
  };

  const out = {
    stdout: `\n=== search_hybrid summary ===\n${JSON.stringify(summary, null, 2)}\n`,
  };
  if (__ENV.SUMMARY_OUT) {
    out[__ENV.SUMMARY_OUT] = JSON.stringify(summary, null, 2) + "\n";
  }
  return out;
}
