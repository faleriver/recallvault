import { AlertCircle, ArrowLeft, Share2 } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import type { PublicCollectionDetail } from "@/lib/api-client";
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
    <div className="min-h-screen bg-zinc-50 dark:bg-[#0A0B0E]">
      <header className="border-b border-zinc-200 bg-white/80 backdrop-blur dark:border-zinc-800/80 dark:bg-[#0E1015]/80">
        <div className="mx-auto flex h-14 max-w-5xl items-center justify-between px-4">
          <Link
            href="/"
            className="inline-flex items-center gap-2 text-sm font-semibold text-zinc-900 dark:text-zinc-100"
          >
            <ArrowLeft className="h-4 w-4 text-zinc-400" />
            RecallVault Public Collection
          </Link>
          <div className="flex items-center gap-2">
            <a
              href={`/api/og?slug=${encodeURIComponent(slug)}`}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex h-8 items-center gap-1.5 rounded-md border border-indigo-500/40 bg-indigo-500/10 px-3 text-xs font-medium text-indigo-600 hover:bg-indigo-500/20 dark:text-indigo-300"
            >
              <Share2 className="h-3.5 w-3.5" />
              View OG Share Card (PNG)
            </a>
            <ThemeToggle />
          </div>
        </div>
      </header>

      <main className="mx-auto max-w-5xl space-y-6 px-4 py-8">
        <div className="rounded-2xl border border-zinc-200 bg-white p-6 dark:border-zinc-800 dark:bg-[#111318]">
          <p className="text-xs font-medium uppercase tracking-wider text-indigo-500">
            Shared Knowledge Collection · {col.item_count} Fragments
          </p>
          <h1 className="mt-2 text-2xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-50">
            {col.title}
          </h1>
          {col.description && (
            <p className="mt-2 text-sm leading-relaxed text-zinc-600 dark:text-zinc-400">
              {col.description}
            </p>
          )}
        </div>

        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {col.items.map((item) => (
            <div
              key={item.id}
              className="flex flex-col overflow-hidden rounded-xl border border-zinc-200 bg-white dark:border-zinc-800 dark:bg-[#111318]"
            >
              {item.thumb_url && (
                <img
                  src={item.thumb_url}
                  alt={item.title}
                  className="h-44 w-full border-b border-zinc-100 object-cover dark:border-zinc-800"
                />
              )}
              <div className="flex flex-1 flex-col p-4">
                <h2 className="line-clamp-2 text-sm font-semibold text-zinc-900 dark:text-zinc-100">
                  {item.title}
                </h2>
                <p className="mt-1.5 line-clamp-3 text-xs leading-relaxed text-zinc-500 dark:text-zinc-400">
                  {item.summary_snippet || item.ocr_text_preview}
                </p>
                <div className="mt-auto flex items-center justify-between pt-3 text-[11px] text-zinc-400">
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
