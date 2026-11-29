import { AlertCircle, ArrowLeft, Share2 } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import type { PublicCollectionDetail } from "@/lib/api-client";
import { BrandMark } from "@/components/BrandMark";
import { ThemeToggle } from "@/components/ThemeToggle";
import { getGoInternalUrl } from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

async function loadPublicCollection(slug: string): Promise<PublicCollectionDetail | null> {
  try {
    const res = await fetch(
      `${getGoInternalUrl()}/api/v1/public/collections/${encodeURIComponent(slug)}`,
      { cache: "no-store" },
    );
    if (!res.ok) return null;
    return (await res.json()) as PublicCollectionDetail;
  } catch {
    return null;
  }
}

export async function generateMetadata({
  params,
}: {
  params: Promise<{ slug: string }>;
}): Promise<Metadata> {
  const { slug } = await params;
  const col = await loadPublicCollection(slug);
  const title = col ? `${col.title} — RecallVault` : "Shared Collection — RecallVault";
  const description =
    col?.description || "Curated local-first fragment collection shared via RecallVault.";
  return {
    title,
    description,
    openGraph: {
      title,
      description,
      images: [
        {
          url: `/api/og?slug=${encodeURIComponent(slug)}`,
          width: 1200,
          height: 630,
          alt: title,
        },
      ],
    },
  };
}

export default async function PublicSharePage({
  params,
}: {
  params: Promise<{ slug: string }>;
}) {
  const { slug } = await params;
  const col = await loadPublicCollection(slug);
  if (!col) {
    notFound();
  }

  return (
    <div className="rv-canvas-bg min-h-screen">
      <header className="sticky top-0 z-20 border-b border-stone-200/75 bg-white/75 backdrop-blur-xl dark:border-white/[0.06] dark:bg-[#08090C]/75">
        <div className="mx-auto flex h-14 max-w-6xl items-center justify-between px-5">
          <Link
            href="/"
            className="inline-flex items-center gap-2.5 text-sm font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100"
          >
            <BrandMark size={24} />
            <span className="inline-flex items-center gap-1.5">
              <ArrowLeft className="h-3.5 w-3.5 text-stone-400 dark:text-zinc-500" />
              RecallVault
            </span>
          </Link>
          <div className="flex items-center gap-2">
            <a
              href={`/api/og?slug=${encodeURIComponent(slug)}`}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-sky-500/30 bg-sky-500/10 px-3 text-xs font-medium text-sky-700 transition hover:bg-sky-500/20 dark:text-sky-300"
            >
              <Share2 className="h-3.5 w-3.5" />
              OG Share Card (PNG)
            </a>
            <ThemeToggle />
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-6xl space-y-8 px-5 py-10">
        <section className="rv-dot-grid rounded-3xl border border-stone-200/90 bg-white/90 p-7 shadow-sm sm:p-9 dark:border-white/[0.08] dark:bg-[#111218]/90">
          <p className="font-mono text-[11px] font-medium uppercase tracking-[0.12em] text-sky-600 dark:text-sky-400">
            Shared Knowledge Collection · {col.item_count} Fragments
          </p>
          <h1 className="mt-2.5 text-2xl font-semibold tracking-[-0.025em] text-stone-900 sm:text-3xl dark:text-zinc-50">
            {col.title}
          </h1>
          {col.description && (
            <p className="mt-3 max-w-2xl text-sm leading-relaxed text-stone-600 dark:text-zinc-400">
              {col.description}
            </p>
          )}
        </section>

        <div className="columns-1 gap-4 space-y-4 sm:columns-2 lg:columns-3">
          {col.items.map((item) => (
            <div
              key={item.id}
              className="break-inside-avoid overflow-hidden rounded-2xl border border-stone-200/90 bg-white shadow-[0_1px_2px_rgba(28,25,23,0.04)] dark:border-white/[0.07] dark:bg-[#111218]"
            >
              {item.thumb_url && (
                <img
                  src={item.thumb_url}
                  alt={item.title}
                  className="max-h-60 w-full border-b border-stone-100 object-cover dark:border-white/[0.06]"
                />
              )}
              <div className="p-4">
                <h2 className="line-clamp-2 text-[14px] font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">
                  {item.title}
                </h2>
                {(item.summary_snippet || item.ocr_text_preview) && (
                  <p className="mt-2 line-clamp-3 text-xs leading-relaxed text-stone-500 dark:text-zinc-400">
                    {item.summary_snippet || item.ocr_text_preview}
                  </p>
                )}
                <div className="mt-3 flex items-center justify-between border-t border-stone-100 pt-2.5 text-[11px] text-stone-400 dark:border-white/[0.05] dark:text-zinc-500">
                  <span className="capitalize">{item.kind}</span>
                  {item.link_status === "dead_404" && (
                    <span className="inline-flex items-center gap-1 text-rose-500">
                      <AlertCircle className="h-3 w-3" />
                      404 Archived
                    </span>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      </main>
    </div>
  );
}
