// Unit tests for reading progress persistence, legacy EPUB fallback, and bookshelf recents.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./readingProgress.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const exported = {};
new Function("exports", compiled)(exported);

const {
  clampProgressPercent,
  normalizeReadingProgress,
  readReadingProgress,
  writeReadingProgress,
  formatReadingProgressBadge,
  getRecentReadingEntries,
  getLegacyEpubLocationKey,
} = exported;

const createMemoryStorage = () => {
  const map = new Map();
  return {
    get: (k) => map.get(k),
    set: (k, v) => map.set(k, v),
    raw: map,
  };
};

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("clampProgressPercent bounds invalid and out-of-range inputs", () => {
  assert.equal(clampProgressPercent(NaN), 0);
  assert.equal(clampProgressPercent(-5), 0);
  assert.equal(clampProgressPercent(42.6), 43);
  assert.equal(clampProgressPercent(180), 100);
});

run("PDF progress calculates percent from page and totalPages and persists cleanly", () => {
  const store = createMemoryStorage();
  const saved = writeReadingProgress(store, "pdf-1", {
    kind: "pdf",
    page: 12,
    totalPages: 48,
    percent: 0,
    updatedAt: 1700000001000,
  });

  assert.equal(saved.percent, 25);
  assert.equal(saved.page, 12);
  assert.equal(readReadingProgress(store, "pdf-1").page, 12);
  assert.equal(formatReadingProgressBadge(saved), "12 / 48 (25%)");
});

run("EPUB progress writes both structured record and legacy book_location fallback", () => {
  const store = createMemoryStorage();
  writeReadingProgress(store, "epub-1", {
    kind: "epub",
    cfi: "epubcfi(/6/8!/4/2/1:0)",
    percent: 44,
    chapterTitle: "Chapter 4",
    updatedAt: 1700000002000,
  });

  assert.equal(store.get(getLegacyEpubLocationKey("epub-1")), "epubcfi(/6/8!/4/2/1:0)");
  assert.equal(formatReadingProgressBadge(readReadingProgress(store, "epub-1")), "44% · Chapter 4");

  // Legacy-only fallback
  const legacyStore = createMemoryStorage();
  legacyStore.set(getLegacyEpubLocationKey("epub-legacy"), "epubcfi(/6/2!/4)");
  const legacy = readReadingProgress(legacyStore, "epub-legacy");
  assert.equal(legacy.kind, "epub");
  assert.equal(legacy.cfi, "epubcfi(/6/2!/4)");
});

run("Markdown progress clamps scrollRatio and formats badge", () => {
  const store = createMemoryStorage();
  const saved = writeReadingProgress(store, "md-1", {
    kind: "markdown",
    scrollRatio: 1.4,
    percent: 68,
    headingText: "Architecture",
    updatedAt: 1700000003000,
  });

  assert.equal(saved.scrollRatio, 1);
  assert.equal(formatReadingProgressBadge(saved), "68% · Architecture");
  assert.equal(normalizeReadingProgress({ kind: "invalid", percent: 10 }), null);
});

run("getRecentReadingEntries sorts by updatedAt descending and respects limit", () => {
  const store = createMemoryStorage();
  const files = [
    { id: "a", name: "a.md", path: "cloudreve://my/a.md", type: 0 },
    { id: "b", name: "b.pdf", path: "cloudreve://my/b.pdf", type: 0 },
    { id: "c", name: "c.epub", path: "cloudreve://my/c.epub", type: 0 },
    { id: "d", name: "d.md", path: "cloudreve://my/d.md", type: 0 },
  ];

  writeReadingProgress(store, "a", { kind: "markdown", percent: 20, updatedAt: 100 });
  writeReadingProgress(store, "b", { kind: "pdf", page: 4, totalPages: 10, percent: 40, updatedAt: 300 });
  writeReadingProgress(store, "c", { kind: "epub", cfi: "epubcfi(/6/2)", percent: 15, updatedAt: 200 });

  const recents = getRecentReadingEntries(files, store, 2);
  assert.deepEqual(
    recents.map((r) => r.file.id),
    ["b", "c"],
  );
});

console.log(
  JSON.stringify({
    scope: "Reading progress persistence, legacy compatibility, and recent shelf unit tests",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
