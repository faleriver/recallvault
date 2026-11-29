"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import {
  AlertCircle,
  Bookmark,
  ExternalLink,
  FileCode2,
  Globe,
  Image as ImageIcon,
  Loader2,
  ScanText,
} from "lucide-react";
import Link from "next/link";
import { useEffect, useMemo, useRef, useState } from "react";
import type { ItemSummary } from "@/lib/api-client";

interface VirtualMasonryProps {
  items: ItemSummary[];
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
}

function getColumnCount(width: number): number {
  if (width >= 1280) return 4;
  if (width >= 900) return 3;
  if (width >= 560) return 2;
  return 1;
}

function estimateRowHeight(row: ItemSummary[], colWidth: number): number {
  let maxCardH = 175;
  for (const item of row) {
    let h = 132; // text body + metadata padding
    if (item.thumb_url) {
      const ratio =
        item.width && item.height && item.width > 0
          ? Math.min(Math.max(item.height / item.width, 0.45), 1.35)
          : 0.62;
      h += Math.round(colWidth * ratio);
    } else if (item.summary_snippet && item.summary_snippet.length > 90) {
      h += 48;
    }
    if (h > maxCardH) maxCardH = h;
  }
  return maxCardH + 16;
}

export function VirtualMasonry({
  items,
  hasMore,
  loadingMore,
  onLoadMore,
}: VirtualMasonryProps) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [containerWidth, setContainerWidth] = useState(1080);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const update = () => setContainerWidth(el.clientWidth || 1080);
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const cols = getColumnCount(containerWidth);
  const colWidth = Math.max(200, Math.floor((containerWidth - (cols - 1) * 16 - 32) / cols));

  const rows = useMemo(() => {
    const out: ItemSummary[][] = [];
    for (let i = 0; i < items.length; i += cols) {
      out.push(items.slice(i, i + cols));
    }
    return out;
  }, [items, cols]);

  const rowVirtualizer = useVirtualizer({
    count: hasMore ? rows.length + 1 : rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => {
      if (index >= rows.length) return 64;
      return estimateRowHeight(rows[index], colWidth);
    },
    overscan: 5,
  });

  const virtualRows = rowVirtualizer.getVirtualItems();

  useEffect(() => {
    const last = virtualRows[virtualRows.length - 1];
    if (!last) return;
    if (last.index >= rows.length - 1 && hasMore && !loadingMore) {
      onLoadMore();
    }
  }, [virtualRows, rows.length, hasMore, loadingMore, onLoadMore]);

  if (items.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center p-12 text-center">
        <div className="rounded-xl border border-dashed border-zinc-300 bg-white/60 px-10 py-12 dark:border-zinc-800 dark:bg-zinc-900/30">
          <p className="text-sm font-medium text-zinc-700 dark:text-zinc-200">
            No fragments captured in this view yet
          </p>
          <p className="mt-1.5 text-xs text-zinc-500 dark:text-zinc-400">
            Press <kbd className="rounded border border-zinc-300 px-1.5 py-0.5 font-mono dark:border-zinc-700">Ctrl+V</kbd> to paste a screenshot or URL, or drag a folder anywhere onto this window.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div ref={scrollRef} className="flex-1 overflow-y-auto px-4 py-4">
      <div
        className="relative w-full"
        style={{ height: `${rowVirtualizer.getTotalSize()}px` }}
      >
        {virtualRows.map((vRow) => {
          const isLoaderRow = vRow.index >= rows.length;
          return (
            <div
              key={vRow.key}
              data-index={vRow.index}
              ref={rowVirtualizer.measureElement}
              style={{
                position: "absolute",
                top: 0,
                left: 0,
                width: "100%",
                transform: `translateY(${vRow.start}px)`,
              }}
              className="pb-4"
            >
              {isLoaderRow ? (
                <div className="flex items-center justify-center py-4 text-xs text-zinc-500">
                  {loadingMore ? (
                    <span className="inline-flex items-center gap-2">
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      Loading more fragments...
                    </span>
                  ) : (
                    <span>End of vault</span>
                  )}
                </div>
              ) : (
                <div
                  className="grid gap-4"
                  style={{ gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` }}
                >
                  {rows[vRow.index].map((item) => (
                    <FragmentCard key={item.id} item={item} />
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

function FragmentCard({ item }: { item: ItemSummary }) {
  const aspectStyle =
    item.width && item.height && item.width > 0
      ? { aspectRatio: `${item.width} / ${item.height}` }
      : { aspectRatio: "16 / 10" };

  return (
    <Link
      href={`/items/${item.id}`}
      className="group flex flex-col overflow-hidden rounded-xl border border-zinc-200/90 bg-white transition hover:border-indigo-400/70 hover:shadow-md dark:border-zinc-800/90 dark:bg-[#111318] dark:hover:border-indigo-500/50"
    >
      {item.thumb_url && (
        <div
          style={aspectStyle}
          className="relative max-h-60 w-full overflow-hidden border-b border-zinc-100 bg-zinc-900 dark:border-zinc-800/80"
        >
          <img
            src={item.thumb_url}
            alt={item.title}
            loading="lazy"
            className="h-full w-full object-cover transition duration-300 group-hover:scale-[1.02]"
          />
          {item.ingest_status !== "ready" && (
            <span className="absolute top-2 right-2 inline-flex items-center gap-1 rounded-full bg-zinc-950/80 px-2 py-0.5 text-[10px] font-medium text-amber-300 backdrop-blur">
              <Loader2 className="h-2.5 w-2.5 animate-spin" />
              {item.ingest_status === "failed" ? "Failed" : "Processing"}
            </span>
          )}
        </div>
      )}

      <div className="flex flex-1 flex-col p-3.5">
        <div className="flex items-start justify-between gap-2">
          <h3 className="line-clamp-2 text-[13px] font-semibold leading-snug text-zinc-900 group-hover:text-indigo-500 dark:text-zinc-100 dark:group-hover:text-indigo-300">
            {item.title}
          </h3>
          {item.original_url && (
            <ExternalLink className="mt-0.5 h-3.5 w-3.5 shrink-0 text-zinc-400 opacity-0 transition group-hover:opacity-100" />
          )}
        </div>

        {(item.summary_snippet || item.ocr_text_preview) && (
          <p className="mt-1.5 line-clamp-3 text-xs leading-relaxed text-zinc-500 dark:text-zinc-400">
            {item.summary_snippet || item.ocr_text_preview}
          </p>
        )}

        <div className="mt-auto flex flex-wrap items-center gap-1.5 pt-3">
          <KindBadge kind={item.kind} />

          {item.ingest_status !== "ready" && !item.thumb_url && (
            <span className="inline-flex items-center gap-1 rounded border border-amber-500/30 bg-amber-500/10 px-1.5 py-0.5 text-[10px] font-medium text-amber-600 dark:text-amber-300">
              <Loader2 className="h-2.5 w-2.5 animate-spin" />
              {item.ingest_status}
            </span>
          )}

          {item.ocr_text_preview && (
            <span className="inline-flex items-center gap-1 rounded border border-emerald-500/30 bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-300">
              <ScanText className="h-2.5 w-2.5" />
              OCR
            </span>
          )}

          {item.link_status === "dead_404" && (
            <span className="inline-flex items-center gap-1 rounded border border-rose-500/30 bg-rose-500/10 px-1.5 py-0.5 text-[10px] font-medium text-rose-600 dark:text-rose-300">
              <AlertCircle className="h-2.5 w-2.5" />
              404 Dead Link
            </span>
          )}

          <span className="ml-auto font-mono text-[10px] text-zinc-400">
            {new Date(item.created_at).toLocaleDateString()}
          </span>
        </div>
      </div>
    </Link>
  );
}

function KindBadge({ kind }: { kind: ItemSummary["kind"] }) {
  const styles: Record<string, { label: string; icon: React.ReactNode }> = {
    screenshot: { label: "Screenshot", icon: <ImageIcon className="h-2.5 w-2.5" /> },
    webpage: { label: "Webpage", icon: <Globe className="h-2.5 w-2.5" /> },
    bookmark: { label: "Bookmark", icon: <Bookmark className="h-2.5 w-2.5" /> },
    note: { label: "Note", icon: <FileCode2 className="h-2.5 w-2.5" /> },
    pdf: { label: "PDF", icon: <FileCode2 className="h-2.5 w-2.5" /> },
  };
  const info = styles[kind] || { label: kind, icon: null };
  return (
    <span className="inline-flex items-center gap-1 rounded border border-zinc-200 bg-zinc-50 px-1.5 py-0.5 text-[10px] font-medium text-zinc-600 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-400">
      {info.icon}
      {info.label}
    </span>
  );
}
