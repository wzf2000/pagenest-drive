import assert from "node:assert/strict";
import fs from "node:fs";
import Module from "node:module";
import path from "node:path";
import test from "node:test";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(tsPath) {
  const resolved = path.resolve(tsPath);
  const source = fs.readFileSync(resolved, "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
      esModuleInterop: true,
    },
  });
  const mod = new Module(resolved);
  mod.filename = resolved;
  mod.paths = Module._nodeModulePaths(path.dirname(resolved));
  mod._compile(outputText, resolved);
  return mod.exports;
}

const {
  selectKeepNewest,
  selectKeepOldest,
  selectAllExceptInGroup,
  toggleDuplicateSelection,
  computeDuplicateSelectionStats,
} = loadTsModule("assets/src/component/Pages/Duplicates/duplicateSelectionLogic.ts");

const sampleGroups = [
  {
    content_sha256: "hash_alpha",
    size: 1024,
    storage_policy_id: "p1",
    file_count: 3,
    distinct_entities: 1,
    reclaimable_bytes: 2048,
    files: [
      {
        id: "f_oldest",
        name: "draft-1.pdf",
        path: "cloudreve://my/draft-1.pdf",
        size: 1024,
        created_at: "2026-01-01T10:00:00Z",
        updated_at: "2026-01-02T10:00:00Z",
        primary_entity: "e1",
        policy_id: "p1",
      },
      {
        id: "f_middle",
        name: "draft-2.pdf",
        path: "cloudreve://my/draft-2.pdf",
        size: 1024,
        created_at: "2026-01-05T10:00:00Z",
        updated_at: "2026-01-05T10:00:00Z",
        primary_entity: "e1",
        policy_id: "p1",
      },
      {
        id: "f_newest",
        name: "final.pdf",
        path: "cloudreve://my/Archive/final.pdf",
        size: 1024,
        created_at: "2026-01-03T10:00:00Z",
        updated_at: "2026-01-10T10:00:00Z",
        primary_entity: "e1",
        policy_id: "p1",
      },
    ],
  },
];

test("selectKeepNewest keeps latest updated copy and selects redundant copies", () => {
  const selected = selectKeepNewest(sampleGroups);
  assert.deepEqual([...selected].sort(), ["f_middle", "f_oldest"]);
  const stats = computeDuplicateSelectionStats(sampleGroups, selected);
  assert.equal(stats.selectedCount, 2);
  assert.equal(stats.selectedBytes, 2048);
  assert.deepEqual(stats.allCopiesSelectedHashes, []);
});

test("selectKeepOldest keeps earliest created copy and selects newer copies", () => {
  const selected = selectKeepOldest(sampleGroups);
  assert.deepEqual([...selected].sort(), ["f_middle", "f_newest"]);
});

test("computeDuplicateSelectionStats flags groups where every copy is selected", () => {
  let selected = selectKeepNewest(sampleGroups);
  selected = toggleDuplicateSelection(selected, "f_newest");
  const stats = computeDuplicateSelectionStats(sampleGroups, selected);
  assert.equal(stats.selectedCount, 3);
  assert.equal(stats.selectedBytes, 3072);
  assert.deepEqual(stats.allCopiesSelectedHashes, ["hash_alpha"]);

  const reverted = selectAllExceptInGroup(selected, sampleGroups[0], "f_middle");
  assert.equal(reverted.has("f_middle"), false);
  assert.equal(reverted.has("f_newest"), true);
  assert.equal(reverted.has("f_oldest"), true);
});
