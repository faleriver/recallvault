"use client";

import {
  AlertTriangle,
  Clock,
  CornerDownLeft,
  Eye,
  FileText,
  Image as ImageIcon,
  Loader2,
  ScanText,
  Search,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import type { SearchHit, SearchResponse } from "@/lib/api-client";

interface CommandSearchProps {
  open: boolean;
  onClose: () => void;
}

const RECENT_STORAGE_KEY = "rv_recent_searches";
const MAX_RECENT = 6;

const SOURCE_BADGES: Record<string, { label: string; className: string }> = {
  ocr: {
    label: "OCR",
    className:
      "border-emerald-500/25 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300",
  },
  visual_semantic: {
    label: "Visual",
    className:
      "border-amber-500/25 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  },
  text_semantic: {
    label: "Semantic",
    className:
      "border-sky-500/25 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  },
  fts: {
    label: "FTS",
    className:
      "border-stone-300/80 bg-stone-100 text-stone-600 dark:border-white/[0.1] dark:bg-white/[0.05] dark:text-zinc-300",
  },
};

const SAMPLE_QUERIES = [
  "数据库连接超时",
  "ECONNREFUSED",
  "dark terminal error screenshot",
  "pgvector iterative_scan",
  "SentencePiece",
  "HDBSCAN",
];

function loadRecentQueries(): string[] {
  try {
    const raw = window.localStorage.getItem(RECENT_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((x): x is string => typeof x === "string").slice(0, MAX_RECENT);
  } catch {
    return [];
  }
}

function saveRecentQuery(q: string): string[] {
  const clean = q.trim();
  if (!clean) return loadRecentQueries();
  const next = [clean, ...loadRecentQueries().filter((x) => x !== clean)].slice(0, MAX_RECENT);
  try {
    window.localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage errors
  }
  return next;
}

export function CommandSearch({ open, onClose }: CommandSearchProps) {
  const router = useRouter();
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<SearchResponse | null>(null);
  const [activeIndex, setActiveIndex] = useState(0);
  const [recentQueries, setRecentQueries] = useState<string[]>([]);

  useEffect(() => {
    if (!open) return;
    setRecentQueries(loadRecentQueries());
    const timer = setTimeout(() => inputRef.current?.focus(), 20);
    const onGlobalKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onGlobalKey);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("keydown", onGlobalKey);
    };
  }, [open, onClose]);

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
    }, 140);

    return () => {
      clearTimeout(handle);
      controller.abort();
    };
  }, [query, open]);

  if (!open) return null;

  const hits: SearchHit[] = result?.hits ?? [];

  const openHit = (itemId: string) => {
    if (query.trim()) {
      setRecentQueries(saveRecentQuery(query));
    }
    onClose();
    router.push(`/items/${itemId}`);
  };

  const clearRecent = () => {
    setRecentQueries([]);
    try {
      window.localStorage.removeItem(RECENT_STORAGE_KEY);
    } catch {
      // Ignore storage errors
    }
  };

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
      openHit(hits[activeIndex].item.id);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/55 px-4 pt-[11vh] backdrop-blur-md"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      onKeyDown={handleKeyDown}
    >
      <div className="rv-modal-in w-full max-w-2xl overflow-hidden rounded-2xl border border-stone-200/90 bg-white/95 shadow-[0_32px_80px_-20px_rgba(0,0,0,0.45)] backdrop-blur-2xl dark:border-white/[0.1] dark:bg-[#111218]/95">
        {/* Search Input Bar */}
        <div className="flex items-center gap-3.5 border-b border-stone-200/80 px-5 py-4 dark:border-white/[0.07]">
          {loading ? (
            <Loader2 className="h-[18px] w-[18px] shrink-0 animate-spin text-sky-500" />
          ) : (
            <Search className="h-[18px] w-[18px] shrink-0 text-stone-400 dark:text-zinc-500" />
          )}
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search screenshot OCR, visual concepts, or archived webpages (ZH / EN)..."
            className="flex-1 bg-transparent text-[15px] text-stone-900 placeholder-stone-400 outline-none dark:text-zinc-100 dark:placeholder-zinc-500"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery("")}
              className="rounded-md p-1 text-stone-400 transition hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-white/[0.07] dark:hover:text-zinc-200"
            >
              <X className="h-4 w-4" />
            </button>
          )}
          <kbd className="hidden rounded-md border border-stone-200 bg-stone-50 px-1.5 py-0.5 font-mono text-[10px] text-stone-400 sm:inline dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-zinc-500">
            ESC
          </kbd>
        </div>

        {/* Mode & Telemetry Ribbon */}
        {result && (
          <div className="flex items-center justify-between border-b border-stone-100 bg-stone-50/70 px-5 py-2 text-xs dark:border-white/[0.05] dark:bg-white/[0.02]">
            <div className="flex items-center gap-2.5">
              {result.search_mode === "fts_degraded" || result.degraded_fts_only ? (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/25 bg-amber-500/10 px-2.5 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
                  <AlertTriangle className="h-3 w-3" />
                  FTS Degraded · Warming local ONNX models...
                </span>
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-sky-500/25 bg-sky-500/10 px-2.5 py-0.5 text-[11px] font-medium text-sky-700 dark:text-sky-300">
                  <Sparkles className="h-3 w-3" />
                  Hybrid · FTS + E5 + SigLIP 2
                </span>
              )}
              <span className="text-[11px] text-stone-500 dark:text-zinc-400">
                {hits.length} matches
              </span>
            </div>
            <span className="font-mono text-[11px] text-stone-400 dark:text-zinc-500">
              {result.latency_ms} ms
            </span>
          </div>
        )}

        {/* Results Body */}
        <div className="max-h-[56vh] overflow-y-auto p-2.5">
          {!query.trim() ? (
            <div className="space-y-5 px-4 py-6">
              {/* Recent Searches (Linkwarden / Raycast style) */}
              {recentQueries.length > 0 && (
                <div>
                  <div className="mb-2 flex items-center justify-between">
                    <span className="inline-flex items-center gap-1.5 text-[10.5px] font-semibold uppercase tracking-[0.07em] text-stone-400 dark:text-zinc-500">
                      <Clock className="h-3 w-3" />
                      Recent Searches
                    </span>
                    <button
                      type="button"
                      onClick={clearRecent}
                      className="inline-flex items-center gap-1 text-[10.5px] text-stone-400 transition hover:text-rose-500 dark:text-zinc-500 dark:hover:text-rose-400"
                    >
                      <Trash2 className="h-2.5 w-2.5" />
                      Clear
                    </button>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {recentQueries.map((recent) => (
                      <button
                        key={recent}
                        type="button"
                        onClick={() => setQuery(recent)}
                        className="inline-flex items-center gap-1.5 rounded-full border border-stone-200/90 bg-white px-3 py-1 text-xs text-stone-700 transition hover:border-sky-400/60 hover:bg-sky-500/[0.06] hover:text-sky-700 dark:border-white/[0.09] dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:border-sky-400/40 dark:hover:text-sky-300"
                      >
                        <Clock className="h-3 w-3 opacity-50" />
                        {recent}
                      </button>
                    ))}
                  </div>
                </div>
              )}

              <div className="text-center">
                <p className="text-xs font-medium text-stone-600 dark:text-zinc-300">
                  Instant Bilingual OCR &amp; Cross-Modal Semantic Search
                </p>
                <p className="mt-1 text-[11px] text-stone-400 dark:text-zinc-500">
                  Try a query in English or Chinese — fused locally with RRF (k=60)
                </p>
                <div className="mt-4 flex flex-wrap justify-center gap-2">
                  {SAMPLE_QUERIES.map((sample) => (
                    <button
                      key={sample}
                      type="button"
                      onClick={() => setQuery(sample)}
                      className="rounded-full border border-stone-200/90 bg-stone-50/80 px-3 py-1 text-xs text-stone-600 transition hover:border-sky-400/60 hover:bg-sky-500/[0.06] hover:text-sky-700 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-sky-400/40 dark:hover:text-sky-300"
                    >
                      {sample}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          ) : hits.length === 0 && !loading ? (
            <div className="px-4 py-12 text-center text-xs text-stone-500 dark:text-zinc-400">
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
                      onClick={() => openHit(hit.item.id)}
                      className={`flex w-full items-start gap-3.5 rounded-xl px-3.5 py-3 text-left transition ${
                        isActive
                          ? "bg-sky-500/[0.09] ring-1 ring-sky-500/25 dark:bg-sky-400/[0.09] dark:ring-sky-400/25"
                          : "hover:bg-stone-100/80 dark:hover:bg-white/[0.04]"
                      }`}
                    >
                      {hit.item.thumb_url ? (
                        <img
                          src={hit.item.thumb_url}
                          alt=""
                          className="h-13 w-[72px] shrink-0 rounded-lg border border-stone-200/80 object-cover dark:border-white/[0.08]"
                        />
                      ) : (
                        <div className="flex h-13 w-[72px] shrink-0 items-center justify-center rounded-lg border border-stone-200/80 bg-stone-100/70 text-stone-400 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-500">
                          {hit.item.kind === "screenshot" ? (
                            <ImageIcon className="h-4 w-4" />
                          ) : (
                            <FileText className="h-4 w-4" />
                          )}
                        </div>
                      )}

                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-[13.5px] font-semibold tracking-[-0.01em] text-stone-900 dark:text-zinc-100">
                            {hit.item.title}
                          </span>
                          <span className="shrink-0 font-mono text-[10px] text-stone-400 dark:text-zinc-500">
                            {hit.score.toFixed(4)}
                          </span>
                        </div>
                        <p className="mt-0.5 line-clamp-1 text-xs text-stone-500 dark:text-zinc-400">
                          {hit.highlight_snippet ||
                            hit.item.summary_snippet ||
                            hit.item.original_url}
                        </p>
                        <div className="mt-2 flex flex-wrap items-center gap-1.5">
                          {hit.matched_sources.map((src) => {
                            const meta = SOURCE_BADGES[src] || {
                              label: src,
                              className:
                                "border-zinc-700 bg-zinc-800 text-zinc-300",
                            };
                            return (
                              <span
                                key={src}
                                className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[10px] font-medium ${meta.className}`}
                              >
                                {src === "ocr" && <ScanText className="h-2.5 w-2.5" />}
                                {src === "visual_semantic" && (
                                  <Eye className="h-2.5 w-2.5" />
                                )}
                                {meta.label}
                              </span>
                            );
                          })}
                          {hit.item.link_status === "dead_404" && (
                            <span className="rounded-full border border-rose-500/25 bg-rose-500/10 px-2 py-0.5 text-[10px] font-medium text-rose-600 dark:text-rose-400">
                              404 Archived
                            </span>
                          )}
                        </div>
                      </div>

                      {isActive && (
                        <CornerDownLeft className="mt-1 h-3.5 w-3.5 shrink-0 text-sky-500" />
                      )}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        {/* Footer Hints */}
        <div className="flex items-center justify-between border-t border-stone-100 bg-stone-50/50 px-5 py-2.5 text-[11px] text-stone-400 dark:border-white/[0.06] dark:bg-white/[0.015] dark:text-zinc-500">
          <div className="flex items-center gap-4">
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-stone-200 px-1 font-mono text-[10px] dark:border-white/[0.1]">
                ↑↓
              </kbd>
              Navigate
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded border border-stone-200 px-1 font-mono text-[10px] dark:border-white/[0.1]">
                ↵
              </kbd>
              Open Reader
            </span>
          </div>
          <span className="font-mono text-[10.5px]">Local ONNX · Zero Cloud</span>
        </div>
      </div>
    </div>
  );
}
