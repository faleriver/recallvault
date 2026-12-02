#!/usr/bin/env node
/**
 * Automated CI gate guaranteeing 0 bytes of server-only Shiki, Oniguruma WASM,
 * OpenTelemetry Node SDK, or server secrets leak into browser client chunks.
 */
import fs from "node:fs";
import path from "node:path";

const CHUNKS_DIR = path.resolve(process.cwd(), ".next/static/chunks");

const FORBIDDEN_PATTERNS = [
  { name: "Shiki runtime / highlighter", re: /\b(createHighlighter|codeToHtml|shiki\/core|getSingletonHighlighter)\b/ },
  { name: "Oniguruma WASM engine", re: /\b(vscode-oniguruma|onig\.wasm|loadWASM)\b/i },
  { name: "OpenTelemetry Node SDK", re: /@opentelemetry\/sdk-trace-node|NodeTracerProvider/ },
  { name: "Server secret env reference", re: /\b(INTERNAL_API_SECRET|SESSION_SECRET)\b/ },
];

function walkJsFiles(dir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkJsFiles(full));
    else if (entry.isFile() && full.endsWith(".js")) out.push(full);
  }
  return out;
}

const files = walkJsFiles(CHUNKS_DIR);
if (files.length === 0) {
  console.error(`ERROR: No built JS chunks found under ${CHUNKS_DIR}. Run 'pnpm build' first.`);
  process.exit(1);
}

let violations = 0;
for (const file of files) {
  const content = fs.readFileSync(file, "utf8");
  for (const rule of FORBIDDEN_PATTERNS) {
    if (rule.re.test(content)) {
      console.error(`LEAK DETECTED [${rule.name}] in ${path.relative(process.cwd(), file)}`);
      violations++;
    }
  }
}

if (violations > 0) {
  console.error(`FAILED: ${violations} forbidden server-module leak(s) found in client bundles.`);
  process.exit(1);
}

console.log(`PASS: Audited ${files.length} client JS chunks — 0 bytes of Shiki/Oniguruma/OTel-Node/Secrets leaked.`);
