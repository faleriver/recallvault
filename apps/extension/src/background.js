import {
  buildIngestRequest,
  isCapturableUrl,
  normalizeServerUrl,
} from "./extractor.js";

const STORAGE_KEYS = ["serverUrl", "pat"];

async function setBadge(tabId, text, color) {
  try {
    await chrome.action.setBadgeBackgroundColor({ tabId, color });
    await chrome.action.setBadgeText({ tabId, text });
  } catch {
    // Tab may have closed
  }
}

function clearBadgeLater(tabId, delayMs = 3000) {
  setTimeout(() => {
    chrome.action.setBadgeText({ tabId, text: "" }).catch(() => {});
  }, delayMs);
}

/**
 * Injected into the active tab via chrome.scripting.executeScript.
 * Must be self-contained (cannot close over module imports).
 */
function injectedExtractDom() {
  const canonicalEl = document.querySelector('link[rel="canonical"]');
  const canonicalHref = canonicalEl?.getAttribute("href") || "";
  let url = window.location.href;
  if (canonicalHref) {
    try {
      const resolved = new URL(canonicalHref, window.location.href).toString();
      if (resolved.startsWith("http://") || resolved.startsWith("https://")) {
        url = resolved;
      }
    } catch {
      // Keep window.location.href
    }
  }

  const ogTitle =
    document.querySelector('meta[property="og:title"]')?.getAttribute("content") || "";
  const title = (ogTitle || document.title || url).trim();
  const ogImage =
    document.querySelector('meta[property="og:image"]')?.getAttribute("content") || "";
  const selectedText = (window.getSelection?.()?.toString() || "").trim();

  // Prefer main content container when available to reduce sidebar/nav noise
  const root =
    document.querySelector("article") ||
    document.querySelector("main") ||
    document.body;
  const clone = root ? root.cloneNode(true) : null;
  if (clone) {
    const noisySelectors = [
      "script",
      "style",
      "noscript",
      "iframe",
      "template",
      "svg",
      "canvas",
      "nav",
      "footer",
      "[aria-hidden='true']",
    ];
    for (const sel of noisySelectors) {
      clone.querySelectorAll(sel).forEach((el) => el.remove());
    }
    clone.querySelectorAll("*").forEach((el) => {
      for (const attr of Array.from(el.attributes)) {
        if (attr.name.toLowerCase().startsWith("on")) {
          el.removeAttribute(attr.name);
        }
      }
    });
  }

  return {
    url,
    title,
    og_image: ogImage,
    selected_text: selectedText,
    html_snapshot: clone ? clone.innerHTML : "",
  };
}

/**
 * Injects an isolated Shadow DOM toast into the active page that auto-dismisses after 2 seconds
 * without leaking any styles onto the host webpage.
 */
function injectedShowToast(message, isError) {
  const hostId = "__recallvault_clipper_toast_host__";
  const existing = document.getElementById(hostId);
  if (existing) existing.remove();

  const host = document.createElement("div");
  host.id = hostId;
  host.style.cssText =
    "position:fixed;top:16px;right:16px;z-index:2147483647;pointer-events:none;";
  const shadow = host.attachShadow({ mode: "closed" });

  const box = document.createElement("div");
  box.textContent = message;
  box.style.cssText = [
    "font-family:-apple-system,BlinkMacSystemFont,Inter,PingFang SC,sans-serif",
    "font-size:12px",
    "font-weight:600",
    "padding:9px 14px",
    "border-radius:10px",
    "color:#F4F4F5",
    `background:${isError ? "rgba(159,18,57,0.95)" : "rgba(17,19,24,0.94)"}`,
    `border:1px solid ${isError ? "rgba(251,113,133,0.5)" : "rgba(99,102,241,0.55)"}`,
    "box-shadow:0 10px 30px rgba(0,0,0,0.35)",
    "backdrop-filter:blur(8px)",
    "transition:opacity 200ms ease",
  ].join(";");

  shadow.appendChild(box);
  document.documentElement.appendChild(host);

  setTimeout(() => {
    box.style.opacity = "0";
    setTimeout(() => host.remove(), 220);
  }, 2000);
}

async function notifyTab(tabId, message, isError = false) {
  try {
    await chrome.scripting.executeScript({
      target: { tabId },
      func: injectedShowToast,
      args: [message, isError],
    });
  } catch {
    // Best-effort only
  }
}

async function captureActiveTab(tab) {
  if (!tab?.id) return { ok: false, error: "No active tab" };
  const tabId = tab.id;

  if (!isCapturableUrl(tab.url)) {
    await setBadge(tabId, "!", "#E11D48");
    clearBadgeLater(tabId, 2500);
    return { ok: false, error: "Cannot capture browser internal page" };
  }

  const stored = await chrome.storage.local.get(STORAGE_KEYS);
  if (!stored.serverUrl || !stored.pat) {
    await setBadge(tabId, "!", "#D97706");
    clearBadgeLater(tabId, 3000);
    await notifyTab(tabId, "RecallVault: Configure Server URL & rv_pat_ in extension popup", true);
    return { ok: false, error: "Extension not configured" };
  }

  await setBadge(tabId, "...", "#6366F1");

  try {
    const [{ result: snapshot }] = await chrome.scripting.executeScript({
      target: { tabId },
      func: injectedExtractDom,
    });
    if (!snapshot) {
      throw new Error("Empty DOM snapshot");
    }

    const req = buildIngestRequest(stored.serverUrl, stored.pat, snapshot);
    const resp = await fetch(req.endpoint, {
      method: req.method,
      headers: req.headers,
      body: req.body,
    });

    if (resp.status === 401 || resp.status === 403) {
      throw new Error("PAT rejected (401) — regenerate rv_pat_ in RecallVault Settings");
    }
    if (!resp.ok) {
      const errText = await resp.text();
      throw new Error(`HTTP ${resp.status}: ${errText.slice(0, 120)}`);
    }

    const dedup = resp.headers.get("X-Recall-Deduplicated") === "true";
    const data = await resp.json();
    await setBadge(tabId, "✓", "#10B981");
    clearBadgeLater(tabId, 3000);
    await notifyTab(
      tabId,
      dedup ? "RecallVault: Already archived (instant dedup)" : "RecallVault: Snapshot saved ✓",
      false,
    );
    return { ok: true, itemId: data.id, deduplicated: dedup };
  } catch (err) {
    const msg = err instanceof Error ? err.message : "Capture failed";
    await setBadge(tabId, "!", "#E11D48");
    clearBadgeLater(tabId, 4000);
    await notifyTab(tabId, `RecallVault: ${msg}`, true);
    return { ok: false, error: msg };
  }
}

chrome.commands.onCommand.addListener(async (command) => {
  if (command !== "capture-page") return;
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  await captureActiveTab(tab);
});

chrome.runtime.onMessage.addListener((message, _sender, sendResponse) => {
  if (message?.type === "capture-active-tab") {
    chrome.tabs
      .query({ active: true, currentWindow: true })
      .then(([tab]) => captureActiveTab(tab))
      .then((res) => sendResponse(res))
      .catch((err) => sendResponse({ ok: false, error: String(err) }));
    return true;
  }
  if (message?.type === "test-connection") {
    (async () => {
      try {
        const base = normalizeServerUrl(message.serverUrl);
        const pat = String(message.pat || "").trim();
        const resp = await fetch(`${base}/direct/v1/auth/verify`, {
          method: "GET",
          headers: { Authorization: `Bearer ${pat}` },
        });
        if (!resp.ok) {
          sendResponse({ ok: false, error: `HTTP ${resp.status} (check URL or rv_pat_)` });
          return;
        }
        const data = await resp.json();
        sendResponse({ ok: true, username: data.username || "verified" });
      } catch (err) {
        sendResponse({ ok: false, error: err instanceof Error ? err.message : String(err) });
      }
    })();
    return true;
  }
  return false;
});
