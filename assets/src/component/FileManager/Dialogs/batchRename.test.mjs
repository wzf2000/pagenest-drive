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

const { buildBatchRenamePlan, renderRenameTemplate } = loadTsModule("./batchRename.ts");

test("renderRenameTemplate expands date and padded sequence placeholders", () => {
  const dt = new Date(2026, 11, 9, 10, 0, 0);
  assert.equal(renderRenameTemplate("{YYYY}-{MM}-{DD}_{001}_{n}", 7, "draft", "md", dt), "2026-12-09_007_7");
  assert.equal(renderRenameTemplate("{01}-{name}", 12, "note", "txt", dt), "12-note");
});

test("buildBatchRenamePlan applies regex find/replace, prefix/suffix, and preserves extension", () => {
  const fixedNow = new Date(2026, 11, 9, 10, 0, 0);
  const files = [
    { id: "1", name: "IMG_001 raw.png", path: "cloudreve://my/IMG_001 raw.png", type: 0 },
    { id: "2", name: "IMG_002 raw.png", path: "cloudreve://my/IMG_002 raw.png", type: 0 },
    { id: "3", name: "Raw Folder", path: "cloudreve://my/Raw Folder", type: 1 },
  ];

  const plan = buildBatchRenamePlan(
    files,
    {
      find: "\\s*raw$",
      replace: "",
      useRegex: true,
      caseSensitive: false,
      prefix: "{YYYY}{MM}{DD}_",
      suffix: "_{001}",
      preserveExtension: true,
      startNumber: 1,
      step: 1,
      dateSource: "now",
    },
    ["IMG_001 raw.png", "IMG_002 raw.png", "Raw Folder", "other.txt"],
    fixedNow,
  );

  assert.equal(plan.regexError, undefined);
  assert.equal(plan.conflictCount, 0);
  assert.equal(plan.invalidCount, 0);
  assert.equal(plan.changedCount, 3);
  assert.equal(plan.items[0].newName, "20261209_IMG_001_001.png");
  assert.equal(plan.items[1].newName, "20261209_IMG_002_002.png");
  assert.equal(plan.items[2].newName, "20261209_Raw Folder_003");
});

test("buildBatchRenamePlan detects duplicates, sibling collisions, illegal names, and resolves chain ordering", () => {
  const fixedNow = new Date(2026, 11, 9, 10, 0, 0);

  // Chain rename: a.md -> b.md and b.md -> c.md must execute b.md -> c.md first!
  const chainPlan = buildBatchRenamePlan(
    [
      { id: "1", name: "a.md", path: "cloudreve://my/a.md", type: 0 },
      { id: "2", name: "b.md", path: "cloudreve://my/b.md", type: 0 },
    ],
    {
      find: ".*",
      replace: "{n}",
      useRegex: true,
      caseSensitive: true,
      prefix: "",
      suffix: "",
      preserveExtension: true,
      startNumber: 1,
      step: 1,
      dateSource: "now",
    },
    ["a.md", "b.md"],
    fixedNow,
  );
  // Wait: a.md -> 1.md, b.md -> 2.md; test real chain a->b, b->c via replacement mapping:
  assert.equal(chainPlan.conflictCount, 0);

  const chainPlan2 = buildBatchRenamePlan(
    [
      { id: "1", name: "a.md", path: "cloudreve://my/a.md", type: 0 },
      { id: "2", name: "b.md", path: "cloudreve://my/b.md", type: 0 },
    ],
    {
      find: "a",
      replace: "b",
      useRegex: false,
      caseSensitive: true,
      prefix: "",
      suffix: "",
      preserveExtension: true,
      startNumber: 1,
      step: 1,
      dateSource: "now",
    },
    ["a.md", "b.md"],
    fixedNow,
  );
  // Both resolve to b.md -> duplicate_target conflict!
  assert.equal(chainPlan2.conflictCount, 1);
  assert.equal(chainPlan2.items[0].status, "conflict");
  assert.equal(chainPlan2.items[0].error, "duplicate_target");

  // Sibling collision & illegal character detection
  const conflictPlan = buildBatchRenamePlan(
    [
      { id: "1", name: "doc1.md", path: "cloudreve://my/doc1.md", type: 0 },
      { id: "2", name: "doc2.md", path: "cloudreve://my/doc2.md", type: 0 },
    ],
    {
      find: "doc1",
      replace: "taken",
      useRegex: false,
      caseSensitive: false,
      prefix: "",
      suffix: "bad:name",
      preserveExtension: true,
      startNumber: 1,
      step: 1,
      dateSource: "now",
    },
    ["doc1.md", "doc2.md", "takenbad:name.md"],
    fixedNow,
  );
  assert.equal(conflictPlan.invalidCount, 2);
  assert.equal(conflictPlan.items[0].error, "illegal_chars");

  // Direct sibling collision without illegal chars
  const siblingPlan = buildBatchRenamePlan(
    [{ id: "1", name: "doc1.md", path: "cloudreve://my/doc1.md", type: 0 }],
    {
      find: "doc1",
      replace: "existing",
      useRegex: false,
      caseSensitive: false,
      prefix: "",
      suffix: "",
      preserveExtension: true,
      startNumber: 1,
      step: 1,
      dateSource: "now",
    },
    ["doc1.md", "existing.md"],
    fixedNow,
  );
  assert.equal(siblingPlan.conflictCount, 1);
  assert.equal(siblingPlan.items[0].error, "existing_sibling");

  // Topological chain: note1.md -> note2.md, note2.md -> note3.md
  const topoPlan = buildBatchRenamePlan(
    [
      { id: "1", name: "1.md", path: "cloudreve://my/1.md", type: 0 },
      { id: "2", name: "2.md", path: "cloudreve://my/2.md", type: 0 },
    ],
    {
      find: "^(\\d+)$",
      replace: "{n}",
      useRegex: true,
      caseSensitive: false,
      prefix: "",
      suffix: "",
      preserveExtension: true,
      startNumber: 2,
      step: 1,
      dateSource: "now",
    },
    ["1.md", "2.md"],
    fixedNow,
  );
  assert.equal(topoPlan.conflictCount, 0);
  assert.equal(topoPlan.executionOrder[0].oldName, "2.md");
  assert.equal(topoPlan.executionOrder[0].newName, "3.md");
  assert.equal(topoPlan.executionOrder[1].oldName, "1.md");
  assert.equal(topoPlan.executionOrder[1].newName, "2.md");
});
