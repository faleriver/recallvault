import { AlertTriangle, ArrowLeft, ArrowUpRight, ExternalLink, ScanText } from "lucide-react";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import type { ItemDetail } from "@/lib/api-client";
import { CopyOcrButton } from "@/components/CopyOcrButton";
import { ItemActions } from "@/components/ItemActions";
import { ThemeToggle } from "@/components/ThemeToggle";
import {
  getGoInternalUrl,
  goInternalFetch,
  resolveServerAuth,
} from "@/lib/server/go-client";
import { renderSanitizedMarkdownWithShiki } from "@/lib/server/markdown";

export const dynamic = "force-dynamic";

function extractHostname(rawUrl?: string | null): string | null {
  if (!rawUrl) return null;
  try {
    return new URL(rawUrl).hostname.replace(/^www\./i, "");
  } catch {
    return null;
  }
}

export default async function ItemReaderPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const auth = await resolveServerAuth();
  if (!auth) {
    redirect("/login");
  }

  const { id } = await params;
  const goPath = `/api/v1/items/${encodeURIComponent(id)}`;
  const res = auth.userId
    ? await goInternalFetch(goPath, {}, auth.userId)
    : await fetch(`${getGoInternalUrl()}${goPath}`, { cache: "no-store" });

  if (res.status === 404) {
    notFound();
  }
  if (!res.ok) {
    throw new Error(`Failed to load item ${id} (${res.status})`);
  }

  const detail = (await res.json()) as ItemDetail;
  // Strictly server-side Shiki highlighting & HTML sanitization (0 KB client Shiki JS!)
  const highlightedHtml = await renderSanitizedMarkdownWithShiki(detail.clean_markdown || "");
  const canDelete = !(auth.isDemo && detail.source_channel === "demo");
  const hostname = extractHostname(detail.original_url);
  const fullImageUrl = detail.storage_url || detail.thumb_url || "";

  return (
    <div className="rv-canvas-bg min-h-screen">
      {/* Sticky Minimal Glass Top Bar */}
      <header className="sticky top-0 z-20 border-b border-stone-200/75 bg-white/75 backdrop-blur-xl dark:border-white/[0.06] dark:bg-[#08090C]/75">
        <div className="mx-auto flex h-14 max-w-4xl items-center justify-between gap-4 px-5">
          <div className="flex min-w-0 items-center gap-3">
            <Link
              href="/"
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white px-2.5 text-xs font-medium text-stone-600 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/[0.15] dark:hover:text-zinc-100"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              Vault
            </Link>
            {hostname && (
              <span className="hidden truncate font-mono text-[11px] text-stone-400 sm:inline dark:text-zinc-500">
                {hostname}
              </span>
            )}
          </div>

          <div className="flex items-center gap-2">
            <ItemActions
              itemId={detail.id}
              canDelete={canDelete}
              showRetry={detail.ingest_status === "failed"}
            />
            <ThemeToggle />
          </div>
        </div>
      </header>

      <article className="mx-auto max-w-3xl space-y-7 px-5 py-10">
        {/* Anti-Rot 404 Preservation Callout */}
        {detail.link_status === "dead_404" && (
          <div className="flex items-start gap-3 rounded-2xl border border-rose-500/25 bg-rose-500/[0.07] px-4 py-3.5 text-xs text-rose-700 dark:text-rose-300">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-rose-500" />
            <div>
              <p className="font-semibold">Original Link Returned 404 · Anti-Rot Copy Preserved</p>
              <p className="mt-0.5 text-rose-600/80 dark:text-rose-300/75">
                RecallVault verified the origin URL is no longer reachable and safely retains your local sanitized snapshot below.
              </p>
            </div>
          </div>
        )}

        {/* Editorial Title & Metadata */}
        <header className="space-y-4">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="rounded-full border border-stone-200/90 bg-white px-2.5 py-0.5 text-[11px] font-medium capitalize text-stone-600 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300">
              {detail.kind}
            </span>
            <span className="rounded-full border border-sky-500/25 bg-sky-500/10 px-2.5 py-0.5 font-mono text-[10.5px] font-medium text-sky-700 dark:text-sky-300">
              {detail.ingest_status}
            </span>
            <span className="ml-auto font-mono text-[11px] text-stone-400 dark:text-zinc-500">
              {new Date(detail.created_at).toLocaleString()}
            </span>
          </div>

          <h1 className="text-2xl font-semibold leading-tight tracking-[-0.025em] text-stone-900 sm:text-[28px] dark:text-zinc-50">
            {detail.title}
          </h1>

          {detail.original_url && (
            <a
              href={detail.original_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex max-w-full items-center gap-1.5 text-xs text-sky-600 transition hover:text-sky-500 hover:underline dark:text-sky-400 dark:hover:text-sky-300"
            >
              <ExternalLink className="h-3.5 w-3.5 shrink-0" />
              <span className="truncate">{detail.original_url}</span>
            </a>
          )}
        </header>

        {/* Direct Go Signed Screenshot Gallery Stage */}
        {fullImageUrl && detail.kind === "screenshot" && (
          <figure className="overflow-hidden rounded-2xl border border-stone-200/90 bg-zinc-950 shadow-xl dark:border-white/[0.08]">
            <div className="flex items-center justify-between border-b border-white/[0.07] bg-white/[0.02] px-4 py-2 text-[11px] text-zinc-400">
              <span className="font-mono">
                {detail.width && detail.height ? `${detail.width} × ${detail.height}` : "Original Asset"}
              </span>
              <a
                href={fullImageUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 text-zinc-300 transition hover:text-white"
              >
                Open full-res
                <ArrowUpRight className="h-3 w-3" />
              </a>
            </div>
            <div className="p-3 sm:p-5">
              <img
                src={fullImageUrl}
                alt={detail.title}
                className="mx-auto max-h-[70vh] w-auto rounded-lg object-contain"
              />
            </div>
          </figure>
        )}

        {/* RapidOCR Extracted Text Card */}
        {detail.ocr_text && (
          <section className="overflow-hidden rounded-2xl border border-emerald-500/20 bg-emerald-500/[0.04] dark:bg-emerald-500/[0.05]">
            <div className="flex items-center justify-between border-b border-emerald-500/15 px-5 py-3">
              <div className="flex items-center gap-2 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
                <ScanText className="h-4 w-4" />
                RapidOCR Extracted Text
              </div>
              <CopyOcrButton text={detail.ocr_text} />
            </div>
            <pre className="overflow-x-auto whitespace-pre-wrap px-5 py-4 font-mono text-[12.5px] leading-relaxed text-stone-800 dark:text-zinc-200">
              {detail.ocr_text}
            </pre>
          </section>
        )}

        {/* RSC Sanitized Reader with Server-Only Shiki Highlighting */}
        {highlightedHtml && (
          <section className="rounded-2xl border border-stone-200/90 bg-white px-6 py-7 shadow-[0_2px_16px_-6px_rgba(28,25,23,0.06)] sm:px-9 sm:py-9 dark:border-white/[0.07] dark:bg-[#111218] dark:shadow-none">
            <div className="mb-6 flex items-center justify-between border-b border-stone-100 pb-3 text-[11px] text-stone-400 dark:border-white/[0.06] dark:text-zinc-500">
              <span className="font-medium">Archived Sanitized Reader</span>
              <span className="font-mono text-[10.5px]">RSC · 0 KB Client Shiki</span>
            </div>
            <div
              className="space-y-4"
              dangerouslySetInnerHTML={{ __html: highlightedHtml }}
            />
          </section>
        )}
      </article>
    </div>
  );
}
