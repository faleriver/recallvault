"use client";

import { Code2, CornerDownLeft, FileText, Loader2, Sparkles, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ItemSummary } from "@/lib/api-client";
import { directIngestNote } from "@/lib/direct-upload";

interface QuickNoteModalProps {
  open: boolean;
  onClose: () => void;
  onCreated: (item: ItemSummary) => void;
}

/**
 * Memos + Karakeep-inspired frictionless Markdown / code snippet capture modal.
 * Streams straight to Go /direct/v1/ingest/file (zero Next.js proxying).
 */
export function QuickNoteModal({ open, onClose, onCreated }: QuickNoteModalProps) {
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    const t = setTimeout(() => textareaRef.current?.focus(), 30);
    return () => clearTimeout(t);
  }, [open]);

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

  const handleSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!body.trim() || saving) return;
    setSaving(true);
    setError(null);
    try {
      const created = await directIngestNote(title, body);
      setTitle("");
      setBody("");
      onCreated(created);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save note");
    } finally {
      setSaving(false);
    }
  };

  const insertCodeFence = () => {
    const snippet = "\n```bash\n\n```\n";
    setBody((prev) => (prev ? `${prev}${snippet}` : "```bash\n\n```"));
    setTimeout(() => textareaRef.current?.focus(), 10);
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-black/55 px-4 pt-[10vh] backdrop-blur-md"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <form
        onSubmit={handleSubmit}
        className="rv-modal-in w-full max-w-xl overflow-hidden rounded-2xl border border-stone-200/90 bg-white/95 shadow-[0_32px_80px_-20px_rgba(0,0,0,0.45)] backdrop-blur-2xl dark:border-white/[0.1] dark:bg-[#111218]/95"
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-stone-200/75 px-5 py-3.5 dark:border-white/[0.07]">
          <div className="flex items-center gap-2 text-xs font-semibold text-stone-900 dark:text-zinc-100">
            <span className="flex h-6 w-6 items-center justify-center rounded-lg bg-sky-500/12 text-sky-600 dark:bg-sky-400/15 dark:text-sky-300">
              <FileText className="h-3.5 w-3.5" />
            </span>
            Quick Markdown Note
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1 text-stone-400 transition hover:bg-stone-100 hover:text-stone-700 dark:hover:bg-white/[0.07] dark:hover:text-zinc-200"
            aria-label="Close note composer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Body */}
        <div className="space-y-3 p-5">
          <input
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Title (optional — auto-derived from first line)"
            className="w-full bg-transparent text-[15px] font-semibold tracking-[-0.015em] text-stone-900 placeholder-stone-400 outline-none dark:text-zinc-100 dark:placeholder-zinc-500"
          />

          <textarea
            ref={textareaRef}
            rows={8}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
                e.preventDefault();
                void handleSubmit();
              }
            }}
            placeholder="Jot down a thought, command, SQL snippet, or error trace in Markdown...&#10;&#10;Fenced code blocks (```go / ```sql / ```bash) are highlighted server-side with Shiki."
            className="w-full resize-none rounded-xl border border-stone-200/80 bg-stone-50/70 p-3.5 font-mono text-[13px] leading-relaxed text-stone-800 placeholder-stone-400 outline-none transition focus:border-sky-500/70 focus:bg-white focus:ring-2 focus:ring-sky-500/15 dark:border-white/[0.08] dark:bg-black/30 dark:text-zinc-200 dark:placeholder-zinc-500 dark:focus:border-sky-400/50 dark:focus:bg-black/45"
          />

          {error && (
            <p className="rounded-lg border border-rose-500/25 bg-rose-500/10 px-3 py-2 text-xs text-rose-600 dark:text-rose-300">
              {error}
            </p>
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-between border-t border-stone-200/75 bg-stone-50/60 px-5 py-3 dark:border-white/[0.06] dark:bg-white/[0.015]">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={insertCodeFence}
              className="inline-flex items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white px-2.5 py-1 text-[11px] font-medium text-stone-600 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-zinc-300 dark:hover:text-white"
            >
              <Code2 className="h-3.5 w-3.5 text-sky-500" />
              Code block
            </button>
            <span className="hidden items-center gap-1 text-[11px] text-stone-400 sm:inline-flex dark:text-zinc-500">
              <Sparkles className="h-3 w-3 text-amber-500/80" />
              Auto-indexed in FTS + E5
            </span>
          </div>

          <div className="flex items-center gap-2.5">
            <span className="font-mono text-[10.5px] text-stone-400 dark:text-zinc-500">
              {body.length} chars
            </span>
            <button
              type="submit"
              disabled={!body.trim() || saving}
              className="inline-flex h-8 items-center gap-1.5 rounded-lg bg-stone-900 px-3.5 text-xs font-medium text-white shadow-xs transition hover:bg-stone-800 disabled:opacity-45 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
            >
              {saving ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <CornerDownLeft className="h-3.5 w-3.5" />
              )}
              Save
              <kbd className="ml-0.5 hidden rounded border border-white/20 px-1 font-mono text-[9.5px] opacity-75 sm:inline dark:border-black/20">
                ⌘↵
              </kbd>
            </button>
          </div>
        </div>
      </form>
    </div>
  );
}
