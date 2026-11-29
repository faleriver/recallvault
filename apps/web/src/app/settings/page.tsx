import { ArrowLeft } from "lucide-react";
import Link from "next/link";
import { redirect } from "next/navigation";
import type { APITokenSummary } from "@/lib/api-client";
import { SettingsClient } from "@/components/SettingsClient";
import { ThemeToggle } from "@/components/ThemeToggle";
import {
  getGoInternalUrl,
  goInternalFetch,
  resolveServerAuth,
} from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

export default async function SettingsPage() {
  const auth = await resolveServerAuth();
  if (!auth) {
    redirect("/login");
  }

  let tokens: APITokenSummary[] = [];
  try {
    const res = auth.userId
      ? await goInternalFetch("/api/v1/tokens", {}, auth.userId)
      : await fetch(`${getGoInternalUrl()}/api/v1/tokens`, { cache: "no-store" });
    if (res.ok) {
      tokens = (await res.json()) as APITokenSummary[];
    }
  } catch {
    tokens = [];
  }

  return (
    <div className="rv-canvas-bg min-h-screen">
      <header className="sticky top-0 z-20 border-b border-stone-200/75 bg-white/75 backdrop-blur-xl dark:border-white/[0.06] dark:bg-[#08090C]/75">
        <div className="mx-auto flex h-14 max-w-3xl items-center justify-between px-5">
          <div className="flex items-center gap-3">
            <Link
              href="/"
              className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-stone-200/90 bg-white px-2.5 text-xs font-medium text-stone-600 transition hover:border-stone-300 hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-300 dark:hover:border-white/[0.15] dark:hover:text-zinc-100"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              Vault
            </Link>
            <h1 className="text-sm font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">
              Settings &amp; Personal Access Tokens
            </h1>
          </div>
          <ThemeToggle />
        </div>
      </header>

      <main className="mx-auto max-w-3xl px-5 py-9">
        <SettingsClient isDemo={auth.isDemo} initialTokens={tokens} />
      </main>
    </div>
  );
}
