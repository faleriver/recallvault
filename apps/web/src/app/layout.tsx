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
      <body className="min-h-screen bg-zinc-50 text-zinc-900 antialiased transition-colors dark:bg-[#0A0B0E] dark:text-zinc-100">
        {children}
      </body>
    </html>
  );
}
