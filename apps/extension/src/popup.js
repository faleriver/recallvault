import { normalizeServerUrl, serverOriginPermissionPattern } from "./extractor.js";

const form = document.getElementById("settings-form");
const serverUrlInput = document.getElementById("server-url");
const patInput = document.getElementById("pat-token");
const testBtn = document.getElementById("test-btn");
const clipBtn = document.getElementById("clip-btn");
const statusEl = document.getElementById("status");

function setStatus(text, tone = "") {
  statusEl.textContent = text;
  statusEl.className = `status ${tone}`.trim();
}

async function ensureHostPermission(serverUrl) {
  const originPattern = serverOriginPermissionPattern(serverUrl);
  const already = await chrome.permissions.contains({ origins: [originPattern] });
  if (already) return true;
  return chrome.permissions.request({ origins: [originPattern] });
}

async function init() {
  const stored = await chrome.storage.local.get(["serverUrl", "pat"]);
  if (stored.serverUrl) serverUrlInput.value = stored.serverUrl;
  if (stored.pat) patInput.value = stored.pat;
}

form.addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const cleanUrl = normalizeServerUrl(serverUrlInput.value);
    const pat = patInput.value.trim();
    if (!pat.startsWith("rv_pat_")) {
      setStatus("Token must start with rv_pat_", "err");
      return;
    }
    const granted = await ensureHostPermission(cleanUrl);
    if (!granted) {
      setStatus("Host permission denied for configured server origin", "err");
      return;
    }
    await chrome.storage.local.set({ serverUrl: cleanUrl, pat });
    serverUrlInput.value = cleanUrl;
    setStatus("Saved securely. Ready for Alt+S capture.", "ok");
  } catch (err) {
    setStatus(err instanceof Error ? err.message : "Invalid configuration", "err");
  }
});

testBtn.addEventListener("click", async () => {
  setStatus("Testing connection...");
  try {
    const cleanUrl = normalizeServerUrl(serverUrlInput.value);
    const pat = patInput.value.trim();
    const granted = await ensureHostPermission(cleanUrl);
    if (!granted) {
      setStatus("Host permission denied for server origin", "err");
      return;
    }
    const res = await chrome.runtime.sendMessage({
      type: "test-connection",
      serverUrl: cleanUrl,
      pat,
    });
    if (res?.ok) {
      setStatus(`Connected as ${res.username} ✓`, "ok");
    } else {
      setStatus(`Connection failed: ${res?.error || "unknown error"}`, "err");
    }
  } catch (err) {
    setStatus(err instanceof Error ? err.message : "Connection error", "err");
  }
});

clipBtn.addEventListener("click", async () => {
  setStatus("Clipping active tab...");
  const res = await chrome.runtime.sendMessage({ type: "capture-active-tab" });
  if (res?.ok) {
    setStatus(res.deduplicated ? "Already archived (dedup) ✓" : "Snapshot archived ✓", "ok");
  } else {
    setStatus(res?.error || "Clip failed", "err");
  }
});

void init();
