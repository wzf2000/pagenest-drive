import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./searchSyntax.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const mod = {};
new Function("exports", compiled)(mod);

const {
  parseSearchSyntax,
  hasActiveSyntaxFilters,
  removeSyntaxChip,
  insertSyntaxSnippet,
} = mod;

test("parseSearchSyntax mirrors Go parser across mixed tokens and aliases", () => {
  const raw = 'attention ext:pdf,MD in:"/My Research" is:starred size:>10mb size:<500mb after:2026-01-01 before:2026-12';
  const parsed = parseSearchSyntax(raw);
  assert.equal(parsed.keywords, "attention");
  assert.deepEqual(parsed.ext, ["pdf", "md"]);
  assert.equal(parsed.inPath, "/My Research");
  assert.equal(parsed.starred, true);
  assert.equal(parsed.minSize, 10 * 1024 * 1024 + 1);
  assert.equal(parsed.maxSize, 500 * 1024 * 1024 - 1);
  assert.equal(parsed.after, "2026-01-01");
  assert.equal(parsed.before, "2026-12");
  assert.equal(parsed.chips.length, 7);
  assert.equal(hasActiveSyntaxFilters(parsed), true);
});

test("rejects traversal, vault paths, invalid dates, and malformed extensions", () => {
  const parsed = parseSearchSyntax("ext:pdf;DROP in:/../etc in:/vault/a after:2026-02-30 size:huge");
  assert.equal(hasActiveSyntaxFilters(parsed), false);
  assert.equal(parsed.chips.length, 0);
  assert.ok(parsed.keywords.includes("ext:pdf;DROP"));
  assert.ok(parsed.keywords.includes("in:/vault/a"));
});

test("removeSyntaxChip and insertSyntaxSnippet update query cleanly", () => {
  const raw = "attention ext:pdf starred:true";
  const parsed = parseSearchSyntax(raw);
  const removed = removeSyntaxChip(raw, parsed.chips[0]);
  assert.equal(removed, "attention starred:true");
  assert.equal(insertSyntaxSnippet("", "ext:pdf"), "ext:pdf ");
  assert.equal(insertSyntaxSnippet("attention", "ext:pdf"), "attention ext:pdf ");
  assert.equal(insertSyntaxSnippet("attention ext:pdf", "ext:pdf"), "attention ext:pdf ");
});
