"use client";

import {
  AlertTriangle,
  Eye,
  FileText,
  Image as ImageIcon,
  Loader2,
  ScanText,
  Search,
  Sparkles,
  X,
} from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import type { SearchHit, SearchResponse } from "@/lib/api-client";

interface CommandSearchProps {
  open: boolean;
  onClose: () => void;
}

const SOURCE_BADGES: Record<string, { label: string; className: string }> = {
  ocr: {
    label: "OCR",
    className:
      "border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-300",
  },
  visual_semantic: {
    label: "Visual",
    className:
      "border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-300",
  },
  text_semantic: {
    label: "Text",
    className:
      "border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300",
  },
  fts: {
    label: "FTS",
    className:
      "border-zinc-400/30 bg-zinc-500/10 text-zinc-600 dark:text-zinc-300",
  },
};

export function CommandSearch({ open, onClose }: CommandSearchProps) {
  const router = useRouter();
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<SearchResponse | null>(null);
  const [activeIndex, setActiveIndex] = useState(0);

  useEffect(() => {
    if (!open) return;
    const timer = setTimeout(() => inputRef.current?.focus(), 20);
    return () => clearTimeout(timer);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const trimmed = query.trim();
    if (!trimmed) {
      setResult(null);
      setLoading(false);
      setActiveIndex(0);
      return;
    }

    const controller = new AbortController();
    const handle = setTimeout(async () => {
      setLoading(true);
      try {
        const res = await fetch(
          `/api/v1/search?q=${encodeURIComponent(trimmed)}&limit=20`,
          { signal: controller.signal, credentials: "same-origin" },
        );
        if (res.ok) {
          const data = (await res.json()) as SearchResponse;
          setResult(data);
          setActiveIndex(0);
        }
      } catch (err) {
        if ((err as Error).name !== "AbortError") {
          setResult(null);
        }
      } finally {
        setLoading(false);
      }
    }, 150);

    return () => {
      clearTimeout(handle);
      controller.abort();
    };
  }, [query, open]);

  if (!open) return null;

  const hits: SearchHit[] = result?.hits ?? [];

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      setActiveIndex((prev) => (hits.length > 0 ? (prev + 1) % hits.length : 0));
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActiveIndex((prev) =>
        hits.length > 0 ? (prev - 1 + hits.length) % hits.length : 0,
      );
    } else if (e.key === "Enter" && hits[activeIndex]) {
      e.preventDefault();
      const targetId = hits[activeIndex].item.id;
      onClose();
      router.push(`/items/${targetId}`);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/60 px-4 pt-[12vh] backdrop-blur-sm"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      onKeyDown={handleKeyDown}
    >
      <div className="w-full max-w-2xl overflow-hidden rounded-xl border border-zinc-200 bg-white shadow-2xl dark:border-zinc-800 dark:bg-[#111318]">
        {/* Search Input Bar */}
        <div className="flex items-center gap-3 border-b border-zinc-200 px-4 py-3 dark:border-zinc-800/80">
          {loading ? (
            <Loader2 className="h-4 w-4 animate-spin text-indigo-500" />
          ) : (
            <Search className="h-4 w-4 text-zinc-400" />
          )}
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search OCR text, visual semantics, or archived webpages (ZH / EN)..."
            className="flex-1 bg-transparent text-sm text-zinc-900 placeholder-zinc-400 outline-none dark:text-zinc-100 dark:placeholder-zinc-500"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery("")}
              className="rounded p-1 text-zinc-400 hover:bg-zinc-100 hover:text-zinc-700 dark:hover:bg-zinc-800 dark:hover:text-zinc-200"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="hidden rounded border border-zinc-200 px-1.5 py-0.5 font-mono text-[10px] text-zinc-400 sm:inline dark:border-zinc-700">
            ESC
          </kbd>
        </div>

        {/* Mode & Telemetry Bar */}
        {result && (
          <div className="flex items-center justify-between border-b border-zinc-100 bg-zinc-50/70 px-4 py-1.5 text-xs dark:border-zinc-800/60 dark:bg-zinc-900/40">
            <div className="flex items-center gap-2">
              {result.search_mode === "fts_degraded" || result.degraded_fts_only ? (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/30 bg-amber-500/10 px-2 py-0.5 font-medium text-amber-600 dark:text-amber-300">
                  <AlertTriangle className="h-3 w-3" />
                  FTS Degraded · Warming local ONNX models...
                </span>
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-indigo-500/30 bg-indigo-500/10 px-2 py-0.5 font-medium text-indigo-600 dark:text-indigo-300">
                  <Sparkles className="h-3 w-3" />
                  Hybrid (FTS + E5 + SigLIP 2)
                </span>
              )}
              <span className="text-zinc-500 dark:text-zinc-400">
                {hits.length} results
              </span>
            </div>
            <span className="font-mono text-[11px] text-zinc-400">
              {result.latency_ms} ms
            </span>
          </div>
        )}

        {/* Results List */}
        <div className="max-h-[58vh] overflow-y-auto p-2">
          {!query.trim() ? (
            <div className="space-y-3 px-3 py-6 text-center text-xs text-zinc-500 dark:text-zinc-400">
              <p className="font-medium text-zinc-700 dark:text-zinc-300">
                Instant Cross-Modal & OCR Search
              </p>
              <div className="flex flex-wrap justify-center gap-2">
                {[
                  "数据库连接超时",
                  "ECONNREFUSED",
                  "dark terminal error screenshot",
                  "pgvector iterative_scan",
                  "SentencePiece",
                ].map((sample) => (
                  <button
                    key={sample}
                    type="button"
                    onClick={() => setQuery(sample)}
                    className="rounded-md border border-zinc-200 bg-zinc-50 px-2.5 py-1 text-xs text-zinc-600 transition hover:border-indigo-400 hover:text-indigo-500 dark:border-zinc-800 dark:bg-zinc-900 dark:text-zinc-300 dark:hover:border-indigo-500/60"
                  >
                    {sample}
                  </button>
                ))}
              </div>
            </div>
          ) : hits.length === 0 && !loading ? (
            <div className="px-4 py-10 text-center text-xs text-zinc-500">
              No matching fragments for &ldquo;{query}&rdquo;.
            </div>
          ) : (
            <ul className="space-y-1">
              {hits.map((hit, idx) => {
                const isActive = idx === activeIndex;
                return (
                  <li key={hit.item.id}>
                    <button
                      type="button"
                      onMouseEnter={() => setActiveIndex(idx)}
                      onClick={() => {
                        onClose();
                        router.push(`/items/${hit.item.id}`);
                      }}
                      className={`flex w-full items-start gap-3 rounded-lg px-3 py-2.5 text-left transition ${
                        isActive
                          ? "bg-indigo-500/10 ring-1 ring-indigo-500/30"
                          : "hover:bg-zinc-100/80 dark:hover:bg-zinc-800/50"
                      }`}
                    >
                      {hit.item.thumb_url ? (
                        <img
                          src={hit.item.thumb_url}
                          alt=""
                          className="h-12 w-16 shrink-0 rounded-md border border-zinc-200 object-cover dark:border-zinc-800"
                        />
                      ) : (
                        <div className="flex h-12 w-16 shrink-0 items-center justify-center rounded-md border border-zinc-200 bg-zinc-100 text-zinc-400 dark:border-zinc-800 dark:bg-zinc-900">
                          {hit.item.kind === "screenshot" ? (
                            <ImageIcon className="h-4 w-4" />
                          ) : (
                            <FileText className="h-4 w-4" />
                          )}
                        </div>
                      )}

                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-sm font-medium text-zinc-900 dark:text-zinc-100">
                            {hit.item.title}
                          </span>
                          <span className="shrink-0 font-mono text-[10px] text-zinc-400">
                            RRF {hit.score.toFixed(4)}
                          </span>
                        </div>
                        <p className="mt-0.5 line-clamp-1 text-xs text-zinc-500 dark:text-zinc-400">
                          {hit.highlight_snippet || hit.item.summary_snippet || hit.item.original_url}
                        </p>
                        <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                          {hit.matched_sources.map((src) => {
                            const meta = SOURCE_BADGES[src] || {
                              label: src,
                              className: "border-zinc-700 bg-zinc-800 text-zinc-300",
                            };
                            return (
                              <span
                                key={src}
                                className={`inline-flex items-center gap-1 rounded border px-1.5 py-0.5 text-[10px] font-medium ${meta.className}`}
                              >
                                {src === "ocr" && <ScanText className="h-2.5 w-2.5" />}
                                {src === "visual_semantic" && <Eye className="h-2.5 w-2.5" />}
                                {meta.label}
                              </span>
                            );
                          })}
                          {hit.item.link_status === "dead_404" && (
                            <span className="rounded border border-rose-500/30 bg-rose-500/10 px-1.5 py-0.5 text-[10px] font-medium text-rose-500">
                              404 Archived
                            </span>
                          )}
                        </div>
                      </div>
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        {/* Footer Hints */}
        <div className="flex items-center justify-between border-t border-zinc-100 px-4 py-2 text-[11px] text-zinc-400 dark:border-zinc-800/80">
          <div className="flex items-center gap-3">
            <span>↑↓ Navigate</span>
            <span>↵ Open Reader</span>
          </div>
          <span>RRF k=60 · Local ONNX</span>
        </div>
      </div>
    </div>
  );
}
