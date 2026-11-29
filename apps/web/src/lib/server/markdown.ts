import { codeToHtml } from "shiki";

const SUPPORTED_LANGS = new Set([
  "go",
  "python",
  "py",
  "sql",
  "ts",
  "tsx",
  "typescript",
  "js",
  "jsx",
  "javascript",
  "bash",
  "sh",
  "yaml",
  "yml",
  "json",
  "protobuf",
  "proto",
  "dockerfile",
  "markdown",
  "md",
  "html",
  "css",
  "text",
]);

function escapeHtml(raw: string): string {
  return raw
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

function renderInline(line: string): string {
  const escaped = escapeHtml(line);
  // Inline code `...` with crisp contrast in both light & dark modes
  const withCode = escaped.replace(
    /`([^`]+)`/g,
    '<code class="rounded-md border border-stone-200/90 bg-stone-100 px-1.5 py-0.5 font-mono text-[0.84em] text-stone-800 dark:border-white/[0.09] dark:bg-white/[0.06] dark:text-sky-300">$1</code>',
  );
  // Bold **...**
  const withBold = withCode.replace(
    /\*\*([^*]+)\*\*/g,
    '<strong class="font-semibold text-stone-900 dark:text-zinc-100">$1</strong>',
  );
  // Safe http/https markdown links [label](https://...)
  return withBold.replace(
    /\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g,
    '<a href="$2" target="_blank" rel="noopener noreferrer" class="text-sky-600 underline decoration-sky-500/40 underline-offset-4 transition hover:text-sky-500 dark:text-sky-400 dark:hover:text-sky-300">$1</a>',
  );
}

/**
 * Strictly server-side sanitized Markdown renderer with Shiki syntax highlighting.
 * Runs exclusively in React Server Components so 0 KB of Shiki or grammar tables ship to the browser.
 */
export async function renderSanitizedMarkdownWithShiki(markdown: string): Promise<string> {
  if (!markdown.trim()) {
    return "";
  }

  const lines = markdown.replaceAll("\r\n", "\n").split("\n");
  const blocks: string[] = [];
  let inCodeFence = false;
  let fenceLang = "text";
  let fenceLines: string[] = [];
  let paraLines: string[] = [];
  let listItems: string[] = [];
  let quoteLines: string[] = [];

  const flushParagraph = () => {
    if (paraLines.length === 0) return;
    const text = paraLines.map(renderInline).join("<br />");
    blocks.push(`<p class="text-[15px] leading-[1.8] text-stone-700 dark:text-zinc-300">${text}</p>`);
    paraLines = [];
  };

  const flushList = () => {
    if (listItems.length === 0) return;
    const itemsHtml = listItems
      .map(
        (item) =>
          `<li class="text-[15px] leading-[1.75] text-stone-700 marker:text-stone-400 dark:text-zinc-300 dark:marker:text-zinc-500">${renderInline(item)}</li>`,
      )
      .join("");
    blocks.push(`<ul class="list-disc space-y-1.5 pl-6">${itemsHtml}</ul>`);
    listItems = [];
  };

  const flushQuote = () => {
    if (quoteLines.length === 0) return;
    const text = quoteLines.map(renderInline).join("<br />");
    blocks.push(
      `<blockquote class="my-4 rounded-r-lg border-l-2 border-sky-500/70 bg-sky-500/[0.04] px-4 py-3 text-[14px] leading-relaxed text-stone-600 dark:bg-sky-400/[0.05] dark:text-zinc-300">${text}</blockquote>`,
    );
    quoteLines = [];
  };

  for (const line of lines) {
    const trimmed = line.trim();
    if (trimmed.startsWith("```")) {
      if (!inCodeFence) {
        flushParagraph();
        flushList();
        flushQuote();
        inCodeFence = true;
        const langCandidate = trimmed.slice(3).trim().toLowerCase().split(/\s+/)[0] || "text";
        fenceLang = SUPPORTED_LANGS.has(langCandidate) ? langCandidate : "text";
        fenceLines = [];
      } else {
        const code = fenceLines.join("\n");
        const langBadge = escapeHtml(fenceLang);
        try {
          const highlighted = await codeToHtml(code, {
            lang: fenceLang,
            themes: {
              light: "github-light-default",
              dark: "github-dark-default",
            },
          });
          blocks.push(
            `<div class="rv-shiki-block my-5 overflow-hidden rounded-xl border border-stone-200/90 shadow-xs dark:border-white/[0.08]"><div class="flex items-center justify-between border-b border-stone-200/80 bg-stone-100/80 px-3.5 py-1.5 font-mono text-[11px] text-stone-500 dark:border-white/[0.06] dark:bg-white/[0.03] dark:text-zinc-400"><span>${langBadge}</span><span class="text-[10px] opacity-70">Shiki RSC</span></div>${highlighted}</div>`,
          );
        } catch {
          blocks.push(
            `<pre class="my-5 overflow-x-auto rounded-xl border border-white/[0.08] bg-zinc-950 p-4 font-mono text-xs text-zinc-200"><code>${escapeHtml(code)}</code></pre>`,
          );
        }
        inCodeFence = false;
        fenceLines = [];
      }
      continue;
    }

    if (inCodeFence) {
      fenceLines.push(line);
      continue;
    }

    if (trimmed === "") {
      flushParagraph();
      flushList();
      flushQuote();
      continue;
    }

    if (trimmed.startsWith("> ")) {
      flushParagraph();
      flushList();
      quoteLines.push(trimmed.slice(2));
      continue;
    }

    if (trimmed.startsWith("### ")) {
      flushParagraph();
      flushList();
      flushQuote();
      blocks.push(
        `<h3 class="mt-7 mb-2 text-base font-semibold tracking-[-0.015em] text-stone-900 dark:text-zinc-100">${renderInline(trimmed.slice(4))}</h3>`,
      );
      continue;
    }
    if (trimmed.startsWith("## ")) {
      flushParagraph();
      flushList();
      flushQuote();
      blocks.push(
        `<h2 class="mt-8 mb-3 text-lg font-semibold tracking-[-0.02em] text-stone-900 dark:text-zinc-50">${renderInline(trimmed.slice(3))}</h2>`,
      );
      continue;
    }
    if (trimmed.startsWith("# ")) {
      flushParagraph();
      flushList();
      flushQuote();
      blocks.push(
        `<h1 class="mt-5 mb-3 text-xl font-semibold tracking-[-0.02em] text-stone-900 dark:text-zinc-50">${renderInline(trimmed.slice(2))}</h1>`,
      );
      continue;
    }
    if (trimmed.startsWith("- ") || trimmed.startsWith("* ")) {
      flushParagraph();
      flushQuote();
      listItems.push(trimmed.slice(2));
      continue;
    }

    flushList();
    flushQuote();
    paraLines.push(line);
  }

  flushParagraph();
  flushList();
  flushQuote();

  // Unclosed code fence fallback
  if (inCodeFence && fenceLines.length > 0) {
    blocks.push(
      `<pre class="my-5 overflow-x-auto rounded-xl border border-white/[0.08] bg-zinc-950 p-4 font-mono text-xs text-zinc-200"><code>${escapeHtml(fenceLines.join("\n"))}</code></pre>`,
    );
  }

  return blocks.join("\n");
}
