"use client";

import {
  AlertTriangle,
  Bookmark,
  CheckCircle2,
  FolderOpen,
  Globe,
  Image as ImageIcon,
  Layers,
  Link2,
  Loader2,
  LogOut,
  Plus,
  RefreshCw,
  Search,
  Settings,
  Share2,
  Sparkles,
  Upload,
} from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";
import type {
  AutoCluster,
  Collection,
  ItemListResponse,
  ItemSummary,
  TicketResponse,
} from "@/lib/api-client";
import {
  directImportBookmarks,
  directIngestUrl,
  directUploadFiles,
  type UploadProgress,
} from "@/lib/direct-upload";
import { CommandSearch } from "./CommandSearch";
import { ThemeToggle } from "./ThemeToggle";
import { VirtualMasonry } from "./VirtualMasonry";

interface VaultWorkspaceProps {
  username: string;
  isDemo: boolean;
  initialItems: ItemSummary[];
  initialNextCursor: string | null;
  initialClusters: AutoCluster[];
  initialCollections: Collection[];
}

type ActiveFilter =
  | { type: "all" }
  | { type: "kind"; kind: string }
  | { type: "dead_404" }
  | { type: "cluster"; clusterId: string; label: string };

interface SSEPayload {
  type: string;
  item_id?: string;
  ingest_status?: ItemSummary["ingest_status"];
  link_status?: ItemSummary["link_status"];
  cluster_count?: number;
  ocr_preview?: string;
}

async function collectDroppedFiles(dataTransfer: DataTransfer): Promise<File[]> {
  const files: File[] = [];
  const entries: FileSystemEntry[] = [];
  if (dataTransfer.items) {
    for (let i = 0; i < dataTransfer.items.length; i++) {
      const entry = dataTransfer.items[i].webkitGetAsEntry?.();
      if (entry) entries.push(entry);
    }
  }
  if (entries.length === 0) {
    return Array.from(dataTransfer.files);
  }

  const walk = async (entry: FileSystemEntry): Promise<void> => {
    if (entry.isFile) {
      const file = await new Promise<File | null>((resolve) => {
        (entry as FileSystemFileEntry).file(
          (f) => resolve(f),
          () => resolve(null),
        );
      });
      if (file) files.push(file);
    } else if (entry.isDirectory) {
      const reader = (entry as FileSystemDirectoryEntry).createReader();
      let batch: FileSystemEntry[] = [];
      do {
        batch = await new Promise<FileSystemEntry[]>((resolve) => {
          reader.readEntries(
            (res) => resolve(res),
            () => resolve([]),
          );
        });
        for (const child of batch) {
          await walk(child);
        }
      } while (batch.length > 0);
    }
  };

  for (const e of entries) {
    await walk(e);
  }
  return files;
}

export function VaultWorkspace({
  username,
  isDemo,
  initialItems,
  initialNextCursor,
  initialClusters,
  initialCollections,
}: VaultWorkspaceProps) {
  const router = useRouter();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const bookmarksInputRef = useRef<HTMLInputElement>(null);

  const [items, setItems] = useState<ItemSummary[]>(initialItems);
  const [nextCursor, setNextCursor] = useState<string | null>(initialNextCursor);
  const [loadingMore, setLoadingMore] = useState(false);
  const [clusters, setClusters] = useState<AutoCluster[]>(initialClusters);
  const [collections] = useState<Collection[]>(initialCollections);
  const [filter, setFilter] = useState<ActiveFilter>({ type: "all" });

  const [searchOpen, setSearchOpen] = useState(false);
  const [sseConnected, setSseConnected] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [uploadProgress, setUploadProgress] = useState<UploadProgress | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);
  const [urlInput, setUrlInput] = useState("");
  const [capturingUrl, setCapturingUrl] = useState(false);
  const [reclustering, setReclustering] = useState(false);

  const showToast = useCallback((msg: string) => {
    setToastMsg(msg);
    setTimeout(() => {
      setToastMsg((cur) => (cur === msg ? null : cur));
    }, 4500);
  }, []);

  const fetchFeed = useCallback(
    async (nextFilter: ActiveFilter, cursor: string | null, append: boolean) => {
      const params = new URLSearchParams({ limit: "60" });
      if (nextFilter.type === "kind") params.set("kind", nextFilter.kind);
      if (nextFilter.type === "dead_404") params.set("link_status", "dead_404");
      if (nextFilter.type === "cluster") params.set("cluster_id", nextFilter.clusterId);
      if (cursor) params.set("cursor", cursor);

      if (append) setLoadingMore(true);
      try {
        const res = await fetch(`/api/v1/items?${params.toString()}`, {
          credentials: "same-origin",
        });
        if (!res.ok) return;
        const data = (await res.json()) as ItemListResponse;
        setItems((prev) => (append ? [...prev, ...data.items] : data.items));
        setNextCursor(data.items.length >= 60 ? (data.next_cursor ?? null) : null);
      } finally {
        if (append) setLoadingMore(false);
      }
    },
    [],
  );

  const handleFilterChange = (next: ActiveFilter) => {
    setFilter(next);
    void fetchFeed(next, null, false);
  };

  const handleLoadMore = useCallback(() => {
    if (!nextCursor || loadingMore) return;
    void fetchFeed(filter, nextCursor, true);
  }, [fetchFeed, filter, nextCursor, loadingMore]);

  // Direct-to-Go SSE real-time stream (NEVER proxied through Next.js!)
  useEffect(() => {
    let closed = false;
    let es: EventSource | null = null;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

    const connect = async () => {
      if (closed) return;
      try {
        const res = await fetch("/api/v1/tickets/sse", {
          method: "POST",
          credentials: "same-origin",
        });
        if (!res.ok) throw new Error("sse ticket failed");
        const { ticket } = (await res.json()) as TicketResponse;
        if (closed) return;

        es = new EventSource(`/direct/v1/events/stream?ticket=${encodeURIComponent(ticket)}`);
        es.addEventListener("connected", () => setSseConnected(true));

        const handleStatusEvent = (ev: MessageEvent) => {
          try {
            const payload = JSON.parse(ev.data) as SSEPayload;
            if (!payload.item_id) return;
            setItems((prev) =>
              prev.map((item) =>
                item.id === payload.item_id
                  ? {
                      ...item,
                      ingest_status: payload.ingest_status ?? item.ingest_status,
                      link_status: payload.link_status ?? item.link_status,
                      ocr_text_preview: payload.ocr_preview || item.ocr_text_preview,
                    }
                  : item,
              ),
            );
          } catch {
            // Ignore malformed SSE payload
          }
        };

        const handleClustersUpdated = async () => {
          try {
            const cRes = await fetch("/api/v1/clusters", { credentials: "same-origin" });
            if (cRes.ok) {
              const next = (await cRes.json()) as AutoCluster[];
              setClusters(next);
            }
          } catch {
            // Ignore transient refresh failure
          }
        };

        es.addEventListener("item.processing", handleStatusEvent);
        es.addEventListener("item.ready", handleStatusEvent);
        es.addEventListener("item.failed", handleStatusEvent);
        es.addEventListener("item.link_status", handleStatusEvent);
        es.addEventListener("clusters.updated", handleClustersUpdated);
        es.onerror = () => {
          setSseConnected(false);
          es?.close();
          if (!closed) {
            reconnectTimer = setTimeout(connect, 4000);
          }
        };
      } catch {
        setSseConnected(false);
        if (!closed) {
          reconnectTimer = setTimeout(connect, 5000);
        }
      }
    };

    void connect();
    return () => {
      closed = true;
      es?.close();
      if (reconnectTimer) clearTimeout(reconnectTimer);
    };
  }, []);

  const handleUploadFiles = useCallback(
    async (files: File[]) => {
      if (files.length === 0) return;
      try {
        const summary = await directUploadFiles(files, {
          maxConcurrency: 4,
          onProgress: (p) => setUploadProgress(p),
          onItemUploaded: (item) => {
            setItems((prev) => {
              if (prev.some((x) => x.id === item.id)) return prev;
              return [item, ...prev];
            });
          },
        });
        showToast(
          `Uploaded ${summary.uploaded} · Instant dedup skipped ${summary.deduplicated}${
            summary.failed > 0 ? ` · Failed ${summary.failed}` : ""
          }`,
        );
        setTimeout(() => setUploadProgress(null), 3500);
      } catch (err) {
        showToast(err instanceof Error ? err.message : "Upload failed");
        setUploadProgress(null);
      }
    },
    [showToast],
  );

  // Global keyboard shortcuts: Cmd+K / Ctrl+K search + Ctrl+V paste image or URL
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSearchOpen((prev) => !prev);
      }
    };
    const onPaste = async (e: ClipboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      const clipFiles = Array.from(e.clipboardData?.files ?? []);
      if (clipFiles.length > 0) {
        e.preventDefault();
        await handleUploadFiles(clipFiles);
        return;
      }
      const text = e.clipboardData?.getData("text/plain")?.trim() || "";
      if (/^https?:\/\/\S+$/i.test(text)) {
        e.preventDefault();
        showToast(`Capturing ${text}...`);
        try {
          const item = await directIngestUrl(text);
          setItems((prev) => (prev.some((x) => x.id === item.id) ? prev : [item, ...prev]));
          showToast(`Archived webpage: ${item.title}`);
        } catch (err) {
          showToast(err instanceof Error ? err.message : "URL capture failed");
        }
      }
    };

    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("paste", onPaste);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("paste", onPaste);
    };
  }, [handleUploadFiles, showToast]);

  const handleCaptureUrlSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const u = urlInput.trim();
    if (!u) return;
    setCapturingUrl(true);
    try {
      const item = await directIngestUrl(u);
      setUrlInput("");
      setItems((prev) => (prev.some((x) => x.id === item.id) ? prev : [item, ...prev]));
      showToast(`Archived ${item.title}`);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "URL capture failed");
    } finally {
      setCapturingUrl(false);
    }
  };

  const handleBookmarksFile = async (file: File) => {
    showToast(`Importing ${file.name}...`);
    try {
      const res = await directImportBookmarks(file);
      showToast(
        `Imported ${res.queued} bookmarks (${res.deduplicated} skipped duplicates, ${res.total_parsed} parsed)`,
      );
      void fetchFeed(filter, null, false);
    } catch (err) {
      showToast(err instanceof Error ? err.message : "Bookmark import failed");
    }
  };

  const handleRecluster = async () => {
    setReclustering(true);
    try {
      const res = await fetch("/api/v1/clusters/recluster", {
        method: "POST",
        credentials: "same-origin",
      });
      if (res.ok) {
        const next = (await res.json()) as AutoCluster[];
        setClusters(next);
        showToast(`HDBSCAN discovered ${next.length} auto-topics`);
      } else if (res.status === 429) {
        const retry = res.headers.get("Retry-After") || "60";
        showToast(`Demo cooldown active — try re-clustering again in ${retry}s`);
      } else if (res.status === 409) {
        showToast("Auto-clustering is already running in background");
      } else {
        showToast("Reclustering requires embedded items and py-intel online");
      }
    } finally {
      setReclustering(false);
    }
  };

  const handleLogout = async () => {
    await fetch("/api/v1/auth/logout", { method: "POST", credentials: "same-origin" });
    router.push("/login");
    router.refresh();
  };

  return (
    <div
      className="relative flex h-screen w-full overflow-hidden bg-zinc-50 dark:bg-[#0A0B0E]"
      onDragOver={(e) => {
        e.preventDefault();
        if (!dragging) setDragging(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setDragging(false);
      }}
      onDrop={async (e) => {
        e.preventDefault();
        setDragging(false);
        const files = await collectDroppedFiles(e.dataTransfer);
        await handleUploadFiles(files);
      }}
    >
      {/* Drag & Drop Fullscreen Overlay */}
      {dragging && (
        <div className="pointer-events-none fixed inset-0 z-40 flex items-center justify-center bg-indigo-950/50 backdrop-blur-xs">
          <div className="rounded-2xl border-2 border-dashed border-indigo-400 bg-zinc-950/90 px-12 py-10 text-center shadow-2xl">
            <Upload className="mx-auto h-10 w-10 text-indigo-400" />
            <p className="mt-3 text-base font-semibold text-white">
              Drop screenshots or folders anywhere
            </p>
            <p className="mt-1 text-xs text-zinc-400">
              Web Worker SHA-256 instant dedup · 4-way parallel direct upload to Go
            </p>
          </div>
        </div>
      )}

      {/* Left Sidebar */}
      <aside className="hidden w-60 shrink-0 flex-col border-r border-zinc-200 bg-white/80 dark:border-zinc-800/80 dark:bg-[#0E1015] md:flex">
        <div className="flex h-14 items-center justify-between border-b border-zinc-200 px-4 dark:border-zinc-800/80">
          <div className="flex items-center gap-2.5">
            <div className="flex h-7 w-7 items-center justify-center rounded-lg bg-gradient-to-br from-indigo-500 to-violet-600 text-xs font-bold text-white shadow-sm">
              R
            </div>
            <div>
              <p className="text-sm font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">
                RecallVault
              </p>
              <p className="text-[10px] text-zinc-500">
                {isDemo ? "Public Demo Sandbox" : username}
              </p>
            </div>
          </div>
          <ThemeToggle />
        </div>

        <div className="p-3">
          <button
            type="button"
            onClick={() => setSearchOpen(true)}
            className="flex w-full items-center justify-between rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-2 text-xs text-zinc-500 transition hover:border-indigo-400 hover:text-zinc-900 dark:border-zinc-800 dark:bg-zinc-900/70 dark:text-zinc-400 dark:hover:border-indigo-500/50 dark:hover:text-zinc-200"
          >
            <span className="inline-flex items-center gap-2">
              <Search className="h-3.5 w-3.5" />
              Search vault...
            </span>
            <kbd className="rounded border border-zinc-300 px-1.5 py-0.5 font-mono text-[10px] dark:border-zinc-700">
              ⌘K
            </kbd>
          </button>
        </div>

        <nav className="flex-1 space-y-5 overflow-y-auto px-3 pb-4 text-xs">
          <div className="space-y-0.5">
            <p className="px-2 pb-1 text-[10px] font-semibold uppercase tracking-wider text-zinc-400">
              Library
            </p>
            <SidebarItem
              active={filter.type === "all"}
              onClick={() => handleFilterChange({ type: "all" })}
              icon={<Layers className="h-3.5 w-3.5" />}
              label="All Fragments"
            />
            <SidebarItem
              active={filter.type === "kind" && filter.kind === "screenshot"}
              onClick={() => handleFilterChange({ type: "kind", kind: "screenshot" })}
              icon={<ImageIcon className="h-3.5 w-3.5" />}
              label="Screenshots"
            />
            <SidebarItem
              active={filter.type === "kind" && filter.kind === "webpage"}
              onClick={() => handleFilterChange({ type: "kind", kind: "webpage" })}
              icon={<Globe className="h-3.5 w-3.5" />}
              label="Webpages"
            />
            <SidebarItem
              active={filter.type === "kind" && filter.kind === "bookmark"}
              onClick={() => handleFilterChange({ type: "kind", kind: "bookmark" })}
              icon={<Bookmark className="h-3.5 w-3.5" />}
              label="Bookmarks"
            />
            <SidebarItem
              active={filter.type === "dead_404"}
              onClick={() => handleFilterChange({ type: "dead_404" })}
              icon={<AlertTriangle className="h-3.5 w-3.5 text-rose-500" />}
              label="Dead Links (404)"
            />
          </div>

          <div className="space-y-0.5">
            <div className="flex items-center justify-between px-2 pb-1">
              <p className="text-[10px] font-semibold uppercase tracking-wider text-zinc-400">
                Auto Clusters
              </p>
              <button
                type="button"
                onClick={handleRecluster}
                disabled={reclustering}
                title="Re-run HDBSCAN auto-clustering"
                className="rounded p-0.5 text-zinc-400 hover:bg-zinc-200/70 hover:text-zinc-800 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
              >
                <RefreshCw className={`h-3 w-3 ${reclustering ? "animate-spin" : ""}`} />
              </button>
            </div>
            {clusters.length === 0 ? (
              <p className="px-2 py-1 text-[11px] text-zinc-500">
                Click refresh after embeddings complete
              </p>
            ) : (
              clusters.map((c) => (
                <SidebarItem
                  key={c.id}
                  active={filter.type === "cluster" && filter.clusterId === c.id}
                  onClick={() =>
                    handleFilterChange({ type: "cluster", clusterId: c.id, label: c.label })
                  }
                  icon={<Sparkles className="h-3.5 w-3.5 text-indigo-400" />}
                  label={c.label}
                  count={c.item_count}
                />
              ))
            )}
          </div>

          <div className="space-y-0.5">
            <p className="px-2 pb-1 text-[10px] font-semibold uppercase tracking-wider text-zinc-400">
              Public Collections
            </p>
            {collections.length === 0 ? (
              <p className="px-2 py-1 text-[11px] text-zinc-500">No shared collections yet</p>
            ) : (
              collections.map((col) => (
                <Link
                  key={col.id}
                  href={col.share_slug ? `/share/${col.share_slug}` : "#"}
                  className="flex items-center justify-between rounded-md px-2 py-1.5 text-zinc-600 transition hover:bg-zinc-100 hover:text-zinc-900 dark:text-zinc-400 dark:hover:bg-zinc-800/70 dark:hover:text-zinc-100"
                >
                  <span className="inline-flex min-w-0 items-center gap-2">
                    <Share2 className="h-3.5 w-3.5 shrink-0 text-violet-400" />
                    <span className="truncate">{col.title}</span>
                  </span>
                  <span className="font-mono text-[10px] text-zinc-400">{col.item_count}</span>
                </Link>
              ))
            )}
          </div>
        </nav>

        <div className="border-t border-zinc-200 p-3 dark:border-zinc-800/80">
          <div className="flex items-center justify-between">
            <Link
              href="/settings"
              className="inline-flex items-center gap-2 rounded-md px-2 py-1.5 text-xs text-zinc-600 hover:bg-zinc-100 hover:text-zinc-900 dark:text-zinc-400 dark:hover:bg-zinc-800 dark:hover:text-zinc-100"
            >
              <Settings className="h-3.5 w-3.5" />
              Settings & PATs
            </Link>
            {!isDemo && (
              <button
                type="button"
                onClick={handleLogout}
                title="Sign out"
                className="rounded-md p-1.5 text-zinc-400 hover:bg-zinc-100 hover:text-rose-500 dark:hover:bg-zinc-800"
              >
                <LogOut className="h-3.5 w-3.5" />
              </button>
            )}
          </div>
        </div>
      </aside>

      {/* Main Content Area */}
      <main className="flex min-w-0 flex-1 flex-col">
        {isDemo && (
          <div className="flex items-center justify-between border-b border-indigo-500/20 bg-indigo-500/10 px-4 py-1.5 text-xs text-indigo-700 dark:text-indigo-200">
            <span>
              <strong>Public Demo Sandbox</strong> — Try <kbd className="rounded border border-indigo-400/40 px-1 font-mono text-[10px]">⌘K</kbd> bilingual search or paste a screenshot; seeded demo items are protected.
            </span>
            <Link href="/settings" className="underline underline-offset-2 hover:text-indigo-400">
              Inspect Architecture
            </Link>
          </div>
        )}

        {/* Top Bar */}
        <header className="flex h-14 shrink-0 items-center justify-between gap-3 border-b border-zinc-200 bg-white/80 px-4 backdrop-blur dark:border-zinc-800/80 dark:bg-[#0E1015]/80">
          <form onSubmit={handleCaptureUrlSubmit} className="flex max-w-md flex-1 items-center gap-2">
            <div className="relative flex-1">
              <Link2 className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-zinc-400" />
              <input
                type="url"
                value={urlInput}
                onChange={(e) => setUrlInput(e.target.value)}
                placeholder="Paste URL to archive anti-rot snapshot..."
                className="h-8 w-full rounded-md border border-zinc-200 bg-zinc-50 pr-3 pl-8 text-xs text-zinc-900 placeholder-zinc-400 outline-none transition focus:border-indigo-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-100"
              />
            </div>
            <button
              type="submit"
              disabled={capturingUrl || !urlInput.trim()}
              className="inline-flex h-8 items-center gap-1 rounded-md bg-indigo-600 px-3 text-xs font-medium text-white transition hover:bg-indigo-500 disabled:opacity-50"
            >
              {capturingUrl ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Plus className="h-3.5 w-3.5" />
              )}
              Archive
            </button>
          </form>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setSearchOpen(true)}
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-zinc-200 bg-white px-2.5 text-xs text-zinc-600 hover:bg-zinc-100 md:hidden dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300"
            >
              <Search className="h-3.5 w-3.5" />
              Search
            </button>

            <input
              ref={fileInputRef}
              type="file"
              multiple
              accept="image/*,.pdf,.txt,.md"
              className="hidden"
              onChange={(e) => {
                const picked = Array.from(e.target.files ?? []);
                e.target.value = "";
                void handleUploadFiles(picked);
              }}
            />
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-zinc-200 bg-white px-2.5 text-xs font-medium text-zinc-700 transition hover:bg-zinc-100 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
            >
              <Upload className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">Upload</span>
            </button>

            <input
              ref={bookmarksInputRef}
              type="file"
              accept=".html,text/html"
              className="hidden"
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = "";
                if (f) void handleBookmarksFile(f);
              }}
            />
            <button
              type="button"
              onClick={() => bookmarksInputRef.current?.click()}
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-zinc-200 bg-white px-2.5 text-xs font-medium text-zinc-700 transition hover:bg-zinc-100 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-200 dark:hover:bg-zinc-800"
              title="Import Netscape bookmarks.html"
            >
              <FolderOpen className="h-3.5 w-3.5" />
              <span className="hidden lg:inline">bookmarks.html</span>
            </button>

            <span
              title={sseConnected ? "Connected directly to Go SSE stream" : "Connecting to Go SSE..."}
              className="inline-flex items-center gap-1.5 rounded-full border border-zinc-200 px-2.5 py-1 text-[10px] font-medium text-zinc-500 dark:border-zinc-800 dark:text-zinc-400"
            >
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  sseConnected ? "bg-emerald-500" : "bg-amber-400 animate-pulse"
                }`}
              />
              {sseConnected ? "Live SSE" : "Syncing"}
            </span>
          </div>
        </header>

        {/* Active Filter Pill Bar + Auto-Topic Quick Chips */}
        <div className="flex flex-col gap-2 border-b border-zinc-200/70 px-4 py-2 text-xs text-zinc-500 dark:border-zinc-800/60 dark:text-zinc-400">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="font-medium text-zinc-800 dark:text-zinc-200">
                {filter.type === "all" && "All Fragments"}
                {filter.type === "kind" && `${filter.kind[0].toUpperCase()}${filter.kind.slice(1)}s`}
                {filter.type === "dead_404" && "Dead Links (404 Anti-Rot Archive)"}
                {filter.type === "cluster" && `Auto-Topic: ${filter.label}`}
              </span>
              <span className="font-mono text-[11px]">({items.length} loaded)</span>
              {filter.type !== "all" && (
                <button
                  type="button"
                  onClick={() => handleFilterChange({ type: "all" })}
                  className="rounded-full border border-zinc-200 px-2 py-0.5 text-[10px] font-medium text-zinc-500 transition hover:border-indigo-400 hover:text-indigo-500 dark:border-zinc-700 dark:text-zinc-400"
                >
                  Clear filter
                </button>
              )}
            </div>
            <span className="hidden text-[11px] sm:inline">
              Tip: <kbd className="rounded border border-zinc-300 px-1 font-mono text-[10px] dark:border-zinc-700">Ctrl+V</kbd> pastes screenshots or URLs directly to Go
            </span>
          </div>

          {clusters.length > 0 && (
            <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
              <span className="inline-flex shrink-0 items-center gap-1 text-[10px] font-semibold uppercase tracking-wider text-zinc-400">
                <Sparkles className="h-3 w-3 text-indigo-400" />
                Topics:
              </span>
              <button
                type="button"
                onClick={() => handleFilterChange({ type: "all" })}
                className={`shrink-0 rounded-full border px-2.5 py-0.5 text-[11px] transition ${
                  filter.type === "all"
                    ? "border-indigo-500 bg-indigo-500/10 font-medium text-indigo-600 dark:text-indigo-300"
                    : "border-zinc-200 text-zinc-500 hover:border-zinc-300 dark:border-zinc-800 dark:text-zinc-400"
                }`}
              >
                All
              </button>
              {clusters.map((c) => {
                const active = filter.type === "cluster" && filter.clusterId === c.id;
                return (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() =>
                      handleFilterChange({ type: "cluster", clusterId: c.id, label: c.label })
                    }
                    className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] transition ${
                      active
                        ? "border-indigo-500 bg-indigo-500/15 font-medium text-indigo-600 dark:text-indigo-300"
                        : "border-zinc-200 text-zinc-600 hover:border-indigo-400/50 dark:border-zinc-800 dark:text-zinc-300"
                    }`}
                  >
                    <span className="max-w-[180px] truncate">{c.label}</span>
                    <span className="font-mono text-[10px] opacity-70">{c.item_count}</span>
                  </button>
                );
              })}
            </div>
          )}
        </div>

        {/* 60fps Virtualized Masonry Grid */}
        <VirtualMasonry
          items={items}
          hasMore={Boolean(nextCursor)}
          loadingMore={loadingMore}
          onLoadMore={handleLoadMore}
        />
      </main>

      {/* Direct Upload Progress Floating Widget */}
      {uploadProgress && (
        <div className="fixed right-5 bottom-5 z-40 w-80 rounded-xl border border-zinc-200 bg-white p-4 shadow-2xl dark:border-zinc-800 dark:bg-[#111318]">
          <div className="flex items-center justify-between text-xs font-medium text-zinc-900 dark:text-zinc-100">
            <span className="inline-flex items-center gap-2">
              {uploadProgress.phase === "done" ? (
                <CheckCircle2 className="h-4 w-4 text-emerald-500" />
              ) : (
                <Loader2 className="h-4 w-4 animate-spin text-indigo-500" />
              )}
              {uploadProgress.phase === "hashing" && "Hashing in Web Worker..."}
              {uploadProgress.phase === "dedup" && "SHA-256 Instant Dedup..."}
              {uploadProgress.phase === "uploading" && "Uploading directly to Go..."}
              {uploadProgress.phase === "done" && "Direct Upload Complete"}
            </span>
            <span className="font-mono text-[11px] text-zinc-400">
              {uploadProgress.uploaded + uploadProgress.deduplicated + uploadProgress.failed}/
              {uploadProgress.total}
            </span>
          </div>
          <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-zinc-200 dark:bg-zinc-800">
            <div
              className="h-full bg-indigo-500 transition-all"
              style={{
                width: `${Math.round(
                  ((uploadProgress.phase === "hashing"
                    ? uploadProgress.hashed
                    : uploadProgress.uploaded +
                      uploadProgress.deduplicated +
                      uploadProgress.failed) /
                    Math.max(1, uploadProgress.total)) *
                    100,
                )}%`,
              }}
            />
          </div>
          <div className="mt-2 flex justify-between text-[11px] text-zinc-500">
            <span>Uploaded: {uploadProgress.uploaded}</span>
            <span>0B Dedup: {uploadProgress.deduplicated}</span>
            {uploadProgress.failed > 0 && (
              <span className="text-rose-500">Failed: {uploadProgress.failed}</span>
            )}
          </div>
        </div>
      )}

      {/* Toast Notification */}
      {toastMsg && (
        <div className="fixed bottom-5 left-1/2 z-40 -translate-x-1/2 rounded-lg border border-zinc-700 bg-zinc-900 px-4 py-2 text-xs font-medium text-zinc-100 shadow-xl">
          {toastMsg}
        </div>
      )}

      {/* Global Cmd+K Command Palette */}
      <CommandSearch open={searchOpen} onClose={() => setSearchOpen(false)} />
    </div>
  );
}

function SidebarItem({
  active,
  onClick,
  icon,
  label,
  count,
}: {
  active: boolean;
  onClick: () => void;
  icon: React.ReactNode;
  label: string;
  count?: number;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left transition ${
        active
          ? "bg-indigo-500/10 font-medium text-indigo-600 dark:text-indigo-300"
          : "text-zinc-600 hover:bg-zinc-100 hover:text-zinc-900 dark:text-zinc-400 dark:hover:bg-zinc-800/70 dark:hover:text-zinc-100"
      }`}
    >
      <span className="inline-flex min-w-0 items-center gap-2">
        {icon}
        <span className="truncate">{label}</span>
      </span>
      {typeof count === "number" && (
        <span className="font-mono text-[10px] text-zinc-400">{count}</span>
      )}
    </button>
  );
}
