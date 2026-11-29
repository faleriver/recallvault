"use client";

import { Check, Copy, KeyRound, Loader2, Sparkles, Trash2 } from "lucide-react";
import { useState } from "react";
import type { APITokenSummary, CreateTokenResponse, DemoSeedResponse } from "@/lib/api-client";

interface SettingsClientProps {
  isDemo: boolean;
  initialTokens: APITokenSummary[];
}

export function SettingsClient({ isDemo, initialTokens }: SettingsClientProps) {
  const [tokens, setTokens] = useState<APITokenSummary[]>(initialTokens);
  const [name, setName] = useState("");
  const [scopeRead, setScopeRead] = useState(true);
  const [scopeWrite, setScopeWrite] = useState(true);
  const [creating, setCreating] = useState(false);
  const [newlyCreated, setNewlyCreated] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [seeding, setSeeding] = useState(false);
  const [seedSummary, setSeedSummary] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const handleCreateToken = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    setError(null);
    setCreating(true);
    const scopes: string[] = [];
    if (scopeRead) scopes.push("read");
    if (scopeWrite) scopes.push("ingest:write");

    try {
      const res = await fetch("/api/v1/tokens", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: JSON.stringify({ name: name.trim(), scopes }),
      });
      if (!res.ok) {
        const body = (await res.json().catch(() => ({}))) as { message?: string };
        setError(body.message || `Failed to create token (${res.status})`);
        return;
      }
      const created = (await res.json()) as CreateTokenResponse;
      setNewlyCreated(created.plaintext_token);
      setTokens((prev) => [created, ...prev]);
      setName("");
    } finally {
      setCreating(false);
    }
  };

  const handleRevoke = async (id: string) => {
    const res = await fetch(`/api/v1/tokens/${encodeURIComponent(id)}`, {
      method: "DELETE",
      credentials: "same-origin",
    });
    if (res.ok) {
      setTokens((prev) =>
        prev.map((t) => (t.id === id ? { ...t, revoked_at: new Date().toISOString() } : t)),
      );
    }
  };

  const handleLoadDemo = async () => {
    setSeeding(true);
    setSeedSummary(null);
    try {
      const res = await fetch("/api/v1/demo/seed", {
        method: "POST",
        credentials: "same-origin",
      });
      if (res.ok) {
        const data = (await res.json()) as DemoSeedResponse;
        setSeedSummary(
          `Loaded ${data.created} new items (${data.skipped} already existed, ${data.collections} public collections ready).`,
        );
      }
    } finally {
      setSeeding(false);
    }
  };

  return (
    <div className="space-y-6">
      {/* PAT Token Management */}
      <section className="rounded-2xl border border-stone-200/90 bg-white p-6 shadow-[0_1px_2px_rgba(28,25,23,0.04)] dark:border-white/[0.08] dark:bg-[#111218]">
        <div className="flex items-center gap-2.5">
          <div className="flex h-8 w-8 items-center justify-center rounded-xl bg-sky-500/10 text-sky-600 dark:text-sky-400">
            <KeyRound className="h-4 w-4" />
          </div>
          <div>
            <h2 className="text-sm font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">
              Personal Access Tokens (<code className="font-mono text-xs">rv_pat_</code>)
            </h2>
            <p className="text-xs text-stone-500 dark:text-zinc-400">
              For <code className="font-mono">recall-agent</code> and the Manifest V3 browser extension. Stored strictly as SHA-256 hashes.
            </p>
          </div>
        </div>

        {isDemo ? (
          <div className="mt-5 rounded-xl border border-amber-500/25 bg-amber-500/[0.08] p-3.5 text-xs text-amber-700 dark:text-amber-300">
            PAT creation &amp; admin password changes are disabled in public <code className="font-mono">DEMO_MODE</code>.
          </div>
        ) : (
          <form onSubmit={handleCreateToken} className="mt-5 flex flex-wrap items-end gap-3">
            <div className="min-w-48 flex-1">
              <label className="mb-1.5 block text-xs font-medium text-stone-500 dark:text-zinc-400">
                Token Name
              </label>
              <input
                type="text"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. MacBook recall-agent / Chrome Clipper"
                className="h-9 w-full rounded-xl border border-stone-200 bg-stone-50/70 px-3 text-xs text-stone-900 outline-none transition focus:border-sky-500 focus:bg-white dark:border-white/[0.1] dark:bg-white/[0.03] dark:text-zinc-100 dark:focus:border-sky-400/60"
              />
            </div>

            <div className="flex items-center gap-3 pb-2 text-xs text-stone-600 dark:text-zinc-300">
              <label className="inline-flex items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={scopeRead}
                  onChange={(e) => setScopeRead(e.target.checked)}
                />
                read
              </label>
              <label className="inline-flex items-center gap-1.5">
                <input
                  type="checkbox"
                  checked={scopeWrite}
                  onChange={(e) => setScopeWrite(e.target.checked)}
                />
                ingest:write
              </label>
            </div>

            <button
              type="submit"
              disabled={creating}
              className="inline-flex h-9 items-center gap-1.5 rounded-xl bg-stone-900 px-4 text-xs font-medium text-white transition hover:bg-stone-800 disabled:opacity-60 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
            >
              {creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              Generate Token
            </button>
          </form>
        )}

        {error && <p className="mt-3 text-xs text-rose-500">{error}</p>}

        {newlyCreated && (
          <div className="mt-5 rounded-xl border border-emerald-500/25 bg-emerald-500/[0.08] p-4">
            <p className="text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              Copy this token now — it will never be displayed again:
            </p>
            <div className="mt-2.5 flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded-lg bg-zinc-950 px-3 py-2 font-mono text-xs text-emerald-300">
                {newlyCreated}
              </code>
              <button
                type="button"
                onClick={async () => {
                  await navigator.clipboard.writeText(newlyCreated);
                  setCopied(true);
                  setTimeout(() => setCopied(false), 2000);
                }}
                className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-emerald-500/35 bg-emerald-500/10 px-3 text-xs font-medium text-emerald-700 transition hover:bg-emerald-500/20 dark:text-emerald-300"
              >
                {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          </div>
        )}

        <div className="mt-6 divide-y divide-stone-100 border-t border-stone-100 dark:divide-white/[0.06] dark:border-white/[0.06]">
          {tokens.length === 0 ? (
            <p className="py-5 text-xs text-stone-400 dark:text-zinc-500">
              No personal access tokens minted yet.
            </p>
          ) : (
            tokens.map((tok) => (
              <div key={tok.id} className="flex items-center justify-between py-3.5 text-xs">
                <div>
                  <p className="font-medium text-stone-900 dark:text-zinc-100">
                    {tok.name}
                    {tok.revoked_at && (
                      <span className="ml-2 rounded-full bg-rose-500/10 px-2 py-0.5 text-[10px] font-medium text-rose-500">
                        Revoked
                      </span>
                    )}
                  </p>
                  <p className="mt-0.5 font-mono text-[11px] text-stone-400 dark:text-zinc-500">
                    {tok.token_prefix}•••••••• · scopes: {tok.scopes.join(", ")}
                  </p>
                </div>
                {!tok.revoked_at && !isDemo && (
                  <button
                    type="button"
                    onClick={() => handleRevoke(tok.id)}
                    className="inline-flex items-center gap-1 rounded-lg border border-rose-500/25 px-2.5 py-1 text-xs text-rose-600 transition hover:bg-rose-500/10 dark:text-rose-400"
                  >
                    <Trash2 className="h-3 w-3" />
                    Revoke
                  </button>
                )}
              </div>
            ))
          )}
        </div>
      </section>

      {/* Bilingual Demo Sandbox Loader */}
      <section className="rounded-2xl border border-stone-200/90 bg-white p-6 shadow-[0_1px_2px_rgba(28,25,23,0.04)] dark:border-white/[0.08] dark:bg-[#111218]">
        <div className="flex items-center gap-2.5">
          <div className="flex h-8 w-8 items-center justify-center rounded-xl bg-amber-500/10 text-amber-600 dark:text-amber-400">
            <Sparkles className="h-4 w-4" />
          </div>
          <div>
            <h2 className="text-sm font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">
              80-Item Bilingual EN/ZH Demo Dataset
            </h2>
            <p className="text-xs text-stone-500 dark:text-zinc-400">
              Idempotently generates 14 crisp OCR screenshots, 60 technical notes/webpages, 6 archived 404 dead links, and 2 public share collections.
            </p>
          </div>
        </div>
        <div className="mt-5 flex flex-wrap items-center gap-3">
          <button
            type="button"
            disabled={seeding}
            onClick={handleLoadDemo}
            className="inline-flex h-9 items-center gap-2 rounded-xl border border-sky-500/30 bg-sky-500/10 px-4 text-xs font-medium text-sky-700 transition hover:bg-sky-500/20 disabled:opacity-60 dark:text-sky-300"
          >
            {seeding && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            Load / Refresh 80 Bilingual Demo Items
          </button>
          {seedSummary && (
            <span className="text-xs text-emerald-600 dark:text-emerald-400">{seedSummary}</span>
          )}
        </div>
      </section>
    </div>
  );
}
