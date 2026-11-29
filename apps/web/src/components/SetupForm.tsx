"use client";

import { Loader2, Sparkles } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";

export function SetupForm() {
  const router = useRouter();
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [loadDemo, setLoadDemo] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const onSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      const res = await fetch("/api/v1/auth/setup", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: JSON.stringify({
          username: username.trim(),
          password,
          load_demo_data: loadDemo,
        }),
      });
      if (!res.ok) {
        const payload = (await res.json().catch(() => ({}))) as { message?: string };
        setError(payload.message || `Setup failed (${res.status})`);
        return;
      }
      router.push("/");
      router.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Network error");
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      <div>
        <label className="mb-1.5 block text-xs font-medium text-stone-600 dark:text-zinc-300">
          Admin Username
        </label>
        <input
          type="text"
          required
          minLength={3}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          className="h-10 w-full rounded-xl border border-stone-200 bg-stone-50/70 px-3.5 text-sm text-stone-900 outline-none transition focus:border-sky-500 focus:bg-white focus:ring-2 focus:ring-sky-500/15 dark:border-white/[0.1] dark:bg-white/[0.03] dark:text-zinc-100 dark:focus:border-sky-400/60"
        />
      </div>

      <div>
        <label className="mb-1.5 block text-xs font-medium text-stone-600 dark:text-zinc-300">
          Password (min 8 chars · Argon2id)
        </label>
        <input
          type="password"
          required
          minLength={8}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder="••••••••••••"
          className="h-10 w-full rounded-xl border border-stone-200 bg-stone-50/70 px-3.5 text-sm text-stone-900 outline-none transition focus:border-sky-500 focus:bg-white focus:ring-2 focus:ring-sky-500/15 dark:border-white/[0.1] dark:bg-white/[0.03] dark:text-zinc-100 dark:focus:border-sky-400/60"
        />
      </div>

      <label className="flex cursor-pointer items-start gap-3 rounded-xl border border-sky-500/25 bg-sky-500/[0.05] p-3.5 transition hover:border-sky-500/40">
        <input
          type="checkbox"
          checked={loadDemo}
          onChange={(e) => setLoadDemo(e.target.checked)}
          className="mt-0.5 rounded border-stone-400 text-sky-600"
        />
        <span className="text-xs leading-relaxed text-stone-700 dark:text-zinc-300">
          <span className="inline-flex items-center gap-1.5 font-semibold text-sky-700 dark:text-sky-300">
            <Sparkles className="h-3.5 w-3.5" />
            Load 80 bilingual EN/ZH demo items
          </span>
          <span className="mt-0.5 block text-stone-500 dark:text-zinc-400">
            Synthesizes 14 OCR screenshots, 60 code/webpage notes, 6 archived 404 links, and 2 public share collections.
          </span>
        </span>
      </label>

      {error && (
        <p className="rounded-xl border border-rose-500/25 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-600 dark:text-rose-400">
          {error}
        </p>
      )}

      <button
        type="submit"
        disabled={submitting}
        className="inline-flex h-10 w-full items-center justify-center gap-2 rounded-xl bg-stone-900 text-sm font-medium text-white shadow-sm transition hover:bg-stone-800 disabled:opacity-60 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
      >
        {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
        Initialize Local Vault
      </button>
    </form>
  );
}
