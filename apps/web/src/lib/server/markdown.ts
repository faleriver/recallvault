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
  // Inline code `...`
  const withCode = escaped.replace(
    /`([^`]+)`/g,
    '<code class="rounded bg-zinc-800/80 px-1.5 py-0.5 font-mono text-[0.85em] text-indigo-300 dark:bg-zinc-800/80">$1</code>',
  );
  // Bold **...**
  const withBold = withCode.replace(/\*\*([^*]+)\*\*/g, '<strong class="font-semibold">$1</strong>');
  // Safe http/https markdown links [label](https://...)
  return withBold.replace(
    /\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g,
    '<a href="$2" target="_blank" rel="noopener noreferrer" class="text-indigo-400 underline underline-offset-4 hover:text-indigo-300">$1</a>',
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

  const flushParagraph = () => {
    if (paraLines.length === 0) return;
    const text = paraLines.map(renderInline).join("<br />");
    blocks.push(`<p class="leading-7 text-zinc-700 dark:text-zinc-300">${text}</p>`);
    paraLines = [];
  };

  const flushList = () => {
    if (listItems.length === 0) return;
    const itemsHtml = listItems
      .map((item) => `<li class="leading-7 text-zinc-700 dark:text-zinc-300">${renderInline(item)}</li>`)
      .join("");
    blocks.push(`<ul class="list-disc space-y-1 pl-6">${itemsHtml}</ul>`);
    listItems = [];
  };

  for (const line of lines) {
    const trimmed = line.trim();
    if (trimmed.startsWith("```")) {
      if (!inCodeFence) {
        flushParagraph();
        flushList();
        inCodeFence = true;
        const langCandidate = trimmed.slice(3).trim().toLowerCase().split(/\s+/)[0] || "text";
        fenceLang = SUPPORTED_LANGS.has(langCandidate) ? langCandidate : "text";
        fenceLines = [];
      } else {
        const code = fenceLines.join("\n");
        try {
          const highlighted = await codeToHtml(code, {
            lang: fenceLang,
            themes: {
              light: "github-light-default",
              dark: "github-dark-default",
            },
          });
          blocks.push(
            `<div class="rv-shiki-block my-4 overflow-x-auto rounded-lg border border-zinc-200/80 dark:border-zinc-800">${highlighted}</div>`,
          );
        } catch {
          blocks.push(
            `<pre class="my-4 overflow-x-auto rounded-lg border border-zinc-800 bg-zinc-950 p-4 font-mono text-xs text-zinc-200"><code>${escapeHtml(code)}</code></pre>`,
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
      continue;
    }

    if (trimmed.startsWith("### ")) {
      flushParagraph();
      flushList();
      blocks.push(
        `<h3 class="mt-6 mb-2 text-base font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">${renderInline(trimmed.slice(4))}</h3>`,
      );
      continue;
    }
    if (trimmed.startsWith("## ")) {
      flushParagraph();
      flushList();
      blocks.push(
        `<h2 class="mt-7 mb-2 text-lg font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">${renderInline(trimmed.slice(3))}</h2>`,
      );
      continue;
    }
    if (trimmed.startsWith("# ")) {
      flushParagraph();
      flushList();
      blocks.push(
        `<h1 class="mt-4 mb-3 text-xl font-semibold tracking-tight text-zinc-900 dark:text-zinc-100">${renderInline(trimmed.slice(2))}</h1>`,
      );
      continue;
    }
    if (trimmed.startsWith("- ") || trimmed.startsWith("* ")) {
      flushParagraph();
      listItems.push(trimmed.slice(2));
      continue;
    }

    flushList();
    paraLines.push(line);
  }

  flushParagraph();
  flushList();

  // Unclosed code fence fallback
  if (inCodeFence && fenceLines.length > 0) {
    blocks.push(
      `<pre class="my-4 overflow-x-auto rounded-lg border border-zinc-800 bg-zinc-950 p-4 font-mono text-xs text-zinc-200"><code>${escapeHtml(fenceLines.join("\n"))}</code></pre>`,
    );
  }

  return blocks.join("\n");
}
