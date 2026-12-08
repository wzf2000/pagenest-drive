// Unit tests for Markdown outline extraction and reading-time estimation.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./markdownOutline.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const exported = {};
new Function("exports", compiled)(exported);

const { extractMarkdownOutline, estimateReadingStats, stripInlineMarkdown } = exported;

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("extractMarkdownOutline parses headings while skipping fenced code blocks", () => {
  const md = [
    "# PageNest Editorial Guide",
    "",
    "```bash",
    "# Not a heading inside code fence",
    "echo hello",
    "```",
    "",
    "## **Core** [Principles](https://example.com) ###",
    "~~~markdown",
    "### Also ignored",
    "~~~",
    "### Repeated Section",
    "### Repeated Section",
    "#### `Inline Code` Title",
  ].join("\n");

  const outline = extractMarkdownOutline(md);
  assert.equal(outline.length, 5);
  assert.deepEqual(
    outline.map((item) => ({ level: item.level, text: item.text, occ: item.occurrenceIndex })),
    [
      { level: 1, text: "PageNest Editorial Guide", occ: 0 },
      { level: 2, text: "Core Principles", occ: 0 },
      { level: 3, text: "Repeated Section", occ: 0 },
      { level: 3, text: "Repeated Section", occ: 1 },
      { level: 4, text: "Inline Code Title", occ: 0 },
    ],
  );
  assert.equal(outline[2].slug, "repeated-section");
  assert.equal(outline[3].slug, "repeated-section-1");
});

run("stripInlineMarkdown cleans links, emphasis, code spans, and trailing hashes", () => {
  assert.equal(stripInlineMarkdown("See **Guide** on `API` at [Docs](https://example.test) ##"), "See Guide on API at Docs");
});

run("estimateReadingStats handles empty, English, and CJK text", () => {
  assert.deepEqual(estimateReadingStats("   "), { words: 0, cjkChars: 0, minutes: 0 });

  const en = Array.from({ length: 440 }, () => "word").join(" ");
  const enStats = estimateReadingStats(en);
  assert.equal(enStats.words, 440);
  assert.equal(enStats.cjkChars, 0);
  assert.equal(enStats.minutes, 2);

  const zh = "静夜思床前明月光".repeat(90); // 720 CJK chars -> ~2 min
  const zhStats = estimateReadingStats(zh);
  assert.equal(zhStats.cjkChars, 720);
  assert.equal(zhStats.minutes, 2);
});

console.log(
  JSON.stringify({
    scope: "Markdown outline extractor and reading stats unit tests",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
