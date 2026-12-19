import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadModule() {
  const fullPath = path.resolve("assets/src/component/FileManager/ShareDelivery/reviewLogic.ts");
  const source = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
  }).outputText;
  const mod = { exports: {} };
  const fn = new Function("exports", "module", transpiled);
  fn(mod.exports, mod);
  return mod.exports;
}

test("hasAnyReviewFeature stays false by default for zero noise", () => {
  const { hasAnyReviewFeature } = loadModule();
  assert.equal(hasAnyReviewFeature(undefined), false);
  assert.equal(hasAnyReviewFeature({ allow_review_comments: false, allow_picks: false }), false);
  assert.equal(hasAnyReviewFeature({ allow_review_comments: true }), true);
  assert.equal(hasAnyReviewFeature({ allow_picks: true }), true);
});

test("getOrCreateGuestToken persists opaque token safely", () => {
  const { getOrCreateGuestToken } = loadModule();
  const map = new Map();
  const storage = {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => map.set(k, v),
  };
  const first = getOrCreateGuestToken(storage);
  const second = getOrCreateGuestToken(storage);
  assert.ok(first.length >= 8);
  assert.equal(first, second);
});

test("filterPickedFiles and export helpers produce clean TXT and CSV with formula protection", () => {
  const { filterPickedFiles, buildPickFilenameList, buildPickSummaryCsv } = loadModule();
  const files = [{ id: "1" }, { id: "2" }, { id: "3" }];
  assert.deepEqual(filterPickedFiles(files, new Set(["2"]), false).map((f) => f.id), ["1", "2", "3"]);
  assert.deepEqual(filterPickedFiles(files, new Set(["2"]), true).map((f) => f.id), ["2"]);

  const items = [
    {
      file_id: "f1",
      file_name: "hero-01.jpg",
      pick_count: 2,
      voters: [
        { guest_name: "Client A", note: "=SUM(1,2)", updated_at: "2026-12-19T12:00:00Z" },
      ],
    },
    {
      file_id: "f2",
      file_name: "detail-02.jpg",
      pick_count: 1,
      voters: [
        { guest_name: "Client B", note: "Crisp \"lighting\"", updated_at: "2026-12-19T12:05:00Z" },
      ],
    },
  ];
  assert.equal(buildPickFilenameList(items), "hero-01.jpg\ndetail-02.jpg");
  const csv = buildPickSummaryCsv(items);
  assert.ok(csv.startsWith("\uFEFFfile_name,picks,guest_name,note,updated_at\n"));
  assert.ok(csv.includes('"\'=SUM(1,2)"'));
  assert.ok(csv.includes('"Crisp ""lighting"""'));
});
