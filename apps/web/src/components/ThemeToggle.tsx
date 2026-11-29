"use client";

import { Moon, Sun } from "lucide-react";
import { useEffect, useState } from "react";

export function ThemeToggle() {
  const [dark, setDark] = useState(true);

  useEffect(() => {
    setDark(document.documentElement.classList.contains("dark"));
  }, []);

  const toggle = () => {
    const next = !dark;
    setDark(next);
    document.documentElement.classList.toggle("dark", next);
    document.cookie = `rv_theme=${next ? "dark" : "light"}; Path=/; Max-Age=31536000; SameSite=Lax`;
  };

  return (
    <button
      type="button"
      onClick={toggle}
      aria-label="Toggle color theme"
      title={dark ? "Switch to warm paper light mode" : "Switch to obsidian dark mode"}
      className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-stone-200/90 bg-white/80 text-stone-600 transition hover:border-stone-300 hover:bg-white hover:text-stone-900 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-zinc-400 dark:hover:border-white/[0.15] dark:hover:bg-white/[0.07] dark:hover:text-zinc-100"
    >
      {dark ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
    </button>
  );
}
