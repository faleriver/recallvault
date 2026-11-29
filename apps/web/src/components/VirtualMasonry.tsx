"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import {
  AlertCircle,
  ArrowUpRight,
  Bookmark,
  FileCode2,
  Globe,
  Image as ImageIcon,
  Loader2,
  ScanText,
  UploadCloud,
} from "lucide-react";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import type { ItemSummary } from "@/lib/api-client";

interface VirtualMasonryProps {
  items: ItemSummary[];
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
}

const GAP = 16;

function getColumnCount(width: number): number {
  if (width >= 1420) return 5;
  if (width >= 1120) return 4;
  if (width >= 820) return 3;
  if (width >= 520) return 2;
  return 1;
}

function estimateCardHeight(item: ItemSummary | undefined, colWidth: number): number {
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

export function VirtualMasonry({
  items,
  hasMore,
  loadingMore,
  onLoadMore,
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
  }, []);

  const cols = getColumnCount(innerWidth);
  const colWidth = Math.max(180, (innerWidth - GAP * (cols - 1)) / cols);

  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => estimateCardHeight(items[index], colWidth),
    lanes: cols,
    gap: GAP,
    overscan: 8,
  });

  useEffect(() => {
    virtualizer.measure();
  }, [cols, colWidth, virtualizer]);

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
            anywhere to paste a screenshot or link, or drop a folder straight onto this canvas.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div ref={scrollRef} className="flex-1 overflow-y-auto px-5 py-5 sm:px-7">
      <div ref={contentRef} className="mx-auto w-full max-w-[1680px]">
        <div
          className="relative w-full"
          style={{ height: `${virtualizer.getTotalSize()}px` }}
        >
          {virtualItems.map((vItem) => {
            const item = items[vItem.index];
            if (!item) return null;
            return (
              <div
                key={item.id}
                data-index={vItem.index}
                ref={virtualizer.measureElement}
                style={{
                  position: "absolute",
                  top: 0,
                  left: `${vItem.lane * (colWidth + GAP)}px`,
                  width: `${colWidth}px`,
                  transform: `translateY(${vItem.start}px)`,
                }}
              >
                <FragmentCard item={item} />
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

function FragmentCard({ item }: { item: ItemSummary }) {
  const hostname = extractHostname(item.original_url);
  const isScreenshot = Boolean(item.thumb_url);
  const isNote = !isScreenshot && !item.original_url;
  const snippet = (item.summary_snippet || item.ocr_text_preview || "").trim();
  const isCode = !isScreenshot && looksCodeHeavy(snippet);

  const aspectStyle =
    item.width && item.height && item.width > 0
      ? { aspectRatio: `${item.width} / ${item.height}` }
      : { aspectRatio: "16 / 10" };

  return (
    <Link
      href={`/items/${item.id}`}
      className={`group relative flex flex-col overflow-hidden rounded-2xl border transition-all duration-200 hover:-translate-y-0.5 ${
        isNote
          ? "border-stone-200/90 bg-white/95 shadow-[0_1px_2px_rgba(28,25,23,0.04)] hover:border-stone-300 hover:shadow-[0_14px_30px_-14px_rgba(28,25,23,0.14)] dark:border-white/[0.07] dark:bg-[#111218] dark:hover:border-white/[0.16] dark:hover:shadow-[0_16px_36px_-14px_rgba(0,0,0,0.75)]"
          : "border-stone-200/90 bg-white shadow-[0_1px_2px_rgba(28,25,23,0.04)] hover:border-stone-300 hover:shadow-[0_14px_30px_-14px_rgba(28,25,23,0.14)] dark:border-white/[0.07] dark:bg-[#111218] dark:hover:border-white/[0.16] dark:hover:shadow-[0_16px_36px_-14px_rgba(0,0,0,0.75)]"
      }`}
    >
      {/* Screenshot Edge-to-Edge Media Stage */}
      {isScreenshot && item.thumb_url && (
        <div
          style={aspectStyle}
          className="relative max-h-72 w-full overflow-hidden bg-zinc-950"
        >
          <img
            src={item.thumb_url}
            alt={item.title}
            loading="lazy"
            className="h-full w-full object-cover transition duration-500 ease-out group-hover:scale-[1.03]"
          />
          {/* Subtle inner bottom scrim */}
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-14 bg-gradient-to-t from-black/45 via-black/10 to-transparent" />

          {/* Floating Glass Status Badges */}
          {item.ingest_status !== "ready" && (
            <span className="absolute top-2.5 right-2.5 inline-flex items-center gap-1 rounded-full border border-amber-400/30 bg-zinc-950/80 px-2.5 py-0.5 text-[10px] font-medium text-amber-300 backdrop-blur-md">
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
      <div className="flex flex-col p-4">
        {/* Top Metadata Strip for Webpages / Bookmarks / Notes */}
        {!isScreenshot && (
          <div className="mb-2 flex items-center justify-between gap-2">
            {hostname ? (
              <span className="inline-flex min-w-0 items-center gap-1.5 text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-md bg-stone-100 text-stone-500 dark:bg-white/[0.06] dark:text-zinc-400">
                  {item.kind === "bookmark" ? (
                    <Bookmark className="h-2.5 w-2.5" />
                  ) : (
                    <Globe className="h-2.5 w-2.5" />
                  )}
                </span>
                <span className="truncate">{hostname}</span>
              </span>
            ) : (
              <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-stone-400 dark:text-zinc-500">
                <FileCode2 className="h-3 w-3 text-sky-500/80" />
                <span className="capitalize">{item.kind}</span>
              </span>
            )}

            {item.link_status === "dead_404" ? (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-rose-500/25 bg-rose-500/10 px-2 py-0.5 text-[10px] font-medium text-rose-600 dark:text-rose-400">
                <AlertCircle className="h-2.5 w-2.5" />
                404 Archived
              </span>
            ) : item.ingest_status !== "ready" ? (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-amber-500/25 bg-amber-500/10 px-2 py-0.5 text-[10px] font-medium text-amber-600 dark:text-amber-300">
                <Loader2 className="h-2.5 w-2.5 animate-spin" />
                {item.ingest_status}
              </span>
            ) : (
              <ArrowUpRight className="h-3.5 w-3.5 shrink-0 text-stone-300 opacity-0 transition duration-150 group-hover:translate-x-0.5 group-hover:-translate-y-0.5 group-hover:text-sky-500 group-hover:opacity-100 dark:text-zinc-600 dark:group-hover:text-sky-400" />
            )}
          </div>
        )}

        {/* Title */}
        <h3
          className={`font-semibold tracking-[-0.015em] text-stone-900 transition-colors group-hover:text-sky-600 dark:text-zinc-100 dark:group-hover:text-sky-300 ${
            isScreenshot
              ? "line-clamp-1 text-[13.5px] leading-snug"
              : "line-clamp-2 text-[14px] leading-[1.4]"
          }`}
        >
          {item.title}
        </h3>

        {/* Snippet / OCR Preview */}
        {snippet && (
          <p
            className={`mt-2 leading-relaxed ${
              isScreenshot
                ? "line-clamp-2 text-[12px] text-stone-500 dark:text-zinc-400"
                : isCode
                  ? "line-clamp-3 rounded-lg border border-stone-200/70 bg-stone-50/90 px-2.5 py-2 font-mono text-[11px] text-stone-600 dark:border-white/[0.06] dark:bg-black/30 dark:text-zinc-400"
                  : "line-clamp-3 text-[12.5px] text-stone-500 dark:text-zinc-400"
            }`}
          >
            {snippet}
          </p>
        )}

        {/* Understated Footer */}
        <div className="mt-3 flex items-center justify-between gap-2 border-t border-stone-100 pt-2.5 text-[11px] text-stone-400 dark:border-white/[0.05] dark:text-zinc-500">
          <span className="inline-flex items-center gap-1.5 capitalize">
            {isScreenshot && <ImageIcon className="h-3 w-3 opacity-75" />}
            {item.kind}
          </span>
          <span className="font-mono text-[10.5px]">{formatShortDate(item.created_at)}</span>
        </div>
      </div>
    </Link>
  );
}
