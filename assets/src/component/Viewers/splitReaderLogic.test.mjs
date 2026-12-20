import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./splitReaderLogic.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const mod = {};
new Function("exports", compiled)(mod);

const {
  clampSplitRatio,
  computeSplitRatioFromPointer,
  deriveReadingNoteFilename,
  isCompanionReadableFileName,
  isCompanionEditableMarkdown,
  filterCompanionDocs,
  readSavedSplitRatio,
  saveSplitRatio,
  buildNewReadingNoteTemplate,
} = mod;

test("clampSplitRatio and computeSplitRatioFromPointer enforce 30%-70% bounds", () => {
  assert.equal(clampSplitRatio(0.1), 0.3);
  assert.equal(clampSplitRatio(0.92), 0.7);
  assert.equal(clampSplitRatio(0.55), 0.55);
  assert.equal(clampSplitRatio(Number.NaN), 0.5);
  assert.equal(computeSplitRatioFromPointer(100, 0, 1000), 0.3);
  assert.equal(computeSplitRatioFromPointer(620, 100, 1000), 0.52);
  assert.equal(computeSplitRatioFromPointer(950, 0, 1000), 0.7);
  assert.equal(computeSplitRatioFromPointer(500, 0, 0), 0.5);
});

test("deriveReadingNoteFilename formats safe note names without double prefix", () => {
  assert.equal(deriveReadingNoteFilename("Attention Is All You Need.pdf"), "Notes - Attention Is All You Need.md");
  assert.equal(deriveReadingNoteFilename("Notes - Draft.md"), "Notes - Draft.md");
  assert.equal(deriveReadingNoteFilename("dir/bad:name?.pdf"), "Notes - bad name.md");
  assert.equal(deriveReadingNoteFilename(""), "Notes - Untitled.md");
  assert.ok(buildNewReadingNoteTemplate("Paper.pdf").includes("# Paper"));
});

test("filterCompanionDocs excludes current file, unsupported types, and deduplicates", () => {
  const docs = [
    { id: "1", name: "current.pdf", path: "cloudreve://my/current.pdf", virtualPath: "/current.pdf" },
    { id: "2", name: "notes.md", path: "cloudreve://my/notes.md", virtualPath: "/Research/notes.md" },
    { id: "2", name: "notes.md", path: "cloudreve://my/notes.md", virtualPath: "/Research/notes.md" },
    { id: "3", name: "photo.jpg", path: "cloudreve://my/photo.jpg", virtualPath: "/photo.jpg" },
    { id: "4", name: "readme.txt", path: "cloudreve://my/readme.txt", virtualPath: "/readme.txt" },
  ];
  assert.equal(isCompanionReadableFileName("notes.md"), true);
  assert.equal(isCompanionReadableFileName("photo.jpg"), false);
  assert.equal(isCompanionEditableMarkdown("notes.mdx"), true);
  assert.equal(isCompanionEditableMarkdown("readme.txt"), false);

  const filtered = filterCompanionDocs(docs, "", "1");
  assert.deepEqual(filtered.map((d) => d.id), ["2", "4"]);
  const searched = filterCompanionDocs(docs, "research", "1");
  assert.deepEqual(searched.map((d) => d.id), ["2"]);
});

test("split ratio persistence round-trips clamped value safely", () => {
  const map = new Map();
  const store = {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => map.set(k, v),
  };
  assert.equal(readSavedSplitRatio(store), 0.5);
  assert.equal(saveSplitRatio(0.88, store), 0.7);
  assert.equal(readSavedSplitRatio(store), 0.7);
});
