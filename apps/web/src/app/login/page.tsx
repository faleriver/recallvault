import { redirect } from "next/navigation";
import { LoginForm } from "@/components/LoginForm";
import { ThemeToggle } from "@/components/ThemeToggle";
import { fetchSetupStatus, resolveServerAuth } from "@/lib/server/go-client";

export const dynamic = "force-dynamic";

export default async function LoginPage() {
  const status = await fetchSetupStatus();
  if (status.demo_mode) {
    redirect("/");
  }
  if (!status.initialized) {
    redirect("/setup");
  }
  const auth = await resolveServerAuth();
  if (auth) {
    redirect("/");
  }

  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-zinc-50 px-4 dark:bg-[#0A0B0E]">
      <div className="fixed top-4 right-4">
        <ThemeToggle />
      </div>

      <div className="w-full max-w-sm rounded-2xl border border-zinc-200 bg-white p-7 shadow-xl dark:border-zinc-800 dark:bg-[#111318]">
        <div className="mb-6 flex items-center gap-3">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-gradient-to-br from-indigo-500 to-violet-600 text-sm font-bold text-white shadow">
            R
          </div>
          <div>
            <h1 className="text-base font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">
              Sign in to RecallVault
            </h1>
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              HttpOnly session cookie · Zero localStorage tokens
            </p>
          </div>
        </div>

        <LoginForm />
      </div>
    </div>
  );
}
