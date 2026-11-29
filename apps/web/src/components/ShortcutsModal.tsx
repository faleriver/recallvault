"use client";

import { Keyboard, X } from "lucide-react";
import { useEffect } from "react";

interface ShortcutsModalProps {
  open: boolean;
  onClose: () => void;
}

const GROUPS = [
  {
    title: "Navigation & Search",
    items: [
      { keys: ["⌘", "K"], desc: "Open hybrid OCR + semantic search" },
      { keys: ["/"], desc: "Quick-focus command search" },
      { keys: ["?"], desc: "Toggle this shortcuts panel" },
      { keys: ["Esc"], desc: "Close active modal or preview drawer" },
    ],
  },
  {
    title: "Vault Views",
    items: [
      { keys: ["1"], desc: "Switch to Masonry flow" },
      { keys: ["2"], desc: "Switch to Uniform Grid" },
      { keys: ["3"], desc: "Switch to High-Density List" },
    ],
  },
  {
    title: "Frictionless Capture",
    items: [
      { keys: ["N"], desc: "Open Quick Markdown Note composer" },
      { keys: ["Ctrl", "V"], desc: "Paste clipboard screenshot or URL anywhere" },
    ],
  },
  {
    title: "Quick Preview Drawer",
    items: [
      { keys: ["←"], desc: "Inspect previous fragment" },
      { keys: ["→"], desc: "Inspect next fragment" },
      { keys: ["⌘", "Click"], desc: "Open fragment directly in full RSC reader" },
    ],
  },
];

export function ShortcutsModal({ open, onClose }: ShortcutsModalProps) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/55 px-4 backdrop-blur-md"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="rv-modal-in w-full max-w-xl overflow-hidden rounded-2xl border border-stone-200/90 bg-white/95 shadow-[0_32px_80px_-20px_rgba(0,0,0,0.45)] backdrop-blur-2xl dark:border-white/[0.1] dark:bg-[#111218]/95">
        <div className="flex items-center justify-between border-b border-stone-200/75 px-5 py-3.5 dark:border-white/[0.07]">
          <div className="flex items-center gap-2 text-xs font-semibold text-stone-900 dark:text-zinc-100">
            <Keyboard className="h-4 w-4 text-sky-500" />
            Keyboard Shortcuts
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-stone-400 transition hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-white/[0.07] dark:hover:text-zinc-200"
            aria-label="Close shortcuts"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="grid grid-cols-1 gap-6 p-5 sm:grid-cols-2">
          {GROUPS.map((group) => (
            <div key={group.title} className="space-y-2.5">
              <p className="text-[10px] font-semibold uppercase tracking-[0.08em] text-stone-400 dark:text-zinc-500">
                {group.title}
              </p>
              <div className="space-y-2">
                {group.items.map((item) => (
                  <div
                    key={item.desc}
                    className="flex items-center justify-between gap-3 text-xs"
                  >
                    <span className="text-stone-600 dark:text-zinc-300">{item.desc}</span>
                    <span className="flex shrink-0 items-center gap-1">
                      {item.keys.map((k) => (
                        <kbd
                          key={k}
                          className="rounded-md border border-stone-200 bg-stone-50 px-1.5 py-0.5 font-mono text-[10px] font-medium text-stone-600 dark:border-white/[0.12] dark:bg-white/[0.05] dark:text-zinc-300"
                        >
                          {k}
                        </kbd>
                      ))}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
