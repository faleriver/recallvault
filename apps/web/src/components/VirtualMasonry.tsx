"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import {
  AlertCircle,
  ArrowUpRight,
  Bookmark,
  Check,
  Copy,
  ExternalLink,
  Eye,
  FileCode2,
  FileText,
  Globe,
  Image as ImageIcon,
  Loader2,
  ScanText,
  UploadCloud,
} from "lucide-react";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import type { ItemSummary } from "@/lib/api-client";

export type VaultViewMode = "masonry" | "grid" | "list";

interface VirtualMasonryProps {
  items: ItemSummary[];
  viewMode: VaultViewMode;
  selectedItemId: string | null;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  onPreviewItem: (index: number) => void;
  onCopySuccess: (msg: string) => void;
  onBlobTicketExpired?: () => void;
}

const GAP = 16;
const LIST_GAP = 8;

function getColumnCount(width: number, viewMode: VaultViewMode): number {
  if (viewMode === "list") return 1;
  if (viewMode === "grid") {
    if (width >= 1360) return 4;
    if (width >= 960) return 3;
    if (width >= 560) return 2;
    return 1;
  }
  if (width >= 1420) return 5;
  if (width >= 1120) return 4;
  if (width >= 820) return 3;
  if (width >= 520) return 2;
  return 1;
}

function estimateCardHeight(
  item: ItemSummary | undefined,
  colWidth: number,
  viewMode: VaultViewMode,
): number {
  if (viewMode === "list") return 80;
  if (viewMode === "grid") return 284;
  if (!item) return 180;
  let h = 112;
  if (item.thumb_url) {
    const ratio =
      item.width && item.height && item.width > 0
        ? Math.min(Math.max(item.height / item.width, 0.45), 1.35)
        : 0.62;
    h += Math.min(Math.round(colWidth * ratio), 288);
    if (item.ocr_text_preview) h += 36;
  } else {
    const snippetLen = (item.summary_snippet || "").length;
    if (snippetLen > 120) h += 68;
    else if (snippetLen > 40) h += 46;
    if (item.original_url) h += 24;
  }
  return h;
}

function extractHostname(rawUrl?: string | null): string | null {
  if (!rawUrl) return null;
  try {
    return new URL(rawUrl).hostname.replace(/^www\./i, "");
  } catch {
    return null;
  }
}

/**
 * Deterministic 100% offline/private domain monogram palette (zero external favicon leaks).
 */
const MONOGRAM_TONES = [
  "bg-sky-500/12 text-sky-700 border-sky-500/20 dark:bg-sky-400/15 dark:text-sky-300 dark:border-sky-400/20",
  "bg-emerald-500/12 text-emerald-700 border-emerald-500/20 dark:bg-emerald-400/15 dark:text-emerald-300 dark:border-emerald-400/20",
  "bg-violet-500/12 text-violet-700 border-violet-500/20 dark:bg-violet-400/15 dark:text-violet-300 dark:border-violet-400/20",
  "bg-amber-500/12 text-amber-700 border-amber-500/20 dark:bg-amber-400/15 dark:text-amber-300 dark:border-amber-400/20",
  "bg-rose-500/12 text-rose-700 border-rose-500/20 dark:bg-rose-400/15 dark:text-rose-300 dark:border-rose-400/20",
  "bg-cyan-500/12 text-cyan-700 border-cyan-500/20 dark:bg-cyan-400/15 dark:text-cyan-300 dark:border-cyan-400/20",
];

function domainTone(hostname: string): string {
  let hash = 0;
  for (let i = 0; i < hostname.length; i++) {
    hash = (hash * 31 + hostname.charCodeAt(i)) | 0;
  }
  return MONOGRAM_TONES[Math.abs(hash) % MONOGRAM_TONES.length];
}

function formatShortDate(iso: string): string {
  try {
    const d = new Date(iso);
    return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  } catch {
    return "";
  }
}

function looksCodeHeavy(text: string): boolean {
  return /```|=>|func |SELECT |CREATE |docker |kubectl|ECONNREFUSED|0x[0-9a-f]+/i.test(text);
}

/**
 * Multi-View 60fps Virtualized Vault Feed (Karakeep + Raindrop.io + Cosmos.so inspired).
 * Supports Masonry flow, Uniform Grid gallery, and High-Density List views with
 * hover quick-actions and non-destructive slide-over preview triggers.
 */
export function VirtualMasonry({
  items,
  viewMode,
  selectedItemId,
  hasMore,
  loadingMore,
  onLoadMore,
  onPreviewItem,
  onCopySuccess,
  onBlobTicketExpired,
}: VirtualMasonryProps) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const [innerWidth, setInnerWidth] = useState(1080);

  useEffect(() => {
    const el = contentRef.current || scrollRef.current;
    if (!el) return;
    const update = () => {
      const w = el.clientWidth;
      if (w > 0) setInnerWidth(w);
    };
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, [viewMode]);

  const gap = viewMode === "list" ? LIST_GAP : GAP;
  const cols = getColumnCount(innerWidth, viewMode);
  const colWidth =
    cols === 1 ? innerWidth : Math.max(180, (innerWidth - gap * (cols - 1)) / cols);

  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => estimateCardHeight(items[index], colWidth, viewMode),
    lanes: cols,
    gap,
    overscan: 8,
  });

  useEffect(() => {
    virtualizer.measure();
  }, [cols, colWidth, viewMode, virtualizer]);

  const virtualItems = virtualizer.getVirtualItems();

  useEffect(() => {
    const last = virtualItems[virtualItems.length - 1];
    if (!last) return;
    if (last.index >= items.length - 6 && hasMore && !loadingMore) {
      onLoadMore();
    }
  }, [virtualItems, items.length, hasMore, loadingMore, onLoadMore]);

  if (items.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center p-10 text-center">
        <div className="rv-dot-grid max-w-md rounded-2xl border border-stone-200/90 bg-white/80 px-10 py-12 shadow-sm dark:border-white/[0.08] dark:bg-[#111218]/80">
          <div className="mx-auto mb-4 flex h-11 w-11 items-center justify-center rounded-xl border border-stone-200 bg-stone-50 text-stone-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-400">
            <UploadCloud className="h-5 w-5" />
          </div>
          <p className="text-sm font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">
            This view is quiet for now
          </p>
          <p className="mt-2 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
            Press{" "}
            <kbd className="rounded border border-stone-300 bg-stone-100 px-1.5 py-0.5 font-mono text-[11px] text-stone-700 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-zinc-300">
              Ctrl+V
            </kbd>{" "}
            to paste a screenshot or URL, press{" "}
            <kbd className="rounded border border-stone-300 bg-stone-100 px-1.5 py-0.5 font-mono text-[11px] text-stone-700 dark:border-white/[0.12] dark:bg-white/[0.06] dark:text-zinc-300">
              N
            </kbd>{" "}
            for a quick note, or drop a folder straight onto this canvas.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div ref={scrollRef} className="flex-1 overflow-y-auto px-5 py-5 sm:px-7">
      <div
        ref={contentRef}
        className={`mx-auto w-full ${viewMode === "list" ? "max-w-5xl" : "max-w-[1680px]"}`}
      >
        <div
          className="relative w-full"
          style={{ height: `${virtualizer.getTotalSize()}px` }}
        >
          {virtualItems.map((vItem) => {
            const item = items[vItem.index];
            if (!item) return null;
            const isSelected = selectedItemId === item.id;

            return (
              <div
                key={`${viewMode}-${item.id}`}
                data-index={vItem.index}
                ref={virtualizer.measureElement}
                style={{
                  position: "absolute",
                  top: 0,
                  left: `${vItem.lane * (colWidth + gap)}px`,
                  width: `${colWidth}px`,
                  transform: `translateY(${vItem.start}px)`,
                }}
              >
                {viewMode === "list" ? (
                  <ListRowCard
                    item={item}
                    selected={isSelected}
                    onPreview={() => onPreviewItem(vItem.index)}
                    onCopySuccess={onCopySuccess}
                    onImageError={onBlobTicketExpired}
                  />
                ) : (
                  <FragmentCard
                    item={item}
                    uniformGrid={viewMode === "grid"}
                    selected={isSelected}
                    onPreview={() => onPreviewItem(vItem.index)}
                    onCopySuccess={onCopySuccess}
                    onImageError={onBlobTicketExpired}
                  />
                )}
              </div>
            );
          })}
        </div>

        {(hasMore || loadingMore) && (
          <div className="flex items-center justify-center py-8 text-xs text-stone-400 dark:text-zinc-500">
            {loadingMore ? (
              <span className="inline-flex items-center gap-2 rounded-full border border-stone-200/80 bg-white/80 px-3.5 py-1.5 dark:border-white/[0.08] dark:bg-white/[0.03]">
                <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-500" />
                Loading more fragments...
              </span>
            ) : (
              <button
                type="button"
                onClick={onLoadMore}
                className="rounded-full border border-stone-200/90 bg-white/80 px-4 py-1.5 text-xs font-medium text-stone-600 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-400 dark:hover:border-white/[0.15] dark:hover:text-zinc-200"
              >
                Load more
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

function CardQuickActions({
  item,
  onPreview,
  onCopySuccess,
  overlay = true,
}: {
  item: ItemSummary;
  onPreview: () => void;
  onCopySuccess: (msg: string) => void;
  overlay?: boolean;
}) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const payload =
      item.original_url || item.ocr_text_preview || item.summary_snippet || item.title;
    try {
      await navigator.clipboard.writeText(payload);
      setCopied(true);
      onCopySuccess(item.original_url ? "Copied link to clipboard" : "Copied text to clipboard");
      setTimeout(() => setCopied(false), 1600);
    } catch {
      onCopySuccess("Clipboard unavailable");
    }
  };

  return (
    <div
      className={
        overlay
          ? "absolute top-2.5 right-2.5 z-10 flex items-center gap-1 rounded-xl border border-stone-200/90 bg-white/90 p-1 opacity-0 shadow-lg backdrop-blur-md transition duration-150 group-hover:opacity-100 focus-within:opacity-100 dark:border-white/[0.14] dark:bg-[#11131B]/90"
          : "flex shrink-0 items-center gap-1 opacity-0 transition duration-150 group-hover:opacity-100 focus-within:opacity-100"
      }
      onClick={(e) => e.stopPropagation()}
    >
      <button
        type="button"
        onClick={(e) => {
          e.preventDefault();
          e.stopPropagation();
          onPreview();
        }}
        title="Quick preview"
        className="inline-flex h-6 w-6 items-center justify-center rounded-lg text-stone-600 transition hover:bg-stone-100 hover:text-stone-950 dark:text-zinc-300 dark:hover:bg-white/[0.1] dark:hover:text-white"
      >
        <Eye className="h-3.5 w-3.5" />
      </button>

      <button
        type="button"
        onClick={handleCopy}
        title={item.original_url ? "Copy URL" : "Copy OCR / snippet"}
        className="inline-flex h-6 w-6 items-center justify-center rounded-lg text-stone-600 transition hover:bg-stone-100 hover:text-stone-950 dark:text-zinc-300 dark:hover:bg-white/[0.1] dark:hover:text-white"
      >
        {copied ? (
          <Check className="h-3.5 w-3.5 text-emerald-500" />
        ) : (
          <Copy className="h-3.5 w-3.5" />
        )}
      </button>

      {item.original_url && (
        <a
          href={item.original_url}
          target="_blank"
          rel="noopener noreferrer"
          title="Open origin URL"
          className="inline-flex h-6 w-6 items-center justify-center rounded-lg text-stone-600 transition hover:bg-stone-100 hover:text-stone-950 dark:text-zinc-300 dark:hover:bg-white/[0.1] dark:hover:text-white"
        >
          <ExternalLink className="h-3.5 w-3.5" />
        </a>
      )}

      <Link
        href={`/items/${item.id}`}
        title="Open full RSC reader"
        className="inline-flex h-6 w-6 items-center justify-center rounded-lg text-stone-600 transition hover:bg-sky-500/15 hover:text-sky-600 dark:text-zinc-300 dark:hover:bg-sky-400/15 dark:hover:text-sky-300"
      >
        <ArrowUpRight className="h-3.5 w-3.5" />
      </Link>
    </div>
  );
}

function FragmentCard({
  item,
  uniformGrid,
  selected,
  onPreview,
  onCopySuccess,
  onImageError,
}: {
  item: ItemSummary;
  uniformGrid: boolean;
  selected: boolean;
  onPreview: () => void;
  onCopySuccess: (msg: string) => void;
  onImageError?: () => void;
}) {
  const hostname = extractHostname(item.original_url);
  const isScreenshot = Boolean(item.thumb_url);
  const snippet = (item.summary_snippet || item.ocr_text_preview || "").trim();
  const isCode = !isScreenshot && looksCodeHeavy(snippet);

  const aspectStyle = uniformGrid
    ? { aspectRatio: "16 / 10" }
    : item.width && item.height && item.width > 0
      ? { aspectRatio: `${item.width} / ${item.height}` }
      : { aspectRatio: "16 / 10" };

  const handleCardClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.metaKey || e.ctrlKey) {
      window.open(`/items/${item.id}`, "_blank", "noopener,noreferrer");
      return;
    }
    onPreview();
  };

  return (
    <div
      role="button"
      tabIndex={0}
      onClick={handleCardClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onPreview();
        }
      }}
      className={`group relative flex cursor-pointer flex-col overflow-hidden rounded-2xl border text-left transition-all duration-200 hover:-translate-y-0.5 focus-visible:ring-2 focus-visible:ring-sky-500/50 focus-visible:outline-none ${
        uniformGrid ? "h-[280px]" : ""
      } ${
        selected
          ? "border-sky-500/60 bg-white shadow-[0_14px_34px_-14px_rgba(14,165,233,0.3)] ring-1 ring-sky-500/25 dark:border-sky-400/60 dark:bg-[#131520] dark:ring-sky-400/25"
          : "border-stone-200/90 bg-white shadow-[0_1px_2px_rgba(28,25,23,0.04)] hover:border-stone-300 hover:shadow-[0_14px_30px_-14px_rgba(28,25,23,0.14)] dark:border-white/[0.07] dark:bg-[#111218] dark:hover:border-white/[0.16] dark:hover:shadow-[0_16px_36px_-14px_rgba(0,0,0,0.75)]"
      }`}
    >
      {/* Karakeep / Linkwarden Hover Micro-Toolbar */}
      <CardQuickActions
        item={item}
        onPreview={onPreview}
        onCopySuccess={onCopySuccess}
      />

      {/* Screenshot Edge-to-Edge Media Stage */}
      {isScreenshot && item.thumb_url && (
        <div
          style={aspectStyle}
          className={`relative w-full shrink-0 overflow-hidden bg-zinc-950 ${
            uniformGrid ? "max-h-[146px]" : "max-h-72"
          }`}
        >
          <img
            src={item.thumb_url}
            alt={item.title}
            loading="lazy"
            onError={() => onImageError?.()}
            className="h-full w-full object-cover transition duration-500 ease-out group-hover:scale-[1.03]"
          />
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-14 bg-gradient-to-t from-black/50 via-black/10 to-transparent" />

          {item.ingest_status !== "ready" && (
            <span className="absolute top-2.5 left-2.5 inline-flex items-center gap-1 rounded-full border border-amber-400/30 bg-zinc-950/80 px-2.5 py-0.5 text-[10px] font-medium text-amber-300 backdrop-blur-md">
              <Loader2 className="h-2.5 w-2.5 animate-spin" />
              {item.ingest_status === "failed" ? "Failed" : "Indexing"}
            </span>
          )}

          {item.ocr_text_preview && (
            <span className="absolute bottom-2.5 left-2.5 inline-flex items-center gap-1 rounded-full border border-white/15 bg-zinc-950/75 px-2 py-0.5 text-[10px] font-medium text-emerald-300 backdrop-blur-md">
              <ScanText className="h-2.5 w-2.5" />
              OCR
            </span>
          )}
        </div>
      )}

      {/* Card Content Body */}
      <div className="flex flex-1 flex-col p-4">
        {!isScreenshot && (
          <div className="mb-2 flex items-center justify-between gap-2 pr-10">
            {hostname ? (
              <span className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                <span
                  className={`flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-md border font-mono text-[9.5px] font-bold uppercase ${domainTone(
                    hostname,
                  )}`}
                >
                  {hostname[0]}
                </span>
                <span className="truncate">{hostname}</span>
              </span>
            ) : (
              <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-stone-400 dark:text-zinc-500">
                {item.kind === "note" ? (
                  <FileText className="h-3 w-3 text-sky-500/85" />
                ) : (
                  <FileCode2 className="h-3 w-3 text-sky-500/80" />
                )}
                <span className="capitalize">{item.kind}</span>
              </span>
            )}

            {item.link_status === "dead_404" ? (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-rose-500/25 bg-rose-500/10 px-2 py-0.5 text-[10px] font-medium text-rose-600 dark:text-rose-400">
                <AlertCircle className="h-2.5 w-2.5" />
                404
              </span>
            ) : item.ingest_status !== "ready" ? (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-amber-500/25 bg-amber-500/10 px-2 py-0.5 text-[10px] font-medium text-amber-600 dark:text-amber-300">
                <Loader2 className="h-2.5 w-2.5 animate-spin" />
                {item.ingest_status}
              </span>
            ) : null}
          </div>
        )}

        <h3
          className={`font-semibold tracking-[-0.015em] text-stone-900 transition-colors group-hover:text-sky-600 dark:text-zinc-100 dark:group-hover:text-sky-300 ${
            isScreenshot
              ? "line-clamp-1 text-[13.5px] leading-snug"
              : "line-clamp-2 text-[14px] leading-[1.4]"
          }`}
        >
          {item.title}
        </h3>

        {snippet && (
          <p
            className={`mt-2 leading-relaxed ${
              isScreenshot
                ? "line-clamp-2 text-[12px] text-stone-500 dark:text-zinc-400"
                : isCode
                  ? `rounded-lg border border-stone-200/70 bg-stone-50/90 px-2.5 py-2 font-mono text-[11px] text-stone-600 dark:border-white/[0.06] dark:bg-black/30 dark:text-zinc-400 ${
                      uniformGrid ? "line-clamp-4" : "line-clamp-3"
                    }`
                  : `${
                      uniformGrid ? "line-clamp-4" : "line-clamp-3"
                    } text-[12.5px] text-stone-500 dark:text-zinc-400`
            }`}
          >
            {snippet}
          </p>
        )}

        <div className="mt-auto flex items-center justify-between gap-2 border-t border-stone-100 pt-2.5 text-[11px] text-stone-400 dark:border-white/[0.05] dark:text-zinc-500">
          <span className="inline-flex items-center gap-1.5 capitalize">
            {isScreenshot ? (
              <ImageIcon className="h-3 w-3 opacity-75" />
            ) : item.kind === "bookmark" ? (
              <Bookmark className="h-3 w-3 opacity-75" />
            ) : item.kind === "webpage" ? (
              <Globe className="h-3 w-3 opacity-75" />
            ) : (
              <FileText className="h-3 w-3 opacity-75" />
            )}
            {item.kind}
          </span>
          <span className="font-mono text-[10.5px]">{formatShortDate(item.created_at)}</span>
        </div>
      </div>
    </div>
  );
}

/**
 * Raindrop.io + Karakeep High-Density List Row for rapid scanning of bookmarks, notes, and error logs.
 */
function ListRowCard({
  item,
  selected,
  onPreview,
  onCopySuccess,
  onImageError,
}: {
  item: ItemSummary;
  selected: boolean;
  onPreview: () => void;
  onCopySuccess: (msg: string) => void;
  onImageError?: () => void;
}) {
  const hostname = extractHostname(item.original_url);
  const snippet = (item.summary_snippet || item.ocr_text_preview || "").trim();

  const handleRowClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.metaKey || e.ctrlKey) {
      window.open(`/items/${item.id}`, "_blank", "noopener,noreferrer");
      return;
    }
    onPreview();
  };

  return (
    <div
      role="button"
      tabIndex={0}
      onClick={handleRowClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onPreview();
        }
      }}
      className={`group flex h-[74px] cursor-pointer items-center gap-3.5 rounded-xl border px-3.5 transition-all focus-visible:ring-2 focus-visible:ring-sky-500/50 focus-visible:outline-none ${
        selected
          ? "border-sky-500/60 bg-sky-500/[0.06] ring-1 ring-sky-500/20 dark:border-sky-400/55 dark:bg-sky-400/[0.08]"
          : "border-stone-200/85 bg-white/95 hover:border-stone-300 hover:bg-white dark:border-white/[0.06] dark:bg-[#111218]/90 dark:hover:border-white/[0.14] dark:hover:bg-[#151720]"
      }`}
    >
      {/* Compact Thumbnail or Domain Monogram */}
      {item.thumb_url ? (
        <img
          src={item.thumb_url}
          alt=""
          loading="lazy"
          onError={() => onImageError?.()}
          className="h-12 w-16 shrink-0 rounded-lg border border-stone-200/80 object-cover dark:border-white/[0.08]"
        />
      ) : (
        <div
          className={`flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border font-mono text-xs font-bold uppercase ${
            hostname
              ? domainTone(hostname)
              : "border-stone-200/90 bg-stone-100/80 text-stone-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-400"
          }`}
        >
          {hostname ? (
            hostname[0]
          ) : item.kind === "note" ? (
            <FileText className="h-4 w-4 text-sky-500" />
          ) : (
            <FileCode2 className="h-4 w-4" />
          )}
        </div>
      )}

      {/* Title + Snippet */}
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <h3 className="truncate text-[13.5px] font-semibold tracking-[-0.015em] text-stone-900 transition-colors group-hover:text-sky-600 dark:text-zinc-100 dark:group-hover:text-sky-300">
            {item.title}
          </h3>
          {hostname && (
            <span className="hidden shrink-0 truncate font-mono text-[10.5px] text-stone-400 sm:inline dark:text-zinc-500">
              {hostname}
            </span>
          )}
        </div>
        {snippet && (
          <p className="mt-0.5 line-clamp-1 text-xs text-stone-500 dark:text-zinc-400">
            {snippet}
          </p>
        )}
      </div>

      {/* Status Chips + Date + Hover Quick Actions */}
      <div className="flex shrink-0 items-center gap-2">
        {item.ocr_text_preview && (
          <span className="hidden items-center gap-1 rounded-full border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 text-[10px] font-medium text-emerald-700 sm:inline-flex dark:text-emerald-300">
            <ScanText className="h-2.5 w-2.5" />
            OCR
          </span>
        )}
        {item.link_status === "dead_404" && (
          <span className="inline-flex items-center gap-1 rounded-full border border-rose-500/25 bg-rose-500/10 px-2 py-0.5 text-[10px] font-medium text-rose-600 dark:text-rose-400">
            <AlertCircle className="h-2.5 w-2.5" />
            404
          </span>
        )}
        {item.ingest_status !== "ready" && (
          <span className="inline-flex items-center gap-1 rounded-full border border-amber-500/25 bg-amber-500/10 px-2 py-0.5 text-[10px] font-medium text-amber-600 dark:text-amber-300">
            <Loader2 className="h-2.5 w-2.5 animate-spin" />
            {item.ingest_status}
          </span>
        )}

        <CardQuickActions
          item={item}
          onPreview={onPreview}
          onCopySuccess={onCopySuccess}
          overlay={false}
        />

        <span className="hidden w-12 text-right font-mono text-[10.5px] text-stone-400 md:inline dark:text-zinc-500">
          {formatShortDate(item.created_at)}
        </span>
      </div>
    </div>
  );
}
