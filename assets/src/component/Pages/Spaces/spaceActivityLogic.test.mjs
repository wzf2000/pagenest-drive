import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadModule() {
  const fullPath = path.resolve("assets/src/component/Pages/Spaces/spaceActivityLogic.ts");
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

test("SPACE_ACTIVITY_FILTERS covers key space events", () => {
  const { SPACE_ACTIVITY_FILTERS } = loadModule();
  for (const key of ["all", "upload", "folder_create", "rename", "delete", "member_change", "comment", "space_update"]) {
    assert.ok(SPACE_ACTIVITY_FILTERS.includes(key));
  }
});

test("formatActivityDetail and activityToneColor return stable UI summaries", () => {
  const { formatActivityDetail, activityToneColor } = loadModule();
  assert.equal(formatActivityDetail("rename", { old_name: "a.txt", new_name: "b.txt" }), "a.txt → b.txt");
  assert.equal(formatActivityDetail("member_change", { operation: "add", role: "editor" }), "add · editor");
  assert.equal(formatActivityDetail("upload", null), "");
  assert.equal(activityToneColor("delete"), "error");
  assert.equal(activityToneColor("upload"), "success");
  assert.equal(activityToneColor("comment"), "info");
});
