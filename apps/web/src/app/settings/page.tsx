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
    <div className="min-h-screen bg-zinc-50 dark:bg-[#0A0B0E]">
      <header className="sticky top-0 z-20 border-b border-zinc-200 bg-white/80 backdrop-blur dark:border-zinc-800/80 dark:bg-[#0E1015]/80">
        <div className="mx-auto flex h-14 max-w-3xl items-center justify-between px-4">
          <div className="flex items-center gap-3">
            <Link
              href="/"
              className="inline-flex items-center gap-1.5 rounded-md border border-zinc-200 px-2.5 py-1 text-xs text-zinc-600 hover:bg-zinc-100 dark:border-zinc-800 dark:text-zinc-300 dark:hover:bg-zinc-800"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              Back to Vault
            </Link>
            <h1 className="text-sm font-semibold text-zinc-900 dark:text-zinc-100">
              Settings & Personal Access Tokens
            </h1>
          </div>
          <ThemeToggle />
        </div>
      </header>

      <main className="mx-auto max-w-3xl px-4 py-8">
        <SettingsClient isDemo={auth.isDemo} initialTokens={tokens} />
      </main>
    </div>
  );
}
