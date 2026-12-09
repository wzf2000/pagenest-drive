import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(relUrl) {
  const url = new URL(relUrl, import.meta.url);
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText;
  const mod = { exports: {} };
  new Function("exports", "module", compiled)(mod.exports, mod);
  return mod.exports;
}

const {
  computeLineDiff,
  buildSplitDiffRows,
  buildUnifiedHunks,
  isTextDiffSupported,
  looksLikeBinaryContent,
} = loadTsModule("./versionDiff.ts");

test("isTextDiffSupported and binary detection", () => {
  assert.equal(isTextDiffSupported("notes.md"), true);
  assert.equal(isTextDiffSupported("main.go"), true);
  assert.equal(isTextDiffSupported("Dockerfile"), true);
  assert.equal(isTextDiffSupported("archive.zip"), false);
  assert.equal(isTextDiffSupported("photo.png"), false);

  assert.equal(looksLikeBinaryContent(new Uint8Array([65, 66, 67])), false);
  assert.equal(looksLikeBinaryContent(new Uint8Array([65, 0, 67])), true);
});

test("computeLineDiff produces minimal LCS diff with accurate stats and line numbers", () => {
  const oldText = ["# Title", "alpha", "beta", "gamma", "tail"].join("\n");
  const newText = ["# Title", "alpha", "beta-updated", "inserted", "gamma", "tail"].join("\n");

  const res = computeLineDiff(oldText, newText);
  assert.equal(res.truncated, false);
  assert.deepEqual(res.stats, { additions: 2, deletions: 1, unchanged: 4 });

  assert.deepEqual(
    res.rows.map((r) => [r.kind, r.oldLineNumber, r.newLineNumber, r.text]),
    [
      ["equal", 1, 1, "# Title"],
      ["equal", 2, 2, "alpha"],
      ["delete", 3, null, "beta"],
      ["insert", null, 3, "beta-updated"],
      ["insert", null, 4, "inserted"],
      ["equal", 4, 5, "gamma"],
      ["equal", 5, 6, "tail"],
    ],
  );
});

test("buildSplitDiffRows aligns deletions and insertions side-by-side", () => {
  const res = computeLineDiff("a\nb\nc\n", "a\nx\ny\nc\n");
  const split = buildSplitDiffRows(res.rows);
  assert.equal(split.length, 4);
  assert.equal(split[0].left.text, "a");
  assert.equal(split[0].right.text, "a");
  assert.equal(split[1].left.kind, "delete");
  assert.equal(split[1].left.text, "b");
  assert.equal(split[1].right.kind, "insert");
  assert.equal(split[1].right.text, "x");
  assert.equal(split[2].left, null);
  assert.equal(split[2].right.kind, "insert");
  assert.equal(split[2].right.text, "y");
  assert.equal(split[3].left.text, "c");
});

test("buildUnifiedHunks collapses distant unchanged lines", () => {
  const oldLines = Array.from({ length: 20 }, (_, i) => `line-${i + 1}`);
  const newLines = [...oldLines];
  newLines[1] = "line-2-edited";
  newLines[18] = "line-19-edited";

  const diff = computeLineDiff(oldLines.join("\n"), newLines.join("\n"));
  const hunks = buildUnifiedHunks(diff.rows, 2);
  const headers = hunks.filter((h) => h.type === "header");
  assert.equal(headers.length, 2);
  assert.equal(headers[0].label, "@@ -1,4 +1,4 @@");
  assert.equal(headers[1].label, "@@ -17,4 +17,4 @@");

  const identical = computeLineDiff("same\n", "same\n");
  assert.deepEqual(buildUnifiedHunks(identical.rows, 3), []);
});
