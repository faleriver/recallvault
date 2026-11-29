import type { Metadata } from "next";
import { cookies } from "next/headers";
import "./globals.css";

export const metadata: Metadata = {
  title: "RecallVault — Local-First Multimodal Fragment Vault",
  description:
    "Privacy-first, zero-manual-organization personal fragment memory & anti-rot knowledge vault.",
};

export default async function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  const cookieStore = await cookies();
  const theme = cookieStore.get("rv_theme")?.value;
  const isDark = theme !== "light";

  return (
    <html lang="en" className={isDark ? "dark" : ""} suppressHydrationWarning>
      <body className="rv-canvas-bg min-h-screen text-stone-900 antialiased selection:bg-sky-500/20 selection:text-sky-700 dark:text-zinc-100 dark:selection:bg-sky-400/25 dark:selection:text-sky-200">
        {children}
      </body>
    </html>
  );
}
