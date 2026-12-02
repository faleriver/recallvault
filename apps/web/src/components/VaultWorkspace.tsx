"use client";

import {
  AlertTriangle,
  Bookmark,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  FileText,
  FolderOpen,
  Globe,
  Image as ImageIcon,
  Keyboard,
  Layers,
  LayoutGrid,
  LayoutPanelTop,
  Link2,
  List,
  Loader2,
  LogOut,
  Menu,
  PenLine,
  Plus,
  RefreshCw,
  Search,
  Settings,
  Share2,
  Sparkles,
  Upload,
  X,
} from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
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
import { BrandMark } from "./BrandMark";
import { CommandSearch } from "./CommandSearch";
import { QuickNoteModal } from "./QuickNoteModal";
import { QuickPreviewDrawer } from "./QuickPreviewDrawer";
import { ShortcutsModal } from "./ShortcutsModal";
import { ThemeToggle } from "./ThemeToggle";
import { VaultActivityHeatmap } from "./VaultActivityHeatmap";
import { type VaultViewMode, VirtualMasonry } from "./VirtualMasonry";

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

const VIEW_STORAGE_KEY = "rv_view_mode";

function isEditableTarget(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el) return false;
  return (
    el.tagName === "INPUT" ||
    el.tagName === "TEXTAREA" ||
    el.tagName === "SELECT" ||
    el.isContentEditable
  );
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
  const lastTicketRefreshRef = useRef<number>(0);

  const [items, setItems] = useState<ItemSummary[]>(initialItems);
  const [activityItems, setActivityItems] = useState<ItemSummary[]>(initialItems);
  const [nextCursor, setNextCursor] = useState<string | null>(initialNextCursor);
  const [loadingMore, setLoadingMore] = useState(false);
  const [clusters, setClusters] = useState<AutoCluster[]>(initialClusters);
  const [collections] = useState<Collection[]>(initialCollections);
  const [filter, setFilter] = useState<ActiveFilter>({ type: "all" });

  const [viewMode, setViewMode] = useState<VaultViewMode>("masonry");
  const [previewIndex, setPreviewIndex] = useState<number | null>(null);
  const [searchOpen, setSearchOpen] = useState(false);
  const [noteModalOpen, setNoteModalOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [showAllClusters, setShowAllClusters] = useState(false);
  const [sseConnected, setSseConnected] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [uploadProgress, setUploadProgress] = useState<UploadProgress | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);
  const [urlInput, setUrlInput] = useState("");
  const [capturingUrl, setCapturingUrl] = useState(false);
  const [reclustering, setReclustering] = useState(false);

  // Restore saved layout preference (UI-only preference, zero auth data)
  useEffect(() => {
    try {
      const saved = window.localStorage.getItem(VIEW_STORAGE_KEY);
      if (saved === "masonry" || saved === "grid" || saved === "list") {
        setViewMode(saved);
      }
    } catch {
      // Ignore storage errors
    }
  }, []);

  const changeViewMode = useCallback((next: VaultViewMode) => {
    setViewMode(next);
    try {
      window.localStorage.setItem(VIEW_STORAGE_KEY, next);
    } catch {
      // Ignore storage errors
    }
  }, []);

  const showToast = useCallback((msg: string) => {
    setToastMsg(msg);
    setTimeout(() => {
      setToastMsg((cur) => (cur === msg ? null : cur));
    }, 4200);
  }, []);

  // Live sidebar counters derived from loaded vault items
  const libraryCounts = useMemo(() => {
    let screenshots = 0;
    let webpages = 0;
    let bookmarks = 0;
    let notes = 0;
    let dead404 = 0;
    for (const item of activityItems) {
      if (item.kind === "screenshot") screenshots++;
      else if (item.kind === "webpage") webpages++;
      else if (item.kind === "bookmark") bookmarks++;
      else if (item.kind === "note") notes++;
      if (item.link_status === "dead_404") dead404++;
    }
    return {
      all: activityItems.length,
      screenshots,
      webpages,
      bookmarks,
      notes,
      dead404,
    };
  }, [activityItems]);

  const prependItem = useCallback((item: ItemSummary) => {
    setItems((prev) => (prev.some((x) => x.id === item.id) ? prev : [item, ...prev]));
    setActivityItems((prev) => (prev.some((x) => x.id === item.id) ? prev : [item, ...prev]));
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
        if (nextFilter.type === "all") {
          setActivityItems((prev) => {
            if (!append) return data.items;
            const seen = new Set(prev.map((x) => x.id));
            return [...prev, ...data.items.filter((x) => !seen.has(x.id))];
          });
        }
        setNextCursor(data.items.length >= 60 ? (data.next_cursor ?? null) : null);
      } finally {
        if (append) setLoadingMore(false);
      }
    },
    [],
  );

  const handleFilterChange = (next: ActiveFilter) => {
    setFilter(next);
    setPreviewIndex(null);
    setMobileNavOpen(false);
    void fetchFeed(next, null, false);
  };

  const handleLoadMore = useCallback(() => {
    if (!nextCursor || loadingMore) return;
    void fetchFeed(filter, nextCursor, true);
  }, [fetchFeed, filter, nextCursor, loadingMore]);

  // Silently renews 15m blob:read short tickets if a tab stays open past expiry (30s cooldown).
  const handleBlobTicketExpired = useCallback(() => {
    const now = Date.now();
    if (now - lastTicketRefreshRef.current < 30_000) return;
    lastTicketRefreshRef.current = now;
    void fetchFeed(filter, null, false);
  }, [fetchFeed, filter]);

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
            const patchItem = (list: ItemSummary[]) =>
              list.map((item) =>
                item.id === payload.item_id
                  ? {
                      ...item,
                      ingest_status: payload.ingest_status ?? item.ingest_status,
                      link_status: payload.link_status ?? item.link_status,
                      ocr_text_preview: payload.ocr_preview || item.ocr_text_preview,
                    }
                  : item,
              );
            setItems(patchItem);
            setActivityItems(patchItem);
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
          onItemUploaded: (item) => prependItem(item),
        });
        showToast(
          `Uploaded ${summary.uploaded} · 0B Dedup skipped ${summary.deduplicated}${
            summary.failed > 0 ? ` · Failed ${summary.failed}` : ""
          }`,
        );
        setTimeout(() => setUploadProgress(null), 3500);
      } catch (err) {
        showToast(err instanceof Error ? err.message : "Upload failed");
        setUploadProgress(null);
      }
    },
    [prependItem, showToast],
  );

  // Global keyboard shortcuts (Linear / Raycast / Karakeep style) + Ctrl+V capture
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setNoteModalOpen(false);
        setShortcutsOpen(false);
        setSearchOpen((prev) => !prev);
        return;
      }

      if (isEditableTarget(e.target) || e.metaKey || e.ctrlKey || e.altKey) {
        return;
      }

      // Skip single-key shortcuts while another modal is focused
      if (searchOpen || noteModalOpen || shortcutsOpen) return;

      if (e.key === "/") {
        e.preventDefault();
        setSearchOpen(true);
      } else if (e.key === "?") {
        e.preventDefault();
        setShortcutsOpen(true);
      } else if (e.key.toLowerCase() === "n" && previewIndex === null) {
        e.preventDefault();
        setNoteModalOpen(true);
      } else if (e.key === "1" && previewIndex === null) {
        e.preventDefault();
        changeViewMode("masonry");
      } else if (e.key === "2" && previewIndex === null) {
        e.preventDefault();
        changeViewMode("grid");
      } else if (e.key === "3" && previewIndex === null) {
        e.preventDefault();
        changeViewMode("list");
      }
    };

    const onPaste = async (e: ClipboardEvent) => {
      if (isEditableTarget(e.target) || noteModalOpen) return;
      const clipFiles = Array.from(e.clipboardData?.files ?? []);
      if (clipFiles.length > 0) {
        e.preventDefault();
        await handleUploadFiles(clipFiles);
        return;
      }
      const text = e.clipboardData?.getData("text/plain")?.trim() || "";
      if (/^https?:\/\/\S+$/i.test(text)) {
        e.preventDefault();
        showToast(`Archiving ${text}...`);
        try {
          const item = await directIngestUrl(text);
          prependItem(item);
          showToast(`Archived snapshot: ${item.title}`);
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
  }, [
    changeViewMode,
    handleUploadFiles,
    noteModalOpen,
    prependItem,
    previewIndex,
    searchOpen,
    shortcutsOpen,
    showToast,
  ]);

  const handleCaptureUrlSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const u = urlInput.trim();
    if (!u) return;
    setCapturingUrl(true);
    try {
      const item = await directIngestUrl(u);
      setUrlInput("");
      prependItem(item);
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
        `Imported ${res.queued} bookmarks (${res.deduplicated} deduped · ${res.total_parsed} parsed)`,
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
        showToast(`Demo cooldown active — try again in ${retry}s`);
      } else if (res.status === 409) {
        showToast("Auto-clustering is already running in background");
      } else {
        showToast("Reclustering requires embedded items and py-intel online");
      }
    } finally {
      setReclustering(false);
    }
  };

  const handleDeletedItem = useCallback((deletedId: string) => {
    setItems((prev) => {
      const next = prev.filter((x) => x.id !== deletedId);
      setPreviewIndex((cur) => {
        if (cur === null || next.length === 0) return null;
        return Math.min(cur, next.length - 1);
      });
      return next;
    });
    setActivityItems((prev) => prev.filter((x) => x.id !== deletedId));
  }, []);

  const handleLogout = async () => {
    await fetch("/api/v1/auth/logout", { method: "POST", credentials: "same-origin" });
    router.push("/login");
    router.refresh();
  };

  const visibleSidebarClusters = showAllClusters ? clusters : clusters.slice(0, 7);
  const selectedItemId =
    previewIndex !== null && items[previewIndex] ? items[previewIndex].id : null;

  const sidebarContent = (
    <div className="flex h-full flex-col">
      {/* Brand Header */}
      <div className="flex h-15 items-center justify-between px-4">
        <div className="flex items-center gap-2.5">
          <BrandMark size={28} />
          <div className="min-w-0">
            <p className="text-[13.5px] font-semibold tracking-[-0.02em] text-stone-900 dark:text-zinc-100">
              RecallVault
            </p>
            <div className="flex items-center gap-1.5 text-[10.5px] text-stone-500 dark:text-zinc-500">
              <span
                title={sseConnected ? "Live Go SSE connected" : "Reconnecting SSE..."}
                className={`h-1.5 w-1.5 rounded-full ${
                  sseConnected ? "bg-emerald-500" : "bg-amber-400 animate-pulse"
                }`}
              />
              <span className="truncate">{isDemo ? "Public Sandbox" : username}</span>
            </div>
          </div>
        </div>
        <div className="flex items-center gap-1">
          <ThemeToggle />
          <button
            type="button"
            onClick={() => setMobileNavOpen(false)}
            className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-stone-500 hover:bg-stone-200/70 md:hidden dark:text-zinc-400 dark:hover:bg-white/[0.06]"
            aria-label="Close sidebar"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Cmd+K Search Pill */}
      <div className="px-3.5 pb-3">
        <button
          type="button"
          onClick={() => {
            setMobileNavOpen(false);
            setSearchOpen(true);
          }}
          className="flex w-full items-center justify-between rounded-xl border border-stone-200/90 bg-white/90 px-3 py-2 text-xs text-stone-500 shadow-[0_1px_2px_rgba(0,0,0,0.03)] transition hover:border-sky-400/60 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-400 dark:hover:border-white/[0.16] dark:hover:bg-white/[0.05] dark:hover:text-zinc-200"
        >
          <span className="inline-flex items-center gap-2">
            <Search className="h-3.5 w-3.5 text-stone-400 dark:text-zinc-500" />
            Quick Search...
          </span>
          <kbd className="rounded-md border border-stone-200 bg-stone-50 px-1.5 py-0.5 font-mono text-[10px] text-stone-400 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-zinc-500">
            ⌘K
          </kbd>
        </button>
      </div>

      {/* Navigation Sections */}
      <nav className="flex-1 space-y-5 overflow-y-auto px-3 pb-4 text-xs">
        <div className="space-y-0.5">
          <p className="px-2.5 pb-1.5 text-[10px] font-semibold uppercase tracking-[0.08em] text-stone-400 dark:text-zinc-500">
            Library
          </p>
          <SidebarItem
            active={filter.type === "all"}
            onClick={() => handleFilterChange({ type: "all" })}
            icon={<Layers className="h-3.5 w-3.5" />}
            label="All Fragments"
            count={libraryCounts.all}
          />
          <SidebarItem
            active={filter.type === "kind" && filter.kind === "screenshot"}
            onClick={() => handleFilterChange({ type: "kind", kind: "screenshot" })}
            icon={<ImageIcon className="h-3.5 w-3.5" />}
            label="Screenshots"
            count={libraryCounts.screenshots}
          />
          <SidebarItem
            active={filter.type === "kind" && filter.kind === "webpage"}
            onClick={() => handleFilterChange({ type: "kind", kind: "webpage" })}
            icon={<Globe className="h-3.5 w-3.5" />}
            label="Webpages"
            count={libraryCounts.webpages}
          />
          <SidebarItem
            active={filter.type === "kind" && filter.kind === "bookmark"}
            onClick={() => handleFilterChange({ type: "kind", kind: "bookmark" })}
            icon={<Bookmark className="h-3.5 w-3.5" />}
            label="Bookmarks"
            count={libraryCounts.bookmarks}
          />
          <SidebarItem
            active={filter.type === "kind" && filter.kind === "note"}
            onClick={() => handleFilterChange({ type: "kind", kind: "note" })}
            icon={<FileText className="h-3.5 w-3.5" />}
            label="Notes"
            count={libraryCounts.notes}
          />
          <SidebarItem
            active={filter.type === "dead_404"}
            onClick={() => handleFilterChange({ type: "dead_404" })}
            icon={<AlertTriangle className="h-3.5 w-3.5 text-rose-500" />}
            label="Dead Links (404)"
            count={libraryCounts.dead404}
          />
        </div>

        {/* Auto-Topics (HDBSCAN) */}
        <div className="space-y-0.5">
          <div className="flex items-center justify-between px-2.5 pb-1.5">
            <p className="text-[10px] font-semibold uppercase tracking-[0.08em] text-stone-400 dark:text-zinc-500">
              Auto Topics
            </p>
            <button
              type="button"
              onClick={handleRecluster}
              disabled={reclustering}
              title="Re-run HDBSCAN auto-clustering"
              className="rounded-md p-1 text-stone-400 transition hover:bg-stone-200/70 hover:text-stone-800 dark:text-zinc-500 dark:hover:bg-white/[0.06] dark:hover:text-zinc-200"
            >
              <RefreshCw className={`h-3 w-3 ${reclustering ? "animate-spin text-sky-500" : ""}`} />
            </button>
          </div>
          {clusters.length === 0 ? (
            <p className="px-2.5 py-1 text-[11px] leading-relaxed text-stone-400 dark:text-zinc-500">
              Topics appear automatically once embeddings complete.
            </p>
          ) : (
            <>
              {visibleSidebarClusters.map((c) => (
                <SidebarItem
                  key={c.id}
                  active={filter.type === "cluster" && filter.clusterId === c.id}
                  onClick={() =>
                    handleFilterChange({ type: "cluster", clusterId: c.id, label: c.label })
                  }
                  icon={<Sparkles className="h-3.5 w-3.5 text-amber-500/85 dark:text-amber-400/85" />}
                  label={c.label}
                  count={c.item_count}
                />
              ))}
              {clusters.length > 7 && (
                <button
                  type="button"
                  onClick={() => setShowAllClusters((v) => !v)}
                  className="mt-1 flex w-full items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-[11px] font-medium text-stone-400 transition hover:text-stone-700 dark:text-zinc-500 dark:hover:text-zinc-300"
                >
                  {showAllClusters ? (
                    <>
                      <ChevronUp className="h-3 w-3" />
                      Show fewer
                    </>
                  ) : (
                    <>
                      <ChevronDown className="h-3 w-3" />
                      Show all {clusters.length} topics
                    </>
                  )}
                </button>
              )}
            </>
          )}
        </div>

        {/* Public Collections */}
        <div className="space-y-0.5">
          <p className="px-2.5 pb-1.5 text-[10px] font-semibold uppercase tracking-[0.08em] text-stone-400 dark:text-zinc-500">
            Shared Collections
          </p>
          {collections.length === 0 ? (
            <p className="px-2.5 py-1 text-[11px] text-stone-400 dark:text-zinc-500">
              No public collections yet
            </p>
          ) : (
            collections.map((col) => (
              <Link
                key={col.id}
                href={col.share_slug ? `/share/${col.share_slug}` : "#"}
                className="flex items-center justify-between rounded-lg px-2.5 py-1.5 text-stone-600 transition hover:bg-stone-200/60 hover:text-stone-900 dark:text-zinc-400 dark:hover:bg-white/[0.05] dark:hover:text-zinc-100"
              >
                <span className="inline-flex min-w-0 items-center gap-2">
                  <Share2 className="h-3.5 w-3.5 shrink-0 text-sky-500/80" />
                  <span className="truncate">{col.title}</span>
                </span>
                <span className="font-mono text-[10px] text-stone-400 dark:text-zinc-500">
                  {col.item_count}
                </span>
              </Link>
            ))
          )}
        </div>

        {/* Memos-style 12-Week Activity Heatmap */}
        <div className="pt-1">
          <VaultActivityHeatmap items={activityItems} />
        </div>
      </nav>

      {/* Bottom Settings, Shortcuts & Logout */}
      <div className="border-t border-stone-200/80 p-3 dark:border-white/[0.06]">
        <div className="flex items-center justify-between gap-1">
          <Link
            href="/settings"
            className="inline-flex flex-1 items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs font-medium text-stone-600 transition hover:bg-stone-200/60 hover:text-stone-900 dark:text-zinc-400 dark:hover:bg-white/[0.05] dark:hover:text-zinc-100"
          >
            <Settings className="h-3.5 w-3.5" />
            Settings &amp; PATs
          </Link>
          <button
            type="button"
            onClick={() => {
              setMobileNavOpen(false);
              setShortcutsOpen(true);
            }}
            title="Keyboard shortcuts (?)"
            className="rounded-lg p-1.5 text-stone-400 transition hover:bg-stone-200/70 hover:text-stone-800 dark:text-zinc-500 dark:hover:bg-white/[0.06] dark:hover:text-zinc-200"
            aria-label="Keyboard shortcuts"
          >
            <Keyboard className="h-3.5 w-3.5" />
          </button>
          {!isDemo && (
            <button
              type="button"
              onClick={handleLogout}
              title="Sign out"
              className="rounded-lg p-1.5 text-stone-400 transition hover:bg-rose-500/10 hover:text-rose-500 dark:text-zinc-500 dark:hover:text-rose-400"
              aria-label="Sign out"
            >
              <LogOut className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      </div>
    </div>
  );

  return (
    <div
      className="rv-canvas-bg relative flex h-screen w-full overflow-hidden"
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
      {/* Fullscreen Drag & Drop Overlay */}
      {dragging && (
        <div className="pointer-events-none fixed inset-0 z-40 flex items-center justify-center bg-black/55 backdrop-blur-sm">
          <div className="rv-modal-in rounded-2xl border border-dashed border-sky-400/70 bg-[#111218]/95 px-12 py-10 text-center shadow-2xl">
            <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-2xl bg-sky-500/15 text-sky-400">
              <Upload className="h-6 w-6" />
            </div>
            <p className="mt-4 text-base font-semibold tracking-[-0.015em] text-white">
              Drop screenshots, notes, or folders anywhere
            </p>
            <p className="mt-1.5 text-xs text-zinc-400">
              Web Worker SHA-256 instant dedup · 4-way direct stream to Go
            </p>
          </div>
        </div>
      )}

      {/* Mobile Slide-Over Sidebar */}
      {mobileNavOpen && (
        <div
          className="fixed inset-0 z-40 flex md:hidden"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setMobileNavOpen(false);
          }}
        >
          <div
            className="fixed inset-0 bg-black/50 backdrop-blur-xs"
            onClick={() => setMobileNavOpen(false)}
          />
          <aside className="relative z-50 h-full w-64 border-r border-stone-200/80 bg-[#F2F0EB] shadow-2xl dark:border-white/[0.07] dark:bg-[#0C0D12]">
            {sidebarContent}
          </aside>
        </div>
      )}

      {/* Desktop Left Sidebar */}
      <aside className="hidden w-[256px] shrink-0 border-r border-stone-200/80 bg-[#F2F0EB]/85 backdrop-blur-xl md:flex md:flex-col dark:border-white/[0.06] dark:bg-[#0C0D12]/90">
        {sidebarContent}
      </aside>

      {/* Main Content Stage */}
      <main className="flex min-w-0 flex-1 flex-col">
        {isDemo && (
          <div className="flex items-center justify-between border-b border-sky-500/15 bg-sky-500/[0.06] px-5 py-1.5 text-[11.5px] text-sky-800 dark:text-sky-200/90">
            <span>
              <strong className="font-semibold">Public Demo Sandbox</strong> — Press{" "}
              <kbd className="rounded border border-sky-500/30 px-1 font-mono text-[10px]">
                ⌘K
              </kbd>{" "}
              for hybrid search,{" "}
              <kbd className="rounded border border-sky-500/30 px-1 font-mono text-[10px]">
                1/2/3
              </kbd>{" "}
              to switch views, or{" "}
              <kbd className="rounded border border-sky-500/30 px-1 font-mono text-[10px]">
                ?
              </kbd>{" "}
              for shortcuts.
            </span>
            <Link
              href="/settings"
              className="shrink-0 font-medium underline decoration-sky-500/40 underline-offset-4 hover:text-sky-500"
            >
              Settings
            </Link>
          </div>
        )}

        {/* Unified Clean Top Bar */}
        <header className="flex h-15 shrink-0 items-center justify-between gap-3 border-b border-stone-200/75 bg-white/60 px-4 backdrop-blur-xl sm:px-7 dark:border-white/[0.06] dark:bg-[#08090C]/70">
          {/* Left: View Title & Count */}
          <div className="flex min-w-0 items-center gap-2.5">
            <button
              type="button"
              onClick={() => setMobileNavOpen(true)}
              className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-stone-200/80 bg-white/80 text-stone-600 md:hidden dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300"
              aria-label="Open menu"
            >
              <Menu className="h-4 w-4" />
            </button>

            <h1 className="truncate text-[15px] font-semibold tracking-[-0.02em] text-stone-900 dark:text-zinc-100">
              {filter.type === "all" && "All Fragments"}
              {filter.type === "kind" && `${filter.kind[0].toUpperCase()}${filter.kind.slice(1)}s`}
              {filter.type === "dead_404" && "Dead Links (404 Archive)"}
              {filter.type === "cluster" && filter.label}
            </h1>
            <span className="shrink-0 rounded-full border border-stone-200/80 bg-stone-100/80 px-2 py-0.5 font-mono text-[10.5px] text-stone-500 dark:border-white/[0.07] dark:bg-white/[0.04] dark:text-zinc-400">
              {items.length}
            </span>
            {filter.type !== "all" && (
              <button
                type="button"
                onClick={() => handleFilterChange({ type: "all" })}
                className="inline-flex shrink-0 items-center gap-1 rounded-full border border-stone-200 bg-white px-2 py-0.5 text-[10.5px] font-medium text-stone-500 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-zinc-400 dark:hover:text-zinc-100"
              >
                <X className="h-2.5 w-2.5" />
                Clear
              </button>
            )}
          </div>

          {/* Right: Multi-View Switcher + Capture Controls */}
          <div className="flex items-center gap-2">
            {/* Karakeep / Raindrop Segmented View Switcher (1 / 2 / 3) */}
            <div
              role="group"
              aria-label="Layout view mode"
              className="hidden items-center rounded-lg border border-stone-200/90 bg-stone-100/80 p-0.5 sm:inline-flex dark:border-white/[0.08] dark:bg-white/[0.04]"
            >
              {(
                [
                  { id: "masonry", icon: LayoutPanelTop, label: "Masonry (1)" },
                  { id: "grid", icon: LayoutGrid, label: "Grid (2)" },
                  { id: "list", icon: List, label: "List (3)" },
                ] as const
              ).map((v) => {
                const Icon = v.icon;
                const active = viewMode === v.id;
                return (
                  <button
                    key={v.id}
                    type="button"
                    title={v.label}
                    aria-label={v.label}
                    aria-pressed={active}
                    onClick={() => changeViewMode(v.id)}
                    className={`inline-flex h-7 w-7 items-center justify-center rounded-md transition ${
                      active
                        ? "bg-white text-stone-900 shadow-xs dark:bg-white/[0.12] dark:text-white"
                        : "text-stone-400 hover:text-stone-700 dark:text-zinc-500 dark:hover:text-zinc-200"
                    }`}
                  >
                    <Icon className="h-3.5 w-3.5" />
                  </button>
                );
              })}
            </div>

            <form
              onSubmit={handleCaptureUrlSubmit}
              className="hidden items-center gap-1.5 lg:flex"
            >
              <div className="relative w-44 xl:w-56">
                <Link2 className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-stone-400 dark:text-zinc-500" />
                <input
                  type="url"
                  value={urlInput}
                  onChange={(e) => setUrlInput(e.target.value)}
                  placeholder="Paste URL to archive..."
                  className="h-8 w-full rounded-lg border border-stone-200/90 bg-white/90 pr-3 pl-8 text-xs text-stone-900 placeholder-stone-400 outline-none transition focus:border-sky-500/70 focus:ring-2 focus:ring-sky-500/15 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-100 dark:placeholder-zinc-500 dark:focus:border-sky-400/50"
                />
              </div>
              {urlInput.trim() && (
                <button
                  type="submit"
                  disabled={capturingUrl}
                  className="inline-flex h-8 items-center gap-1 rounded-lg bg-stone-900 px-3 text-xs font-medium text-white transition hover:bg-stone-800 disabled:opacity-50 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
                >
                  {capturingUrl ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Plus className="h-3.5 w-3.5" />
                  )}
                  Archive
                </button>
              )}
            </form>

            <button
              type="button"
              onClick={() => setSearchOpen(true)}
              className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-stone-200/90 bg-white/90 text-stone-600 md:hidden dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300"
              aria-label="Search"
            >
              <Search className="h-3.5 w-3.5" />
            </button>

            {/* Memos-style Quick Note Button */}
            <button
              type="button"
              onClick={() => setNoteModalOpen(true)}
              title="New quick Markdown note (N)"
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white/90 px-2.5 text-xs font-medium text-stone-700 transition hover:border-stone-300 hover:bg-white hover:text-stone-950 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:border-white/[0.15] dark:hover:bg-white/[0.08]"
            >
              <PenLine className="h-3.5 w-3.5 text-sky-500" />
              <span className="hidden sm:inline">Note</span>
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
              className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-stone-900 px-3 text-xs font-medium text-white shadow-xs transition hover:bg-stone-800 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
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
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white/85 px-2.5 text-xs font-medium text-stone-600 transition hover:border-stone-300 hover:bg-white hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/[0.15] dark:hover:bg-white/[0.07] dark:hover:text-zinc-100"
              title="Import Netscape bookmarks.html"
            >
              <FolderOpen className="h-3.5 w-3.5" />
              <span className="hidden xl:inline">Import</span>
            </button>
          </div>
        </header>

        {/* Single-Line Sleek Auto-Topic Filter Strip */}
        {clusters.length > 0 && (
          <div className="flex items-center gap-2 border-b border-stone-200/60 bg-white/35 px-4 py-2 sm:px-7 dark:border-white/[0.04] dark:bg-transparent">
            <span className="inline-flex shrink-0 items-center gap-1 text-[10.5px] font-medium text-stone-400 dark:text-zinc-500">
              <Sparkles className="h-3 w-3 text-amber-500/80" />
              Topics
            </span>
            <div className="rv-no-scrollbar flex items-center gap-1.5 overflow-x-auto">
              <button
                type="button"
                onClick={() => handleFilterChange({ type: "all" })}
                className={`shrink-0 rounded-full px-2.5 py-1 text-[11px] font-medium transition ${
                  filter.type === "all"
                    ? "bg-stone-900 text-white dark:bg-zinc-100 dark:text-zinc-950"
                    : "text-stone-500 hover:bg-stone-200/60 hover:text-stone-900 dark:text-zinc-400 dark:hover:bg-white/[0.06] dark:hover:text-zinc-100"
                }`}
              >
                All
              </button>
              {clusters.slice(0, 12).map((c) => {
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
                        ? "border-sky-500/40 bg-sky-500/12 font-medium text-sky-700 dark:border-sky-400/40 dark:bg-sky-400/15 dark:text-sky-300"
                        : "border-stone-200/80 bg-white/70 text-stone-600 hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.07] dark:bg-white/[0.025] dark:text-zinc-400 dark:hover:border-white/[0.15] dark:hover:text-zinc-200"
                    }`}
                  >
                    <span className="max-w-[160px] truncate">{c.label}</span>
                    <span className="font-mono text-[10px] opacity-60">{c.item_count}</span>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* True 60fps Virtualized Multi-View Feed (Masonry / Grid / List) */}
        <VirtualMasonry
          items={items}
          viewMode={viewMode}
          selectedItemId={selectedItemId}
          hasMore={Boolean(nextCursor)}
          loadingMore={loadingMore}
          onLoadMore={handleLoadMore}
          onPreviewItem={(idx) => setPreviewIndex(idx)}
          onCopySuccess={showToast}
          onBlobTicketExpired={handleBlobTicketExpired}
        />
      </main>

      {/* Raindrop / Are.na Slide-Over Quick Preview Drawer */}
      <QuickPreviewDrawer
        items={items}
        activeIndex={previewIndex}
        isDemo={isDemo}
        onClose={() => setPreviewIndex(null)}
        onSelectIndex={(idx) => setPreviewIndex(idx)}
        onDeleted={handleDeletedItem}
        onToast={showToast}
      />

      {/* Memos-style Quick Markdown Note Modal */}
      <QuickNoteModal
        open={noteModalOpen}
        onClose={() => setNoteModalOpen(false)}
        onCreated={(created) => {
          prependItem(created);
          showToast(`Saved note: ${created.title}`);
        }}
      />

      {/* Linear-style Keyboard Shortcuts Cheatsheet */}
      <ShortcutsModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />

      {/* Direct Upload Progress Floating Widget */}
      {uploadProgress && (
        <div className="rv-modal-in fixed right-5 bottom-5 z-40 w-80 rounded-2xl border border-stone-200/90 bg-white/95 p-4 shadow-2xl backdrop-blur-xl dark:border-white/[0.1] dark:bg-[#111218]/95">
          <div className="flex items-center justify-between text-xs font-medium text-stone-900 dark:text-zinc-100">
            <span className="inline-flex items-center gap-2">
              {uploadProgress.phase === "done" ? (
                <CheckCircle2 className="h-4 w-4 text-emerald-500" />
              ) : (
                <Loader2 className="h-4 w-4 animate-spin text-sky-500" />
              )}
              {uploadProgress.phase === "hashing" && "Hashing in Web Worker..."}
              {uploadProgress.phase === "dedup" && "SHA-256 Instant Dedup..."}
              {uploadProgress.phase === "uploading" && "Streaming directly to Go..."}
              {uploadProgress.phase === "done" && "Upload Complete"}
            </span>
            <span className="font-mono text-[11px] text-stone-400 dark:text-zinc-500">
              {uploadProgress.uploaded + uploadProgress.deduplicated + uploadProgress.failed}/
              {uploadProgress.total}
            </span>
          </div>
          <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-stone-200 dark:bg-white/[0.08]">
            <div
              className="h-full rounded-full bg-sky-500 transition-all"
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
          <div className="mt-2 flex justify-between text-[11px] text-stone-500 dark:text-zinc-400">
            <span>Uploaded: {uploadProgress.uploaded}</span>
            <span>0B Dedup: {uploadProgress.deduplicated}</span>
            {uploadProgress.failed > 0 && (
              <span className="text-rose-500">Failed: {uploadProgress.failed}</span>
            )}
          </div>
        </div>
      )}

      {/* Floating Toast Notification */}
      {toastMsg && (
        <div className="rv-modal-in fixed bottom-5 left-1/2 z-50 -translate-x-1/2 rounded-full border border-white/[0.1] bg-zinc-900/95 px-4 py-2 text-xs font-medium text-zinc-100 shadow-2xl backdrop-blur-xl">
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
      className={`group relative flex w-full items-center justify-between rounded-lg px-2.5 py-1.5 text-left transition ${
        active
          ? "bg-white font-medium text-stone-900 shadow-[0_1px_2px_rgba(0,0,0,0.05)] ring-1 ring-stone-200/90 dark:bg-white/[0.08] dark:text-zinc-100 dark:shadow-none dark:ring-white/[0.08]"
          : "text-stone-600 hover:bg-stone-200/60 hover:text-stone-900 dark:text-zinc-400 dark:hover:bg-white/[0.04] dark:hover:text-zinc-200"
      }`}
    >
      <span className="inline-flex min-w-0 items-center gap-2.5">
        <span className={active ? "text-sky-600 dark:text-sky-400" : "opacity-75"}>{icon}</span>
        <span className="truncate">{label}</span>
      </span>
      {typeof count === "number" && count > 0 && (
        <span className="ml-2 shrink-0 font-mono text-[10px] text-stone-400 dark:text-zinc-500">
          {count}
        </span>
      )}
    </button>
  );
}
