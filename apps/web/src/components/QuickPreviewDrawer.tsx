"use client";

import {
  AlertTriangle,
  ArrowUpRight,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  ExternalLink,
  FileText,
  Loader2,
  RefreshCw,
  ScanText,
  Trash2,
  X,
} from "lucide-react";
import Link from "next/link";
import { useEffect, useState } from "react";
import type { ItemDetail, ItemSummary } from "@/lib/api-client";
import { CopyOcrButton } from "./CopyOcrButton";
import { ImageLightbox } from "./ImageLightbox";

interface QuickPreviewDrawerProps {
  items: ItemSummary[];
  activeIndex: number | null;
  isDemo: boolean;
  onClose: () => void;
  onSelectIndex: (nextIndex: number) => void;
  onDeleted: (itemId: string) => void;
  onToast: (msg: string) => void;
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
 * Raindrop.io + Are.na-inspired non-destructive Slide-Over Quick Preview Drawer.
 * Lets users inspect full-res screenshots, copy RapidOCR text, skim archived markdown,
 * and traverse fragments via ArrowLeft / ArrowRight without losing masonry scroll position.
 */
export function QuickPreviewDrawer({
  items,
  activeIndex,
  isDemo,
  onClose,
  onSelectIndex,
  onDeleted,
  onToast,
}: QuickPreviewDrawerProps) {
  const summary =
    activeIndex !== null && activeIndex >= 0 && activeIndex < items.length
      ? items[activeIndex]
      : null;

  const [detail, setDetail] = useState<ItemDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [busyAction, setBusyAction] = useState(false);
  const [copiedUrl, setCopiedUrl] = useState(false);

  const itemId = summary?.id ?? null;

  useEffect(() => {
    if (!itemId) {
      setDetail(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setDetail(null);

    const controller = new AbortController();
    fetch(`/api/v1/items/${encodeURIComponent(itemId)}`, {
      credentials: "same-origin",
      signal: controller.signal,
    })
      .then((res) => (res.ok ? (res.json() as Promise<ItemDetail>) : null))
      .then((data) => {
        if (!cancelled && data) setDetail(data);
      })
      .catch(() => {
        // Fallback smoothly to summary preview
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [itemId]);

  useEffect(() => {
    if (activeIndex === null) return;
    const onKey = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      } else if (e.key === "ArrowLeft" && activeIndex > 0) {
        e.preventDefault();
        onSelectIndex(activeIndex - 1);
      } else if (e.key === "ArrowRight" && activeIndex < items.length - 1) {
        e.preventDefault();
        onSelectIndex(activeIndex + 1);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeIndex, items.length, onClose, onSelectIndex]);

  if (!summary || activeIndex === null) return null;

  const title = detail?.title ?? summary.title;
  const kind = detail?.kind ?? summary.kind;
  const ingestStatus = detail?.ingest_status ?? summary.ingest_status;
  const linkStatus = detail?.link_status ?? summary.link_status;
  const originalUrl = detail?.original_url ?? summary.original_url;
  const hostname = extractHostname(originalUrl);
  const fullImageUrl = detail?.storage_url || detail?.thumb_url || summary.thumb_url || "";
  const ocrText = detail?.ocr_text || summary.ocr_text_preview || "";
  const markdownText = detail?.clean_markdown || summary.summary_snippet || "";
  const canDelete = !(isDemo && detail?.source_channel === "demo");

  const handleCopyLinkOrText = async () => {
    const payload = originalUrl || ocrText || markdownText || title;
    try {
      await navigator.clipboard.writeText(payload);
      setCopiedUrl(true);
      onToast(originalUrl ? "Copied URL to clipboard" : "Copied text to clipboard");
      setTimeout(() => setCopiedUrl(false), 1800);
    } catch {
      onToast("Clipboard permission unavailable");
    }
  };

  const handleRetry = async () => {
    setBusyAction(true);
    try {
      const res = await fetch(`/api/v1/items/${encodeURIComponent(summary.id)}/retry`, {
        method: "POST",
        credentials: "same-origin",
      });
      if (res.ok) {
        onToast("Re-queued fragment for local ONNX analysis");
      }
    } finally {
      setBusyAction(false);
    }
  };

  const handleDelete = async () => {
    if (!canDelete || busyAction) return;
    setBusyAction(true);
    try {
      const res = await fetch(`/api/v1/items/${encodeURIComponent(summary.id)}`, {
        method: "DELETE",
        credentials: "same-origin",
      });
      if (res.ok) {
        onDeleted(summary.id);
        onToast("Fragment removed from vault");
      } else {
        onToast("Unable to delete this fragment");
      }
    } finally {
      setBusyAction(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-40 flex justify-end bg-black/40 backdrop-blur-[2px]"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <aside
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className="rv-drawer-in relative flex h-full w-full max-w-[580px] flex-col border-l border-stone-200/90 bg-[#F9F8F4]/98 shadow-[-20px_0_60px_-20px_rgba(0,0,0,0.45)] backdrop-blur-2xl dark:border-white/[0.08] dark:bg-[#0E1016]/98"
      >
        {/* Top Navigation & Controls */}
        <div className="flex h-14 shrink-0 items-center justify-between gap-2 border-b border-stone-200/75 px-4 sm:px-5 dark:border-white/[0.07]">
          <div className="flex items-center gap-1.5">
            <div className="inline-flex items-center rounded-lg border border-stone-200/90 bg-white p-0.5 dark:border-white/[0.08] dark:bg-white/[0.03]">
              <button
                type="button"
                disabled={activeIndex <= 0}
                onClick={() => onSelectIndex(activeIndex - 1)}
                title="Previous fragment (←)"
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-stone-600 transition hover:bg-stone-100 hover:text-stone-900 disabled:opacity-30 dark:text-zinc-300 dark:hover:bg-white/[0.08]"
              >
                <ChevronLeft className="h-4 w-4" />
              </button>
              <span className="px-2 font-mono text-[10.5px] text-stone-500 dark:text-zinc-400">
                {activeIndex + 1} / {items.length}
              </span>
              <button
                type="button"
                disabled={activeIndex >= items.length - 1}
                onClick={() => onSelectIndex(activeIndex + 1)}
                title="Next fragment (→)"
                className="inline-flex h-7 w-7 items-center justify-center rounded-md text-stone-600 transition hover:bg-stone-100 hover:text-stone-900 disabled:opacity-30 dark:text-zinc-300 dark:hover:bg-white/[0.08]"
              >
                <ChevronRight className="h-4 w-4" />
              </button>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <Link
              href={`/items/${summary.id}`}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-stone-900 px-3 text-xs font-medium text-white shadow-xs transition hover:bg-stone-800 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
            >
              Full Reader
              <ArrowUpRight className="h-3.5 w-3.5" />
            </Link>
            <button
              type="button"
              onClick={onClose}
              className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-stone-200/90 bg-white text-stone-500 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-400 dark:hover:text-zinc-100"
              aria-label="Close quick preview"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {/* Scrollable Preview Content */}
        <div className="flex-1 space-y-5 overflow-y-auto px-5 py-5 sm:px-6">
          {/* Anti-Rot 404 Callout */}
          {linkStatus === "dead_404" && (
            <div className="flex items-start gap-2.5 rounded-xl border border-rose-500/25 bg-rose-500/[0.08] px-3.5 py-3 text-xs text-rose-700 dark:text-rose-300">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-rose-500" />
              <div>
                <p className="font-semibold">404 Dead Link · Anti-Rot Copy Safe</p>
                <p className="mt-0.5 text-[11.5px] opacity-85">
                  Origin URL is gone; RecallVault preserves your sanitized snapshot locally.
                </p>
              </div>
            </div>
          )}

          {/* Header Metadata & Title */}
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center gap-2 text-[11px]">
              <span className="rounded-full border border-stone-200/90 bg-white px-2.5 py-0.5 font-medium capitalize text-stone-600 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300">
                {kind}
              </span>
              <span
                className={`rounded-full border px-2.5 py-0.5 font-mono text-[10.5px] font-medium ${
                  ingestStatus === "ready"
                    ? "border-sky-500/25 bg-sky-500/10 text-sky-700 dark:text-sky-300"
                    : ingestStatus === "failed"
                      ? "border-rose-500/25 bg-rose-500/10 text-rose-600 dark:text-rose-300"
                      : "border-amber-500/25 bg-amber-500/10 text-amber-700 dark:text-amber-300"
                }`}
              >
                {ingestStatus}
              </span>
              {hostname && (
                <span className="truncate font-mono text-stone-500 dark:text-zinc-400">
                  {hostname}
                </span>
              )}
              <span className="ml-auto font-mono text-[10.5px] text-stone-400 dark:text-zinc-500">
                {new Date(summary.created_at).toLocaleDateString(undefined, {
                  year: "numeric",
                  month: "short",
                  day: "numeric",
                })}
              </span>
            </div>

            <h2 className="text-lg font-semibold leading-snug tracking-[-0.02em] text-stone-900 dark:text-zinc-50">
              {title}
            </h2>

            {originalUrl && (
              <a
                href={originalUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex max-w-full items-center gap-1.5 text-xs text-sky-600 transition hover:text-sky-500 hover:underline dark:text-sky-400 dark:hover:text-sky-300"
              >
                <ExternalLink className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">{originalUrl}</span>
              </a>
            )}
          </div>

          {/* Screenshot Zoom Stage */}
          {fullImageUrl && kind === "screenshot" && (
            <ImageLightbox
              src={fullImageUrl}
              alt={title}
              width={detail?.width ?? summary.width}
              height={detail?.height ?? summary.height}
              compact
            />
          )}

          {/* RapidOCR Extracted Text */}
          {ocrText && (
            <section className="overflow-hidden rounded-2xl border border-emerald-500/20 bg-emerald-500/[0.04] dark:bg-emerald-500/[0.05]">
              <div className="flex items-center justify-between border-b border-emerald-500/15 px-4 py-2.5">
                <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
                  <ScanText className="h-3.5 w-3.5" />
                  RapidOCR Text
                </span>
                <CopyOcrButton text={ocrText} />
              </div>
              <pre className="max-h-60 overflow-auto whitespace-pre-wrap px-4 py-3 font-mono text-[12px] leading-relaxed text-stone-800 dark:text-zinc-200">
                {ocrText}
              </pre>
            </section>
          )}

          {/* Clean Markdown / Archived Excerpt */}
          {loading ? (
            <div className="flex items-center gap-2 rounded-2xl border border-stone-200/80 bg-white/80 px-4 py-6 text-xs text-stone-500 dark:border-white/[0.06] dark:bg-white/[0.02] dark:text-zinc-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-500" />
              Loading archived content...
            </div>
          ) : markdownText ? (
            <section className="overflow-hidden rounded-2xl border border-stone-200/85 bg-white/95 dark:border-white/[0.07] dark:bg-[#13151D]">
              <div className="flex items-center justify-between border-b border-stone-100 px-4 py-2.5 text-[11px] dark:border-white/[0.06]">
                <span className="inline-flex items-center gap-1.5 font-medium text-stone-600 dark:text-zinc-300">
                  <FileText className="h-3.5 w-3.5 text-sky-500" />
                  Archived Excerpt
                </span>
                <Link
                  href={`/items/${summary.id}`}
                  className="font-medium text-sky-600 hover:underline dark:text-sky-400"
                >
                  Syntax-highlighted Reader →
                </Link>
              </div>
              <div className="max-h-[38vh] overflow-y-auto px-4 py-3.5">
                <p className="whitespace-pre-wrap text-[13px] leading-[1.75] text-stone-700 dark:text-zinc-300">
                  {markdownText.slice(0, 2600)}
                  {markdownText.length > 2600 ? "\n\n…" : ""}
                </p>
              </div>
            </section>
          ) : null}
        </div>

        {/* Bottom Action Footer */}
        <div className="flex shrink-0 items-center justify-between gap-2 border-t border-stone-200/75 bg-white/70 px-5 py-3 dark:border-white/[0.07] dark:bg-white/[0.02]">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={handleCopyLinkOrText}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white px-3 text-xs font-medium text-stone-700 transition hover:border-stone-300 hover:text-stone-950 dark:border-white/[0.09] dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:bg-white/[0.08]"
            >
              {copiedUrl ? (
                <>
                  <Check className="h-3.5 w-3.5 text-emerald-500" />
                  Copied
                </>
              ) : (
                <>
                  <Copy className="h-3.5 w-3.5" />
                  {originalUrl ? "Copy URL" : "Copy Text"}
                </>
              )}
            </button>

            {ingestStatus === "failed" && (
              <button
                type="button"
                disabled={busyAction}
                onClick={handleRetry}
                className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-amber-500/25 bg-amber-500/10 px-3 text-xs font-medium text-amber-700 transition hover:bg-amber-500/15 dark:text-amber-300"
              >
                <RefreshCw className={`h-3.5 w-3.5 ${busyAction ? "animate-spin" : ""}`} />
                Retry
              </button>
            )}
          </div>

          {canDelete && (
            <button
              type="button"
              disabled={busyAction}
              onClick={handleDelete}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-rose-500/25 bg-rose-500/[0.08] px-3 text-xs font-medium text-rose-600 transition hover:bg-rose-500/15 disabled:opacity-50 dark:text-rose-400"
            >
              <Trash2 className="h-3.5 w-3.5" />
              Delete
            </button>
          )}
        </div>
      </aside>
    </div>
  );
}
