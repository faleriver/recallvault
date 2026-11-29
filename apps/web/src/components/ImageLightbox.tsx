"use client";

import { ArrowUpRight, Maximize2, Minimize2, X, ZoomIn } from "lucide-react";
import { useEffect, useState } from "react";

interface ImageLightboxProps {
  src: string;
  alt: string;
  width?: number | null;
  height?: number | null;
  compact?: boolean;
}

/**
 * Click-to-zoom image frame with fullscreen lightbox modal (fit vs 100% toggle + Esc close).
 * Renders direct Go signed blob URLs directly from the browser (never proxied via Next.js).
 */
export function ImageLightbox({
  src,
  alt,
  width,
  height,
  compact = false,
}: ImageLightboxProps) {
  const [open, setOpen] = useState(false);
  const [actualSize, setActualSize] = useState(false);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open]);

  return (
    <>
      <figure className="group overflow-hidden rounded-2xl border border-stone-200/90 bg-zinc-950 shadow-xl dark:border-white/[0.08]">
        <div className="flex items-center justify-between border-b border-white/[0.07] bg-white/[0.02] px-4 py-2 text-[11px] text-zinc-400">
          <span className="font-mono">
            {width && height ? `${width} × ${height}` : "Original Asset"}
          </span>
          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={() => {
                setActualSize(false);
                setOpen(true);
              }}
              className="inline-flex items-center gap-1 text-zinc-300 transition hover:text-white"
            >
              <ZoomIn className="h-3 w-3" />
              Zoom
            </button>
            <a
              href={src}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-zinc-300 transition hover:text-white"
            >
              Full-res
              <ArrowUpRight className="h-3 w-3" />
            </a>
          </div>
        </div>
        <button
          type="button"
          onClick={() => {
            setActualSize(false);
            setOpen(true);
          }}
          className={`relative block w-full cursor-zoom-in text-left ${compact ? "p-2.5" : "p-3 sm:p-5"}`}
          aria-label={`Inspect ${alt} fullscreen`}
        >
          <img
            src={src}
            alt={alt}
            className={`mx-auto w-auto rounded-lg object-contain transition duration-300 group-hover:brightness-[1.03] ${
              compact ? "max-h-[40vh]" : "max-h-[70vh]"
            }`}
          />
          <span className="pointer-events-none absolute right-5 bottom-5 inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-zinc-950/80 px-2.5 py-1 text-[10.5px] font-medium text-zinc-200 opacity-0 backdrop-blur-md transition group-hover:opacity-100">
            <Maximize2 className="h-3 w-3" />
            Click to expand
          </span>
        </button>
      </figure>

      {open && (
        <div
          className="fixed inset-0 z-[70] flex flex-col bg-black/90 backdrop-blur-md"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setOpen(false);
          }}
        >
          <div className="flex shrink-0 items-center justify-between border-b border-white/[0.08] bg-zinc-950/75 px-5 py-3 text-xs text-zinc-300">
            <div className="flex min-w-0 items-center gap-3">
              <span className="truncate font-medium text-zinc-100">{alt}</span>
              {width && height && (
                <span className="hidden shrink-0 rounded-full border border-white/10 bg-white/[0.05] px-2 py-0.5 font-mono text-[10.5px] text-zinc-400 sm:inline">
                  {width} × {height}
                </span>
              )}
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => setActualSize((v) => !v)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-white/12 bg-white/[0.06] px-2.5 py-1.5 text-[11px] font-medium text-zinc-200 transition hover:bg-white/[0.12]"
              >
                {actualSize ? (
                  <>
                    <Minimize2 className="h-3.5 w-3.5" />
                    Fit screen
                  </>
                ) : (
                  <>
                    <Maximize2 className="h-3.5 w-3.5" />
                    100%
                  </>
                )}
              </button>
              <a
                href={src}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 rounded-lg border border-white/12 bg-white/[0.06] px-2.5 py-1.5 text-[11px] font-medium text-zinc-200 transition hover:bg-white/[0.12]"
              >
                Raw
                <ArrowUpRight className="h-3.5 w-3.5" />
              </a>
              <button
                type="button"
                onClick={() => setOpen(false)}
                className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-white/12 bg-white/[0.06] text-zinc-300 transition hover:bg-white/[0.15] hover:text-white"
                aria-label="Close lightbox"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
          </div>

          <div
            className="flex flex-1 items-center justify-center overflow-auto p-6"
            onClick={(e) => {
              if (e.target === e.currentTarget) setOpen(false);
            }}
          >
            <img
              src={src}
              alt={alt}
              onClick={() => setActualSize((v) => !v)}
              className={
                actualSize
                  ? "max-w-none cursor-zoom-out rounded-lg shadow-2xl"
                  : "max-h-[86vh] max-w-[92vw] cursor-zoom-in rounded-lg object-contain shadow-2xl"
              }
            />
          </div>
        </div>
      )}
    </>
  );
}
