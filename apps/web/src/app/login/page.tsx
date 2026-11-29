import { redirect } from "next/navigation";
import { BrandMark } from "@/components/BrandMark";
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
    <div className="rv-canvas-bg rv-dot-grid relative flex min-h-screen flex-col items-center justify-center px-4">
      <div className="fixed top-5 right-5">
        <ThemeToggle />
      </div>

      <div className="w-full max-w-[380px] rounded-3xl border border-stone-200/90 bg-white/90 p-8 shadow-[0_24px_64px_-20px_rgba(28,25,23,0.16)] backdrop-blur-2xl dark:border-white/[0.09] dark:bg-[#111218]/90 dark:shadow-[0_32px_80px_-24px_rgba(0,0,0,0.85)]">
        <div className="mb-7 flex flex-col items-start gap-4">
          <BrandMark size={36} />
          <div>
            <h1 className="text-lg font-semibold tracking-[-0.025em] text-stone-900 dark:text-zinc-50">
              Sign in to RecallVault
            </h1>
            <p className="mt-1 text-xs text-stone-500 dark:text-zinc-400">
              Local-first multimodal memory · HttpOnly session auth
            </p>
          </div>
        </div>

        <LoginForm />
      </div>
    </div>
  );
}
