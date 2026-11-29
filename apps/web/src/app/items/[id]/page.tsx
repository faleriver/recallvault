import { AlertTriangle, ArrowLeft, ExternalLink, ScanText } from "lucide-react";
import Link from "next/link";
import { notFound, redirect } from "next/navigation";
import type { ItemDetail } from "@/lib/api-client";
import { ItemActions } from "@/components/ItemActions";
import { ThemeToggle } from "@/components/ThemeToggle";
import {
  getGoInternalUrl,
  goInternalFetch,
  resolveServerAuth,
} from "@/lib/server/go-client";
import { renderSanitizedMarkdownWithShiki } from "@/lib/server/markdown";

export const dynamic = "force-dynamic";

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

  return (
    <div className="min-h-screen bg-zinc-50 dark:bg-[#0A0B0E]">
      <header className="sticky top-0 z-20 border-b border-zinc-200 bg-white/80 backdrop-blur dark:border-zinc-800/80 dark:bg-[#0E1015]/80">
        <div className="mx-auto flex h-14 max-w-4xl items-center justify-between gap-4 px-4">
          <Link
            href="/"
            className="inline-flex items-center gap-1.5 rounded-md border border-zinc-200 px-2.5 py-1 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-800"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            Vault
          </Link>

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

      <article className="mx-auto max-w-4xl space-y-6 px-4 py-8">
        {/* Title & Metadata Header */}
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="rounded border border-zinc-200 bg-zinc-100 px-2 py-0.5 font-medium capitalize text-zinc-700 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300">
              {detail.kind}
            </span>
            <span className="rounded border border-indigo-500/30 bg-indigo-500/10 px-2 py-0.5 font-mono text-[11px] text-indigo-600 dark:text-indigo-300">
              {detail.ingest_status}
            </span>
            {detail.link_status === "dead_404" && (
              <span className="inline-flex items-center gap-1 rounded border border-rose-500/30 bg-rose-500/10 px-2 py-0.5 font-medium text-rose-500">
                <AlertTriangle className="h-3 w-3" />
                Original Link 404 · Anti-Rot Copy Preserved
              </span>
            )}
            <span className="ml-auto font-mono text-[11px] text-zinc-400">
              {new Date(detail.created_at).toLocaleString()}
            </span>
          </div>

          <h1 className="text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-50">
            {detail.title}
          </h1>

          {detail.original_url && (
            <a
              href={detail.original_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1.5 text-xs text-indigo-500 hover:underline"
            >
              <ExternalLink className="h-3.5 w-3.5" />
              {detail.original_url}
            </a>
          )}
        </div>

        {/* Direct Go Signed Image Viewer (0 bytes proxied through Next.js) */}
        {(detail.storage_url || detail.thumb_url) && detail.kind === "screenshot" && (
          <div className="overflow-hidden rounded-xl border border-zinc-200 bg-zinc-950 dark:border-zinc-800">
            <img
              src={detail.storage_url || detail.thumb_url || ""}
              alt={detail.title}
              className="mx-auto max-h-[70vh] w-auto object-contain"
            />
          </div>
        )}

        {/* RapidOCR Extracted Text */}
        {detail.ocr_text && (
          <section className="rounded-xl border border-emerald-500/25 bg-emerald-500/5 p-5">
            <div className="mb-2 flex items-center gap-2 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              <ScanText className="h-4 w-4" />
              RapidOCR Extracted Text (Indexed for Bilingual FTS & E5-Small)
            </div>
            <pre className="overflow-x-auto whitespace-pre-wrap font-mono text-xs leading-relaxed text-zinc-800 dark:text-zinc-200">
              {detail.ocr_text}
            </pre>
          </section>
        )}

        {/* RSC Sanitized Reader with Server-Only Shiki Highlighting */}
        {highlightedHtml && (
          <section className="rounded-xl border border-zinc-200 bg-white p-6 dark:border-zinc-800 dark:bg-[#111318]">
            <div className="mb-4 flex items-center justify-between border-b border-zinc-200 pb-2 text-[11px] text-zinc-400 dark:border-zinc-800">
              <span>Archived Sanitized Reader</span>
              <span className="font-mono">RSC · 0 KB Client Shiki Bundle</span>
            </div>
            <div
              className="space-y-3 text-sm"
              dangerouslySetInnerHTML={{ __html: highlightedHtml }}
            />
          </section>
        )}
      </article>
    </div>
  );
}
