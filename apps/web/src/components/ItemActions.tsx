"use client";

import { Loader2, RefreshCw, Trash2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";

interface ItemActionsProps {
  itemId: string;
  canDelete: boolean;
  showRetry: boolean;
}

export function ItemActions({ itemId, canDelete, showRetry }: ItemActionsProps) {
  const router = useRouter();
  const [busy, setBusy] = useState(false);

  const handleDelete = async () => {
    if (!canDelete) return;
    setBusy(true);
    try {
      const res = await fetch(`/api/v1/items/${encodeURIComponent(itemId)}`, {
        method: "DELETE",
        credentials: "same-origin",
      });
      if (res.ok) {
        router.push("/");
        router.refresh();
      }
    } finally {
      setBusy(false);
    }
  };

  const handleRetry = async () => {
    setBusy(true);
    try {
      await fetch(`/api/v1/items/${encodeURIComponent(itemId)}/retry`, {
        method: "POST",
        credentials: "same-origin",
      });
      router.refresh();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex items-center gap-2">
      {showRetry && (
        <button
          type="button"
          disabled={busy}
          onClick={handleRetry}
          className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200 bg-white px-3 text-xs font-medium text-stone-700 transition hover:bg-stone-100 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-zinc-200 dark:hover:bg-white/[0.08]"
        >
          {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />}
          Retry Analysis
        </button>
      )}
      {canDelete && (
        <button
          type="button"
          disabled={busy}
          onClick={handleDelete}
          className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-rose-500/25 bg-rose-500/[0.08] px-3 text-xs font-medium text-rose-600 transition hover:bg-rose-500/15 disabled:opacity-50 dark:text-rose-400"
        >
          <Trash2 className="h-3.5 w-3.5" />
          Delete
        </button>
      )}
    </div>
  );
}
