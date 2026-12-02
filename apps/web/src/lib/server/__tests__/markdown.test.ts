import { describe, expect, it } from "vitest";
import { renderSanitizedMarkdownWithShiki } from "../markdown";

describe("server-side RSC Shiki markdown sanitization", () => {
  it("neutralizes raw HTML script/event-handler injections and javascript: URLs", async () => {
    const hostile = [
      '# Title <script>alert("xss")</script>',
      "",
      'Click [evil](javascript:alert(1)) or <img src=x onerror="alert(2)" />.',
      "",
      "Safe [RecallVault](https://github.com/faleriver/recallvault).",
    ].join("\n");

    const html = await renderSanitizedMarkdownWithShiki(hostile);
    expect(html).not.toContain("<script>");
    expect(html).not.toContain("<img ");
    expect(html).not.toContain('href="javascript:');
    expect(html).toContain("&lt;script&gt;");
    expect(html).toContain('href="https://github.com/faleriver/recallvault"');
    expect(html).toContain('rel="noopener noreferrer"');
  });

  it("highlights fenced code blocks with dual-theme Shiki markup server-side", async () => {
    const md = [
      "```go",
      "package main",
      'func main() { println("ok") }',
      "```",
    ].join("\n");

    const html = await renderSanitizedMarkdownWithShiki(md);
    expect(html).toContain("rv-shiki-block");
    expect(html).toContain("shiki");
    expect(html).toContain("--shiki-dark");
    expect(html).toContain("println");
  });
});
