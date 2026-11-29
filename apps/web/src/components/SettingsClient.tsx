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
      <section className="rounded-xl border border-zinc-200 bg-white p-5 dark:border-zinc-800 dark:bg-[#111318]">
        <div className="flex items-center gap-2">
          <KeyRound className="h-4 w-4 text-indigo-400" />
          <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
            Personal Access Tokens (`rv_pat_`)
          </h2>
        </div>
        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">
          Used by <code className="font-mono">recall-agent</code> (pure-Go screenshot watcher) and the Manifest V3 browser extension. Only SHA-256 hashes are stored in PostgreSQL.
        </p>

        {isDemo ? (
          <div className="mt-4 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-600 dark:text-amber-300">
            PAT creation & admin password changes are disabled in public <code className="font-mono">DEMO_MODE</code>.
          </div>
        ) : (
          <form onSubmit={handleCreateToken} className="mt-4 flex flex-wrap items-end gap-3">
            <div className="min-w-48 flex-1">
              <label className="mb-1 block text-xs text-zinc-500">Token Name</label>
              <input
                type="text"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. MacBook recall-agent / Chrome Ext"
                className="h-9 w-full rounded-lg border border-zinc-300 bg-zinc-50 px-3 text-xs text-zinc-900 outline-none focus:border-indigo-500 dark:border-zinc-700 dark:bg-zinc-900 dark:text-zinc-100"
              />
            </div>

            <div className="flex items-center gap-3 pb-2 text-xs text-zinc-600 dark:text-zinc-300">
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
              className="inline-flex h-9 items-center gap-1.5 rounded-lg bg-indigo-600 px-4 text-xs font-medium text-white hover:bg-indigo-500 disabled:opacity-60"
            >
              {creating && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              Generate Token
            </button>
          </form>
        )}

        {error && (
          <p className="mt-3 text-xs text-rose-500">{error}</p>
        )}

        {newlyCreated && (
          <div className="mt-4 rounded-lg border border-emerald-500/30 bg-emerald-500/10 p-3">
            <p className="text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              Copy this token now — it will never be displayed again:
            </p>
            <div className="mt-2 flex items-center gap-2">
              <code className="flex-1 overflow-x-auto rounded bg-zinc-950 px-3 py-2 font-mono text-xs text-emerald-300">
                {newlyCreated}
              </code>
              <button
                type="button"
                onClick={async () => {
                  await navigator.clipboard.writeText(newlyCreated);
                  setCopied(true);
                  setTimeout(() => setCopied(false), 2000);
                }}
                className="inline-flex h-8 items-center gap-1 rounded-md border border-emerald-500/40 px-2.5 text-xs text-emerald-600 dark:text-emerald-300"
              >
                {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copied ? "Copied" : "Copy"}
              </button>
            </div>
          </div>
        )}

        <div className="mt-5 divide-y divide-zinc-200 border-t border-zinc-200 dark:divide-zinc-800 dark:border-zinc-800">
          {tokens.length === 0 ? (
            <p className="py-4 text-xs text-zinc-500">No personal access tokens minted yet.</p>
          ) : (
            tokens.map((tok) => (
              <div key={tok.id} className="flex items-center justify-between py-3 text-xs">
                <div>
                  <p className="font-medium text-zinc-900 dark:text-zinc-100">
                    {tok.name}{" "}
                    {tok.revoked_at && (
                      <span className="ml-2 rounded bg-rose-500/10 px-1.5 py-0.5 text-[10px] text-rose-500">
                        Revoked
                      </span>
                    )}
                  </p>
                  <p className="mt-0.5 font-mono text-[11px] text-zinc-500">
                    {tok.token_prefix}•••••••• · scopes: {tok.scopes.join(", ")}
                  </p>
                </div>
                {!tok.revoked_at && !isDemo && (
                  <button
                    type="button"
                    onClick={() => handleRevoke(tok.id)}
                    className="inline-flex items-center gap-1 rounded-md border border-zinc-300 px-2.5 py-1 text-xs text-rose-500 hover:bg-rose-500/10 dark:border-zinc-700"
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
      <section className="rounded-xl border border-zinc-200 bg-white p-5 dark:border-zinc-800 dark:bg-[#111318]">
        <div className="flex items-center gap-2">
          <Sparkles className="h-4 w-4 text-violet-400" />
          <h2 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
            80-Item Bilingual EN/ZH Demo Dataset
          </h2>
        </div>
        <p className="mt-1 text-xs text-zinc-500 dark:text-zinc-400">
          Idempotently generates 14 crisp OCR screenshots, 60 technical webpages/notes with fenced code blocks, 6 archived 404 dead links, and 2 public share collections.
        </p>
        <div className="mt-4 flex items-center gap-3">
          <button
            type="button"
            disabled={seeding}
            onClick={handleLoadDemo}
            className="inline-flex h-9 items-center gap-2 rounded-lg border border-indigo-500/40 bg-indigo-500/10 px-4 text-xs font-medium text-indigo-600 transition hover:bg-indigo-500/20 disabled:opacity-60 dark:text-indigo-300"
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
