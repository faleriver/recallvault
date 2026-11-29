import { redirect } from "next/navigation";
import { SetupForm } from "@/components/SetupForm";
import { ThemeToggle } from "@/components/ThemeToggle";
import { fetchSetupStatus } from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

export default async function SetupPage() {
  const status = await fetchSetupStatus();
  if (status.demo_mode) {
    redirect("/");
  }
  if (status.initialized) {
    redirect("/login");
  }

  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-zinc-50 px-4 dark:bg-[#0A0B0E]">
      <div className="fixed top-4 right-4">
        <ThemeToggle />
      </div>

      <div className="w-full max-w-md rounded-2xl border border-zinc-200 bg-white p-7 shadow-xl dark:border-zinc-800 dark:bg-[#111318]">
        <div className="mb-6 flex items-center gap-3">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-gradient-to-br from-indigo-500 to-violet-600 text-sm font-bold text-white shadow">
            R
          </div>
          <div>
            <h1 className="text-base font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">
              Welcome to RecallVault
            </h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              First-run local setup · 100% self-hosted & offline-capable
            </p>
          </div>
        </div>

        <SetupForm />
      </div>
    </div>
  );
}
