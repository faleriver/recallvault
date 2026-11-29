"use client";

import { Eye, EyeOff, Loader2, Sparkles } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { AuthMascotStage, type AuthMascotStatus } from "./AuthMascotStage";
import { BrandMark } from "./BrandMark";
import { ThemeToggle } from "./ThemeToggle";

interface AuthSplitShellProps {
  mode: "login" | "setup";
}

export function AuthSplitShell({ mode }: AuthSplitShellProps) {
  const router = useRouter();
  const isSetup = mode === "setup";

  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("");
  const [loadDemo, setLoadDemo] = useState(true);
  const [showPassword, setShowPassword] = useState(false);

  const [isPasswordFocused, setIsPasswordFocused] = useState(false);
  const [isTypingUsername, setIsTypingUsername] = useState(false);
  const [status, setStatus] = useState<AuthMascotStatus>("idle");
  const [error, setError] = useState<string | null>(null);

  const onSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setStatus("submitting");

    try {
      const endpoint = isSetup ? "/api/v1/auth/setup" : "/api/v1/auth/login";
      const body = isSetup
        ? { username: username.trim(), password, load_demo_data: loadDemo }
        : { username: username.trim(), password };

      const res = await fetch(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: JSON.stringify(body),
      });

      if (!res.ok) {
        const payload = (await res.json().catch(() => ({}))) as { message?: string };
        setError(
          payload.message ||
            (isSetup ? `Setup failed (${res.status})` : "Invalid username or password"),
        );
        setStatus("error");
        setTimeout(() => {
          setStatus((cur) => (cur === "error" ? "idle" : cur));
        }, 1600);
        return;
      }

      setStatus("success");
      setTimeout(() => {
        router.push("/");
        router.refresh();
      }, 650);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Network error");
      setStatus("error");
      setTimeout(() => {
        setStatus((cur) => (cur === "error" ? "idle" : cur));
      }, 1600);
    }
  };

  return (
    <div className="grid min-h-screen w-full lg:grid-cols-12">
      {/* Left Interactive Mascot Stage */}
      <section className="rv-dot-grid relative flex flex-col justify-between overflow-hidden border-b border-stone-200/80 bg-[#EFECE5] px-6 py-6 lg:col-span-6 lg:border-r lg:border-b-0 lg:px-10 lg:py-8 dark:border-white/[0.06] dark:bg-[#0D0E14]">
        {/* Ambient spotlight */}
        <div className="pointer-events-none absolute inset-0 bg-[radial-gradient(ellipse_75%_55%_at_50%_45%,rgba(56,189,248,0.08),transparent_70%)] dark:bg-[radial-gradient(ellipse_75%_55%_at_50%_45%,rgba(99,102,241,0.12),transparent_70%)]" />

        {/* Top-left Brand */}
        <div className="relative z-10 flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <BrandMark size={30} />
            <span className="text-[15px] font-semibold tracking-[-0.02em] text-stone-900 dark:text-zinc-100">
              RecallVault
            </span>
          </div>
          <div className="lg:hidden">
            <ThemeToggle />
          </div>
        </div>

        {/* Center Interactive Characters */}
        <div className="relative z-10 flex flex-1 items-center justify-center py-2">
          <AuthMascotStage
            isPasswordFocused={isPasswordFocused}
            isPasswordVisible={showPassword}
            isTypingUsername={isTypingUsername}
            status={status}
          />
        </div>

        {/* Bottom Architecture Tagline */}
        <div className="relative z-10 hidden items-center justify-between text-[11px] text-stone-500 lg:flex dark:text-zinc-500">
          <span>Privacy-first personal memory &amp; anti-rot archive</span>
          <span className="font-mono">Local ONNX · HttpOnly Session</span>
        </div>
      </section>

      {/* Right Clean Form Panel */}
      <section className="relative flex flex-col items-center justify-center bg-white px-6 py-12 sm:px-12 lg:col-span-6 dark:bg-[#08090C]">
        <div className="absolute top-6 right-6 hidden lg:block">
          <ThemeToggle />
        </div>

        <div className="w-full max-w-[380px]">
          <div className="mb-8">
            <p className="font-mono text-[11px] font-medium uppercase tracking-[0.12em] text-sky-600 dark:text-sky-400">
              {isSetup ? "First-Run Initialization" : "Self-Hosted Vault"}
            </p>
            <h1 className="mt-2 text-[28px] font-semibold leading-tight tracking-[-0.03em] text-stone-900 dark:text-zinc-50">
              {isSetup ? "Create your local vault" : "Welcome back!"}
            </h1>
            <p className="mt-2 text-sm text-stone-500 dark:text-zinc-400">
              {isSetup
                ? "Set up your local Argon2id admin account — zero cloud telemetry."
                : "Sign in to search screenshots, webpages, and auto-topics."}
            </p>
          </div>

          <form onSubmit={onSubmit} className="space-y-5">
            <div>
              <label
                htmlFor="auth-username"
                className="mb-1.5 block text-xs font-medium text-stone-700 dark:text-zinc-300"
              >
                {isSetup ? "Admin Username" : "Username"}
              </label>
              <input
                id="auth-username"
                type="text"
                required
                minLength={isSetup ? 3 : 1}
                autoComplete="username"
                value={username}
                onFocus={() => setIsTypingUsername(true)}
                onBlur={() => setIsTypingUsername(false)}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="admin"
                className="h-11 w-full rounded-xl border border-stone-200 bg-stone-50/60 px-3.5 text-sm text-stone-900 outline-none transition focus:border-stone-900 focus:bg-white focus:ring-4 focus:ring-stone-900/[0.06] dark:border-white/[0.1] dark:bg-white/[0.03] dark:text-zinc-100 dark:focus:border-sky-400/70 dark:focus:bg-white/[0.05] dark:focus:ring-sky-400/15"
              />
            </div>

            <div>
              <label
                htmlFor="auth-password"
                className="mb-1.5 block text-xs font-medium text-stone-700 dark:text-zinc-300"
              >
                {isSetup ? "Password (min 8 chars · Argon2id)" : "Password"}
              </label>
              <div className="relative">
                <input
                  id="auth-password"
                  type={showPassword ? "text" : "password"}
                  required
                  minLength={isSetup ? 8 : 1}
                  autoComplete={isSetup ? "new-password" : "current-password"}
                  value={password}
                  onFocus={() => setIsPasswordFocused(true)}
                  onBlur={() => setIsPasswordFocused(false)}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="••••••••••••"
                  className="h-11 w-full rounded-xl border border-stone-200 bg-stone-50/60 pr-11 pl-3.5 text-sm text-stone-900 outline-none transition focus:border-stone-900 focus:bg-white focus:ring-4 focus:ring-stone-900/[0.06] dark:border-white/[0.1] dark:bg-white/[0.03] dark:text-zinc-100 dark:focus:border-sky-400/70 dark:focus:bg-white/[0.05] dark:focus:ring-sky-400/15"
                />
                <button
                  type="button"
                  tabIndex={-1}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => setShowPassword((prev) => !prev)}
                  aria-label={showPassword ? "Hide password" : "Show password"}
                  className="absolute top-1/2 right-2.5 inline-flex h-7 w-7 -translate-y-1/2 items-center justify-center rounded-lg text-stone-400 transition hover:bg-stone-200/70 hover:text-stone-700 dark:text-zinc-500 dark:hover:bg-white/[0.08] dark:hover:text-zinc-200"
                >
                  {showPassword ? (
                    <EyeOff className="h-4 w-4" />
                  ) : (
                    <Eye className="h-4 w-4" />
                  )}
                </button>
              </div>
            </div>

            {isSetup && (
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
                    Synthesizes 14 OCR screenshots, 60 code/webpage notes, 6 archived 404 dead links, and 2 public share collections.
                  </span>
                </span>
              </label>
            )}

            {error && (
              <p className="rounded-xl border border-rose-500/25 bg-rose-500/10 px-3.5 py-2.5 text-xs font-medium text-rose-600 dark:text-rose-400">
                {error}
              </p>
            )}

            <button
              type="submit"
              disabled={status === "submitting" || status === "success"}
              className="inline-flex h-11 w-full items-center justify-center gap-2 rounded-xl bg-stone-900 text-sm font-semibold text-white shadow-sm transition hover:-translate-y-[0.5px] hover:bg-stone-800 active:translate-y-0 disabled:opacity-65 dark:bg-zinc-100 dark:text-zinc-950 dark:hover:bg-white"
            >
              {status === "submitting" && <Loader2 className="h-4 w-4 animate-spin" />}
              {status === "success"
                ? "Unlocking Vault..."
                : isSetup
                  ? "Initialize Local Vault"
                  : "Sign In"}
            </button>
          </form>

          <p className="mt-8 text-center text-[11.5px] text-stone-400 dark:text-zinc-500">
            Zero <code className="font-mono">localStorage</code> tokens · Encrypted Argon2id credentials
          </p>
        </div>
      </section>
    </div>
  );
}
