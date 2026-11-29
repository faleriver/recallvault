import type { CheckHashResponse, ItemSummary, TicketResponse } from "@/lib/api-client";

export interface UploadProgress {
  phase: "hashing" | "dedup" | "uploading" | "done";
  total: number;
  hashed: number;
  deduplicated: number;
  uploaded: number;
  failed: number;
  errors: string[];
}

export interface DirectUploadOptions {
  priority?: "realtime" | "bulk";
  sourceChannel?: "web_drop" | "agent" | "extension" | "bot";
  maxConcurrency?: number;
  onProgress?: (progress: UploadProgress) => void;
  onItemUploaded?: (item: ItemSummary) => void;
}

async function mintUploadTicket(): Promise<{ ticket: string; expiresAtMs: number }> {
  const res = await fetch("/api/v1/tickets/upload", {
    method: "POST",
    credentials: "same-origin",
  });
  if (!res.ok) {
    throw new Error(`Failed to mint upload ticket (${res.status})`);
  }
  const data = (await res.json()) as TicketResponse;
  return {
    ticket: data.ticket,
    expiresAtMs: Date.parse(data.expires_at),
  };
}

async function hashFilesInWorker(
  files: File[],
  onHashed: (count: number) => void,
): Promise<Map<File, string>> {
  const result = new Map<File, string>();
  if (files.length === 0) return result;

  // Use dedicated Web Worker so hashing hundreds of screenshots never blocks 60fps UI
  const worker = new Worker(new URL("../workers/hash.worker.ts", import.meta.url), {
    type: "module",
  });

  try {
    let completed = 0;
    for (let i = 0; i < files.length; i++) {
      const file = files[i];
      const id = `f-${i}`;
      const sha = await new Promise<string>((resolve, reject) => {
        const handleMsg = (ev: MessageEvent<{ id: string; sha256Hex?: string; error?: string }>) => {
          if (ev.data.id !== id) return;
          worker.removeEventListener("message", handleMsg);
          if (ev.data.error || !ev.data.sha256Hex) {
            reject(new Error(ev.data.error || "worker hash error"));
          } else {
            resolve(ev.data.sha256Hex);
          }
        };
        worker.addEventListener("message", handleMsg);
        worker.postMessage({ id, file });
      });
      result.set(file, sha);
      completed++;
      onHashed(completed);
    }
  } finally {
    worker.terminate();
  }
  return result;
}

/**
 * Zero-proxy direct browser -> Go ingestion pipeline:
 * 1. Computes SHA-256 off main thread in Web Worker.
 * 2. Calls Go /direct/v1/ingest/check-hash directly to skip duplicates with 0 bytes transferred.
 * 3. Streams remaining files directly to Go /direct/v1/ingest/file (max 4 concurrent, auto-refreshing 30s tickets).
 */
export async function directUploadFiles(
  files: File[],
  options: DirectUploadOptions = {},
): Promise<UploadProgress> {
  const maxConcurrency = Math.min(Math.max(options.maxConcurrency ?? 4, 1), 4);
  const priority = options.priority ?? (files.length > 3 ? "bulk" : "realtime");
  const sourceChannel = options.sourceChannel ?? "web_drop";

  const progress: UploadProgress = {
    phase: "hashing",
    total: files.length,
    hashed: 0,
    deduplicated: 0,
    uploaded: 0,
    failed: 0,
    errors: [],
  };
  const emit = () => options.onProgress?.({ ...progress, errors: [...progress.errors] });
  emit();

  if (files.length === 0) {
    progress.phase = "done";
    emit();
    return progress;
  }

  // Step 1: Hash in Web Worker
  const fileHashes = await hashFilesInWorker(files, (n) => {
    progress.hashed = n;
    emit();
  });

  // Step 2: Mint 30s short ticket & batch check-hash straight against Go
  progress.phase = "dedup";
  emit();

  let ticketState = await mintUploadTicket();
  const ensureFreshTicket = async (): Promise<string> => {
    if (Date.now() > ticketState.expiresAtMs - 6_000) {
      ticketState = await mintUploadTicket();
    }
    return ticketState.ticket;
  };

  const uniqueHashes = Array.from(new Set(fileHashes.values()));
  let existingMap: Record<string, string> = {};
  try {
    const checkRes = await fetch("/direct/v1/ingest/check-hash", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Recall-Ticket": await ensureFreshTicket(),
      },
      body: JSON.stringify({ content_hashes: uniqueHashes }),
    });
    if (checkRes.ok) {
      const parsed = (await checkRes.json()) as CheckHashResponse;
      existingMap = parsed.existing || {};
    }
  } catch {
    // Non-fatal; Go /direct/v1/ingest/file also deduplicates idempotently.
  }

  const seenInBatch = new Set<string>();
  const toUpload: File[] = [];
  for (const file of files) {
    const h = fileHashes.get(file);
    if (h && (existingMap[h] || seenInBatch.has(h))) {
      progress.deduplicated++;
      continue;
    }
    if (h) seenInBatch.add(h);
    toUpload.push(file);
  }

  // Step 3: Upload remaining files directly to Go with max 4 concurrent workers
  progress.phase = "uploading";
  emit();

  let cursor = 0;
  const workerFn = async () => {
    while (true) {
      const idx = cursor++;
      if (idx >= toUpload.length) return;
      const file = toUpload[idx];
      try {
        const ticket = await ensureFreshTicket();
        const form = new FormData();
        form.append("file", file);
        form.append("title", file.name);
        form.append("source_channel", sourceChannel);
        form.append("priority", priority);

        const res = await fetch("/direct/v1/ingest/file", {
          method: "POST",
          headers: {
            "X-Recall-Ticket": ticket,
          },
          body: form,
        });
        if (!res.ok) {
          const text = await res.text();
          progress.failed++;
          progress.errors.push(`${file.name}: ${res.status} ${text.slice(0, 120)}`);
        } else if (res.headers.get("X-Recall-Deduplicated") === "true") {
          progress.deduplicated++;
          const item = (await res.json()) as ItemSummary;
          options.onItemUploaded?.(item);
        } else {
          progress.uploaded++;
          const item = (await res.json()) as ItemSummary;
          options.onItemUploaded?.(item);
        }
      } catch (err) {
        progress.failed++;
        progress.errors.push(`${file.name}: ${err instanceof Error ? err.message : "upload error"}`);
      }
      emit();
    }
  };

  await Promise.all(
    Array.from({ length: Math.min(maxConcurrency, toUpload.length) }, () => workerFn()),
  );

  progress.phase = "done";
  emit();
  return progress;
}

export async function directIngestUrl(url: string): Promise<ItemSummary> {
  const { ticket } = await mintUploadTicket();
  const res = await fetch("/direct/v1/ingest/webpage", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Recall-Ticket": ticket,
    },
    body: JSON.stringify({
      url,
      source_channel: "web_drop",
      priority: "realtime",
    }),
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `URL capture failed (${res.status})`);
  }
  return (await res.json()) as ItemSummary;
}

export async function directImportBookmarks(file: File): Promise<{
  total_parsed: number;
  queued: number;
  deduplicated: number;
}> {
  const { ticket } = await mintUploadTicket();
  const form = new FormData();
  form.append("file", file);
  const res = await fetch("/direct/v1/ingest/bookmarks", {
    method: "POST",
    headers: { "X-Recall-Ticket": ticket },
    body: form,
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `Bookmarks import failed (${res.status})`);
  }
  return (await res.json()) as { total_parsed: number; queued: number; deduplicated: number };
}

/**
 * Streams a Memos-style Markdown quick note directly to Go /direct/v1/ingest/file
 * using a 30s upload ticket (zero Next.js proxying).
 */
export async function directIngestNote(title: string, markdown: string): Promise<ItemSummary> {
  const content = markdown.trim();
  if (!content) {
    throw new Error("Note content cannot be empty");
  }
  const cleanTitle =
    title.trim() ||
    content
      .split("\n")[0]
      .replace(/^#+\s*/, "")
      .trim()
      .slice(0, 96) ||
    "Quick Note";

  const { ticket } = await mintUploadTicket();
  const noteFile = new File([content], "quick-note.md", {
    type: "text/plain;charset=utf-8",
  });
  const form = new FormData();
  form.append("file", noteFile);
  form.append("title", cleanTitle);
  form.append("source_channel", "web_drop");
  form.append("priority", "realtime");

  const res = await fetch("/direct/v1/ingest/file", {
    method: "POST",
    headers: {
      "X-Recall-Ticket": ticket,
    },
    body: form,
  });
  if (!res.ok) {
    const errText = await res.text();
    throw new Error(errText || `Note capture failed (${res.status})`);
  }
  return (await res.json()) as ItemSummary;
}
