/**
 * Pure, dependency-free DOM extraction, sanitization, and payload assembly helpers
 * shared by the Manifest V3 background service worker and Node unit tests.
 */

export const MAX_PAYLOAD_BYTES = 2 * 1024 * 1024; // 2 MiB hard ceiling
export const MAX_HTML_BYTES = 1_850_000; // Leave headroom for JSON envelope & metadata

const BLOCKED_SCHEMES = [
  "chrome:",
  "chrome-extension:",
  "edge:",
  "about:",
  "moz-extension:",
  "file:",
  "data:",
  "javascript:",
  "view-source:",
];

/**
 * Returns true only for injectable http(s) webpages (gracefully ignores chrome://, about:, etc.).
 */
export function isCapturableUrl(rawUrl) {
  if (!rawUrl || typeof rawUrl !== "string") return false;
  const trimmed = rawUrl.trim();
  const lower = trimmed.toLowerCase();
  for (const scheme of BLOCKED_SCHEMES) {
    if (lower.startsWith(scheme)) return false;
  }
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

/**
 * Normalizes a self-hosted RecallVault origin string (e.g. "http://localhost:8080/") -> "http://localhost:8080".
 */
export function normalizeServerUrl(rawUrl) {
  const parsed = new URL(String(rawUrl || "").trim());
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error("Server URL must start with http:// or https://");
  }
  return `${parsed.origin}${parsed.pathname}`.replace(/\/+$/, "");
}

/**
 * Computes the narrowest host permission pattern for chrome.permissions.request (never <all_urls>).
 */
export function serverOriginPermissionPattern(rawUrl) {
  const parsed = new URL(normalizeServerUrl(rawUrl));
  return `${parsed.origin}/*`;
}

/**
 * Strips script/style/noscript/iframe/inline-handler noise from raw HTML string and enforces byte cap.
 */
export function sanitizeAndCapHtml(rawHtml, maxBytes = MAX_HTML_BYTES) {
  if (!rawHtml || typeof rawHtml !== "string") return "";

  let cleaned = rawHtml
    .replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi, "")
    .replace(/<style\b[^>]*>[\s\S]*?<\/style>/gi, "")
    .replace(/<noscript\b[^>]*>[\s\S]*?<\/noscript>/gi, "")
    .replace(/<iframe\b[^>]*>[\s\S]*?<\/iframe>/gi, "")
    .replace(/<template\b[^>]*>[\s\S]*?<\/template>/gi, "")
    .replace(/<svg\b[^>]*>[\s\S]*?<\/svg>/gi, "")
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(/\son[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, "")
    .replace(/(href|src)\s*=\s*(["'])\s*javascript:[^"']*\2/gi, '$1="#"')
    .replace(/\s{2,}/g, " ")
    .trim();

  const encoder = new TextEncoder();
  const encoded = encoder.encode(cleaned);
  if (encoded.byteLength > maxBytes) {
    // Truncate cleanly on UTF-8 byte boundary
    const decoder = new TextDecoder("utf-8", { fatal: false });
    cleaned = decoder.decode(encoded.subarray(0, maxBytes));
  }
  return cleaned;
}

/**
 * Assembles a validated JSON payload strictly <= 2 MiB for POST /direct/v1/ingest/webpage.
 */
export function buildWebpageIngestPayload(snapshot) {
  const url = String(snapshot?.url || "").trim();
  if (!isCapturableUrl(url)) {
    throw new Error(`Unsupported page URL: ${url}`);
  }
  const title = String(snapshot?.title || url).trim().slice(0, 512);
  const ogImage = String(snapshot?.og_image || "").trim().slice(0, 2048);
  const selectedText = String(snapshot?.selected_text || "").trim().slice(0, 16_384);
  let htmlSnapshot = sanitizeAndCapHtml(snapshot?.html_snapshot || "", MAX_HTML_BYTES);

  const build = (html) => ({
    url,
    title,
    html_snapshot: html,
    selected_text: selectedText,
    og_image: ogImage,
    source_channel: "extension",
    priority: "realtime",
  });

  let payload = build(htmlSnapshot);
  const encoder = new TextEncoder();
  let serialized = JSON.stringify(payload);
  while (encoder.encode(serialized).byteLength > MAX_PAYLOAD_BYTES && htmlSnapshot.length > 0) {
    htmlSnapshot = htmlSnapshot.slice(0, Math.floor(htmlSnapshot.length * 0.8));
    payload = build(htmlSnapshot);
    serialized = JSON.stringify(payload);
  }
  return { payload, serialized };
}

/**
 * Builds the fetch URL and headers for direct-to-Go webpage ingestion with rv_pat_ Bearer auth.
 */
export function buildIngestRequest(serverUrl, pat, snapshot) {
  const base = normalizeServerUrl(serverUrl);
  const token = String(pat || "").trim();
  if (!token.startsWith("rv_pat_")) {
    throw new Error("Personal Access Token must start with rv_pat_");
  }
  const { payload, serialized } = buildWebpageIngestPayload(snapshot);
  return {
    endpoint: `${base}/direct/v1/ingest/webpage`,
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${token}`,
    },
    body: serialized,
    payload,
  };
}
