"use client";

import { ArrowLeft, Clock, RotateCcw, Type } from "lucide-react";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { ItemActions } from "./ItemActions";
import { ThemeToggle } from "./ThemeToggle";

type ReaderFont = "sans" | "serif" | "mono";
type ReaderSize = "sm" | "md" | "lg" | "xl";
type ReaderWidth = "narrow" | "comfort" | "wide";

interface ReaderPrefs {
  font: ReaderFont;
  size: ReaderSize;
  width: ReaderWidth;
}

const DEFAULT_PREFS: ReaderPrefs = {
  font: "sans",
  size: "md",
  width: "comfort",
};

const STORAGE_KEY = "rv_reader_prefs";

const WIDTH_CLASS: Record<ReaderWidth, string> = {
  narrow: "max-w-2xl",
  comfort: "max-w-3xl",
  wide: "max-w-4xl",
};

interface ReaderChromeProps {
  itemId: string;
  hostname: string | null;
  readingMinutes: number | null;
  canDelete: boolean;
  showRetry: boolean;
  children: React.ReactNode;
}

/**
 * Omnivore / Linkwarden-inspired distraction-free editorial reader chrome.
 * Wraps server-rendered Shiki RSC `children` so 0 KB of Shiki JS ships to the browser,
 * while providing a live scroll progress bar and persistent `Aa` typography customization.
 */
export function ReaderChrome({
  itemId,
  hostname,
  readingMinutes,
  canDelete,
  showRetry,
  children,
}: ReaderChromeProps) {
  const [prefs, setPrefs] = useState<ReaderPrefs>(DEFAULT_PREFS);
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [progress, setProgress] = useState(0);
  const popoverRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    try {
      const raw = window.localStorage.getItem(STORAGE_KEY);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<ReaderPrefs>;
        setPrefs({
          font: parsed.font === "serif" || parsed.font === "mono" ? parsed.font : "sans",
          size:
            parsed.size === "sm" || parsed.size === "lg" || parsed.size === "xl"
              ? parsed.size
              : "md",
          width:
            parsed.width === "narrow" || parsed.width === "wide"
              ? parsed.width
              : "comfort",
        });
      }
    } catch {
      // Ignore storage errors
    }
  }, []);

  const updatePrefs = (patch: Partial<ReaderPrefs>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      try {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
      } catch {
        // Ignore storage errors
      }
      return next;
    });
  };

  useEffect(() => {
    let raf = 0;
    const onScroll = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        const doc = document.documentElement;
        const maxScroll = doc.scrollHeight - window.innerHeight;
        if (maxScroll <= 0) {
          setProgress(0);
          return;
        }
        setProgress(Math.min(100, Math.max(0, (window.scrollY / maxScroll) * 100)));
      });
    };
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll, { passive: true });
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
    };
  }, []);

  useEffect(() => {
    if (!popoverOpen) return;
    const onClickOutside = (e: MouseEvent) => {
      if (popoverRef.current && !popoverRef.current.contains(e.target as Node)) {
        setPopoverOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setPopoverOpen(false);
    };
    window.addEventListener("mousedown", onClickOutside);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onClickOutside);
      window.removeEventListener("keydown", onKey);
    };
  }, [popoverOpen]);

  return (
    <div className="rv-canvas-bg min-h-screen">
      {/* Sticky Minimal Glass Top Bar + Reading Progress Bar */}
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
            {readingMinutes !== null && readingMinutes > 0 && (
              <span className="hidden items-center gap-1 rounded-full border border-stone-200/80 bg-stone-100/75 px-2 py-0.5 text-[10.5px] font-medium text-stone-500 md:inline-flex dark:border-white/[0.07] dark:bg-white/[0.04] dark:text-zinc-400">
                <Clock className="h-2.5 w-2.5" />
                {readingMinutes} min read
              </span>
            )}
          </div>

          <div className="flex items-center gap-2">
            {/* Omnivore-Style Aa Typography Popover */}
            <div ref={popoverRef} className="relative">
              <button
                type="button"
                onClick={() => setPopoverOpen((v) => !v)}
                className={`inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition ${
                  popoverOpen
                    ? "border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300"
                    : "border-stone-200/90 bg-white text-stone-600 hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/[0.15]"
                }`}
                title="Reader typography settings"
              >
                <Type className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">Aa</span>
              </button>

              {popoverOpen && (
                <div className="rv-modal-in absolute top-10 right-0 z-30 w-68 rounded-2xl border border-stone-200/90 bg-white/98 p-4 shadow-2xl backdrop-blur-2xl dark:border-white/[0.1] dark:bg-[#13151D]/98">
                  <div className="mb-3 flex items-center justify-between">
                    <span className="text-[11px] font-semibold uppercase tracking-[0.07em] text-stone-400 dark:text-zinc-500">
                      Reader Appearance
                    </span>
                    <button
                      type="button"
                      onClick={() => updatePrefs(DEFAULT_PREFS)}
                      className="inline-flex items-center gap-1 text-[10.5px] text-stone-400 transition hover:text-stone-700 dark:text-zinc-500 dark:hover:text-zinc-200"
                    >
                      <RotateCcw className="h-2.5 w-2.5" />
                      Reset
                    </button>
                  </div>

                  {/* Typeface */}
                  <div className="space-y-1.5">
                    <span className="text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                      Typeface
                    </span>
                    <div className="grid grid-cols-3 gap-1 rounded-xl bg-stone-100/90 p-1 dark:bg-white/[0.04]">
                      {(
                        [
                          { id: "sans", label: "Sans", cls: "font-sans" },
                          { id: "serif", label: "Serif", cls: "font-serif" },
                          { id: "mono", label: "Mono", cls: "font-mono" },
                        ] as const
                      ).map((opt) => (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => updatePrefs({ font: opt.id })}
                          className={`rounded-lg py-1.5 text-xs font-medium transition ${opt.cls} ${
                            prefs.font === opt.id
                              ? "bg-white text-stone-900 shadow-xs dark:bg-white/[0.1] dark:text-white"
                              : "text-stone-500 hover:text-stone-900 dark:text-zinc-400 dark:hover:text-zinc-200"
                          }`}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>

                  {/* Font Size */}
                  <div className="mt-3.5 space-y-1.5">
                    <span className="text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                      Text Size
                    </span>
                    <div className="grid grid-cols-4 gap-1 rounded-xl bg-stone-100/90 p-1 dark:bg-white/[0.04]">
                      {(
                        [
                          { id: "sm", label: "S" },
                          { id: "md", label: "M" },
                          { id: "lg", label: "L" },
                          { id: "xl", label: "XL" },
                        ] as const
                      ).map((opt) => (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => updatePrefs({ size: opt.id })}
                          className={`rounded-lg py-1.5 text-xs font-medium transition ${
                            prefs.size === opt.id
                              ? "bg-white text-stone-900 shadow-xs dark:bg-white/[0.1] dark:text-white"
                              : "text-stone-500 hover:text-stone-900 dark:text-zinc-400 dark:hover:text-zinc-200"
                          }`}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>

                  {/* Column Width */}
                  <div className="mt-3.5 space-y-1.5">
                    <span className="text-[11px] font-medium text-stone-500 dark:text-zinc-400">
                      Measure
                    </span>
                    <div className="grid grid-cols-3 gap-1 rounded-xl bg-stone-100/90 p-1 dark:bg-white/[0.04]">
                      {(
                        [
                          { id: "narrow", label: "Narrow" },
                          { id: "comfort", label: "Comfort" },
                          { id: "wide", label: "Wide" },
                        ] as const
                      ).map((opt) => (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => updatePrefs({ width: opt.id })}
                          className={`rounded-lg py-1.5 text-[11.5px] font-medium transition ${
                            prefs.width === opt.id
                              ? "bg-white text-stone-900 shadow-xs dark:bg-white/[0.1] dark:text-white"
                              : "text-stone-500 hover:text-stone-900 dark:text-zinc-400 dark:hover:text-zinc-200"
                          }`}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </div>
                </div>
              )}
            </div>

            <ItemActions
              itemId={itemId}
              canDelete={canDelete}
              showRetry={showRetry}
            />
            <ThemeToggle />
          </div>
        </div>

        {/* Hairline Scroll Reading Progress Bar */}
        <div className="h-[2px] w-full bg-transparent">
          <div
            className="h-full bg-gradient-to-r from-sky-500 via-cyan-400 to-indigo-400 transition-[width] duration-75"
            style={{ width: `${progress}%` }}
          />
        </div>
      </header>

      <article
        data-font={prefs.font}
        data-size={prefs.size}
        className={`rv-reader-prose mx-auto space-y-7 px-5 py-10 transition-[max-width] duration-200 ${WIDTH_CLASS[prefs.width]}`}
      >
        {children}
      </article>
    </div>
  );
}
