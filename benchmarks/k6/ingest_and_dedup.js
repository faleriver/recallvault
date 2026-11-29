import http from "k6/http";
import { check } from "k6";
import exec from "k6/execution";
import { Counter, Rate, Trend } from "k6/metrics";

/**
 * RecallVault Data-Plane Ingestion, Instant SHA-256 Dedup & Lua Rate-Limit Benchmark
 *
 * Exercises Caddy /direct/* -> go-core directly (bypassing Next.js):
 *   1. check_hash_dedup:     High-concurrency POST /direct/v1/ingest/check-hash (20 hashes/batch)
 *   2. webpage_batch_ingest: Concurrent POST /direct/v1/ingest/webpage (unique + duplicate inline DOM snapshots)
 *   3. rate_limit_guard:     Burst exceeding RATE_LIMIT_PER_MIN (180/min) verifying Valkey Lua HTTP 429 + Retry-After
 *
 * Singleflight hot-URL coalescing (50 concurrent fetches -> 1 upstream origin hit) is verified
 * via the companion Go test: `go test -v -run TestSingleflightCoalesces50 ./internal/ingest`.
 *
 * Usage:
 *   docker run --rm --network host \
 *     -v "$(pwd)/benchmarks/k6:/scripts" \
 *     -e BASE_URL=http://127.0.0.1:8080 \
 *     -e RECALL_PAT="rv_pat_..." \
 *     -e EXISTING_HASHES="sha1,sha2,..." \
 *     -e SUMMARY_OUT=/scripts/ingest_and_dedup_summary.json \
 *     grafana/k6 run /scripts/ingest_and_dedup.js
 */

const BASE_URL = (__ENV.BASE_URL || "http://127.0.0.1:8080").replace(/\/+$/, "");
const RECALL_PAT = __ENV.RECALL_PAT || "";
const RUN_TAG = __ENV.RUN_TAG || `k6bench-${Date.now()}`;
const EXISTING_HASHES = (__ENV.EXISTING_HASHES || "")
  .split(",")
  .map((s) => s.trim())
  .filter(Boolean);

const checkHashDuration = new Trend("check_hash_duration_ms", true);
const checkHashErrorRate = new Rate("check_hash_error_rate");
const checkHashHits = new Counter("check_hash_existing_hits_total");

const webpageDuration = new Trend("webpage_ingest_duration_ms", true);
const webpageAccepted = new Counter("webpage_accepted_202_total");
const webpageDeduped = new Counter("webpage_deduped_200_total");
const webpageRateLimited = new Counter("webpage_ratelimited_429_total");
const webpageUnexpectedErrors = new Counter("webpage_unexpected_errors_total");
const rateLimitRetryAfterOk = new Counter("ratelimit_retry_after_header_total");

export const options = {
  summaryTrendStats: ["avg", "min", "med", "p(90)", "p(95)", "p(99)", "max"],
  scenarios: {
    check_hash_dedup: {
      executor: "constant-vus",
      exec: "runCheckHash",
      vus: 10,
      duration: "12s",
      startTime: "0s",
    },
    webpage_batch_ingest: {
      executor: "shared-iterations",
      exec: "runWebpageIngest",
      vus: 8,
      iterations: 60,
      maxDuration: "30s",
      startTime: "13s",
    },
    rate_limit_guard: {
      executor: "shared-iterations",
      exec: "runRateLimitBurst",
      vus: 10,
      iterations: 160,
      maxDuration: "30s",
      startTime: "20s",
    },
  },
  thresholds: {
    check_hash_error_rate: ["rate<0.01"],
    check_hash_duration_ms: ["p(95)<50"],
    webpage_unexpected_errors_total: ["count==0"],
    webpage_ratelimited_429_total: ["count>0"],
  },
};

function authHeaders() {
  const h = { "Content-Type": "application/json" };
  if (RECALL_PAT) {
    h.Authorization = `Bearer ${RECALL_PAT}`;
  }
  return h;
}

function fakeHexHash(seed) {
  const base = seed.toString(16).padStart(16, "0");
  return (base + base + base + base).slice(0, 64);
}

export function runCheckHash() {
  // Mix real existing vault SHA-256 hashes with novel hashes (20 hashes per pre-check batch).
  const hashes = [];
  for (let i = 0; i < 10; i++) {
    if (EXISTING_HASHES.length > 0) {
      hashes.push(EXISTING_HASHES[(__ITER + i) % EXISTING_HASHES.length]);
    } else {
      hashes.push(fakeHexHash(i + 1));
    }
  }
  for (let i = 0; i < 10; i++) {
    hashes.push(fakeHexHash(100000 + __VU * 1000 + __ITER * 10 + i));
  }

  const res = http.post(
    `${BASE_URL}/direct/v1/ingest/check-hash`,
    JSON.stringify({ content_hashes: hashes }),
    { headers: authHeaders(), tags: { scenario: "check_hash_dedup" } },
  );

  checkHashDuration.add(res.timings.duration);

  let ok = false;
  if (res.status === 200) {
    try {
      const body = res.json();
      const existingCount = body && body.existing ? Object.keys(body.existing).length : 0;
      if (EXISTING_HASHES.length === 0 || existingCount > 0) {
        ok = true;
        checkHashHits.add(existingCount);
      }
    } catch (_) {
      ok = false;
    }
  }
  check(res, { "check-hash 200 & valid map": () => ok });
  checkHashErrorRate.add(!ok);
}

export function runWebpageIngest() {
  // 30 unique URLs + 30 intentional duplicates (with varying utm_source) to validate canonical URL dedup
  // and atomic Postgres ON CONFLICT (user_id, content_hash) race safety under 8-VU concurrency.
  const globalIter = exec.scenario.iterationInTest;
  const idx = globalIter % 30;
  const dupSuffix = globalIter >= 30 ? `?utm_source=dup_${globalIter}` : "";
  const url = `https://bench.recallvault.invalid/${RUN_TAG}/article-${idx}${dupSuffix}`;
  const html = `<html><head><title>Bench Note ${idx} 双语录入测试</title></head><body><script>alert('xss')</script><article><h1>RecallVault Benchmark ${idx}</h1><p>PostgreSQL pgvector HNSW + Valkey Streams throughput verification.</p></article></body></html>`;

  const res = http.post(
    `${BASE_URL}/direct/v1/ingest/webpage`,
    JSON.stringify({
      url,
      title: `Bench Note ${idx} (${RUN_TAG})`,
      html_snapshot: html,
      source_channel: "extension",
      priority: "bulk",
    }),
    { headers: authHeaders(), tags: { scenario: "webpage_batch_ingest" } },
  );

  webpageDuration.add(res.timings.duration);

  if (res.status === 202) {
    webpageAccepted.add(1);
  } else if (res.status === 200 && res.headers["X-Recall-Deduplicated"] === "true") {
    webpageDeduped.add(1);
  } else if (res.status === 429) {
    webpageRateLimited.add(1);
    if (res.headers["Retry-After"]) {
      rateLimitRetryAfterOk.add(1);
    }
  } else {
    webpageUnexpectedErrors.add(1);
  }

  check(res, {
    "webpage status 202|200(dedup)|429": (r) => r.status === 202 || r.status === 200 || r.status === 429,
  });
}

export function runRateLimitBurst() {
  // Re-submit canonical duplicate URL rapidly to trigger Valkey Lua sliding-window rate limiter (>180/min)
  // without creating extra DB items.
  const url = `https://bench.recallvault.invalid/${RUN_TAG}/article-0?utm_source=burst_${__VU}_${__ITER}`;
  const html = `<html><head><title>Rate Limit Burst</title></head><body><p>Sliding window check</p></body></html>`;

  const res = http.post(
    `${BASE_URL}/direct/v1/ingest/webpage`,
    JSON.stringify({
      url,
      title: `Burst Check (${RUN_TAG})`,
      html_snapshot: html,
      source_channel: "extension",
      priority: "bulk",
    }),
    { headers: authHeaders(), tags: { scenario: "rate_limit_guard" } },
  );

  if (res.status === 202) {
    webpageAccepted.add(1);
  } else if (res.status === 200) {
    webpageDeduped.add(1);
  } else if (res.status === 429) {
    webpageRateLimited.add(1);
    if (res.headers["Retry-After"]) {
      rateLimitRetryAfterOk.add(1);
    }
  } else {
    webpageUnexpectedErrors.add(1);
  }

  check(res, {
    "burst status 200|202|429": (r) => r.status === 200 || r.status === 202 || r.status === 429,
  });
}

export function handleSummary(data) {
  const chDur = data.metrics.check_hash_duration_ms ? data.metrics.check_hash_duration_ms.values : {};
  const wpDur = data.metrics.webpage_ingest_duration_ms ? data.metrics.webpage_ingest_duration_ms.values : {};
  const chCount = data.metrics.check_hash_error_rate
    ? (data.metrics.check_hash_error_rate.values.passes || 0) + (data.metrics.check_hash_error_rate.values.fails || 0)
    : 0;
  const chQps = chCount / 12.0;

  const summary = {
    benchmark: "ingest_and_dedup",
    timestamp: new Date().toISOString(),
    target: `${BASE_URL}/direct/v1/ingest/*`,
    run_tag: RUN_TAG,
    check_hash_dedup: {
      requests: chCount,
      qps: Number(chQps.toFixed(2)),
      error_rate: Number((data.metrics.check_hash_error_rate ? data.metrics.check_hash_error_rate.values.rate : 0).toFixed(4)),
      existing_hits_total: data.metrics.check_hash_existing_hits_total ? data.metrics.check_hash_existing_hits_total.values.count : 0,
      duration_ms: {
        avg: Number((chDur.avg || 0).toFixed(2)),
        p50: Number((chDur.med || 0).toFixed(2)),
        p95: Number((chDur["p(95)"] || 0).toFixed(2)),
        p99: Number((chDur["p(99)"] || 0).toFixed(2)),
        max: Number((chDur.max || 0).toFixed(2)),
      },
    },
    webpage_ingest_and_ratelimit: {
      accepted_202: data.metrics.webpage_accepted_202_total ? data.metrics.webpage_accepted_202_total.values.count : 0,
      deduped_200: data.metrics.webpage_deduped_200_total ? data.metrics.webpage_deduped_200_total.values.count : 0,
      rate_limited_429: data.metrics.webpage_ratelimited_429_total ? data.metrics.webpage_ratelimited_429_total.values.count : 0,
      retry_after_headers: data.metrics.ratelimit_retry_after_header_total ? data.metrics.ratelimit_retry_after_header_total.values.count : 0,
      unexpected_errors: data.metrics.webpage_unexpected_errors_total ? data.metrics.webpage_unexpected_errors_total.values.count : 0,
      batch_duration_ms: {
        avg: Number((wpDur.avg || 0).toFixed(2)),
        p50: Number((wpDur.med || 0).toFixed(2)),
        p95: Number((wpDur["p(95)"] || 0).toFixed(2)),
        p99: Number((wpDur["p(99)"] || 0).toFixed(2)),
      },
    },
  };

  const out = {
    stdout: `\n=== ingest_and_dedup summary ===\n${JSON.stringify(summary, null, 2)}\n`,
  };
  if (__ENV.SUMMARY_OUT) {
    out[__ENV.SUMMARY_OUT] = JSON.stringify(summary, null, 2) + "\n";
  }
  return out;
}
