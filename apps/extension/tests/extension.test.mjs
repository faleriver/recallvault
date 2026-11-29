import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import {
  MAX_PAYLOAD_BYTES,
  buildIngestRequest,
  buildWebpageIngestPayload,
  isCapturableUrl,
  normalizeServerUrl,
  sanitizeAndCapHtml,
  serverOriginPermissionPattern,
} from "../src/extractor.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const manifestPath = path.resolve(__dirname, "../manifest.json");

test("manifest.json adheres to Manifest V3 minimal permission security boundary", () => {
  const manifest = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  assert.equal(manifest.manifest_version, 3);
  assert.deepEqual(manifest.permissions, ["activeTab", "scripting", "storage"]);
  assert.equal(manifest.host_permissions, undefined, "must not request broad host_permissions at install");
  assert.ok(Array.isArray(manifest.optional_host_permissions));
  assert.equal(manifest.commands["capture-page"].suggested_key.default, "Alt+S");
  assert.equal(manifest.background.service_worker, "src/background.js");
  assert.deepEqual(manifest.background.scripts, ["src/background.js"]);
  assert.ok(manifest.browser_specific_settings?.gecko?.id, "Firefox MV3 gecko id required");
});

test("isCapturableUrl blocks internal browser schemes and allows http/https", () => {
  assert.equal(isCapturableUrl("https://example.com/article"), true);
  assert.equal(isCapturableUrl("http://localhost:8080/items/1"), true);
  assert.equal(isCapturableUrl("chrome://extensions"), false);
  assert.equal(isCapturableUrl("edge://settings"), false);
  assert.equal(isCapturableUrl("about:blank"), false);
  assert.equal(isCapturableUrl("moz-extension://abc/popup.html"), false);
  assert.equal(isCapturableUrl("file:///etc/passwd"), false);
  assert.equal(isCapturableUrl(""), false);
});

test("sanitizeAndCapHtml strips scripts, styles, iframes, inline handlers, and caps size", () => {
  const dirty = `
    <script>stealCookies()</script>
    <style>body{display:none}</style>
    <noscript>nojs</noscript>
    <iframe src="https://evil.example"></iframe>
    <article onclick="alert(1)"><a href="javascript:alert(2)">link</a><p>登录态私有正文 Protected Content</p></article>
  `;
  const clean = sanitizeAndCapHtml(dirty);
  assert.ok(!clean.includes("<script"));
  assert.ok(!clean.includes("<style"));
  assert.ok(!clean.includes("<noscript"));
  assert.ok(!clean.includes("<iframe"));
  assert.ok(!clean.includes("onclick="));
  assert.ok(!clean.includes("javascript:alert"));
  assert.ok(clean.includes("登录态私有正文 Protected Content"));

  // Hard payload ceiling <= 2 MiB
  const huge = "<p>" + "A".repeat(3 * 1024 * 1024) + "</p>";
  const { serialized } = buildWebpageIngestPayload({
    url: "https://internal.example.com/huge",
    title: "Huge Authenticated Doc",
    html_snapshot: huge,
  });
  assert.ok(Buffer.byteLength(serialized, "utf8") <= MAX_PAYLOAD_BYTES);
});

test("buildIngestRequest builds direct-to-Go Bearer rv_pat_ payload cleanly", () => {
  assert.equal(normalizeServerUrl("http://localhost:8080///"), "http://localhost:8080");
  assert.equal(serverOriginPermissionPattern("https://vault.example.com:8443/sub"), "https://vault.example.com:8443/*");

  const req = buildIngestRequest("http://localhost:8080/", "rv_pat_abc123", {
    url: "https://paywalled.example.com/post/42",
    title: "Paywalled Architecture Post",
    selected_text: "Critical quote from logged-in session",
    og_image: "https://paywalled.example.com/cover.png",
    html_snapshot: "<article><p>Rendered DOM behind login wall</p></article>",
  });

  assert.equal(req.endpoint, "http://localhost:8080/direct/v1/ingest/webpage");
  assert.equal(req.method, "POST");
  assert.equal(req.headers.Authorization, "Bearer rv_pat_abc123");
  assert.equal(req.payload.source_channel, "extension");
  assert.equal(req.payload.priority, "realtime");
  assert.equal(req.payload.selected_text, "Critical quote from logged-in session");

  assert.throws(
    () => buildIngestRequest("http://localhost:8080", "invalid_token", { url: "https://example.com" }),
    /rv_pat_/,
  );
});
