import assert from "node:assert/strict";
import fs from "node:fs";
import Module from "node:module";
import path from "node:path";
import test from "node:test";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(tsPath, cache = new Map()) {
  const resolved = path.resolve(tsPath);
  if (cache.has(resolved)) {
    return cache.get(resolved).exports;
  }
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
  cache.set(resolved, mod);
  mod._compile(outputText, resolved);
  return mod.exports;
}

const {
  canBrowseSpace,
  canEditSpaceFiles,
  canManageSpace,
  canRemoveOrDemoteSpaceMember,
  normalizeSpaceSlugDraft,
  buildSpaceQuotaPercent,
} = loadTsModule("assets/src/component/Pages/Spaces/spaceLogic.ts");

test("shared space role matrix gates browse, write, archive, and management actions", () => {
  assert.equal(canBrowseSpace("viewer"), true);
  assert.equal(canEditSpaceFiles("viewer", false), false);
  assert.equal(canManageSpace("viewer"), false);

  assert.equal(canEditSpaceFiles("editor", false), true);
  assert.equal(canEditSpaceFiles("editor", true), false); // archived lock
  assert.equal(canManageSpace("editor"), false);

  assert.equal(canEditSpaceFiles("manager", false), true);
  assert.equal(canEditSpaceFiles("manager", true), false);
  assert.equal(canManageSpace("manager"), true);
});

test("last manager protection blocks demoting or removing sole manager", () => {
  const singleMgr = [
    { user_id: "u1", role: "manager" },
    { user_id: "u2", role: "editor" },
  ];
  assert.equal(canRemoveOrDemoteSpaceMember(singleMgr, "u1"), false);
  assert.equal(canRemoveOrDemoteSpaceMember(singleMgr, "u1", "editor"), false);
  assert.equal(canRemoveOrDemoteSpaceMember(singleMgr, "u1", "manager"), true);
  assert.equal(canRemoveOrDemoteSpaceMember(singleMgr, "u2"), true);

  const twoMgrs = [
    { user_id: "u1", role: "manager" },
    { user_id: "u2", role: "manager" },
  ];
  assert.equal(canRemoveOrDemoteSpaceMember(twoMgrs, "u1"), true);
  assert.equal(canRemoveOrDemoteSpaceMember(twoMgrs, "u1", "viewer"), true);
});

test("slug draft and quota percentage helpers format cleanly", () => {
  assert.equal(normalizeSpaceSlugDraft("  Brand & Design Kit 2026! "), "brand-design-kit-2026");
  assert.equal(buildSpaceQuotaPercent(50, 200), 25);
  assert.equal(buildSpaceQuotaPercent(300, 200), 100);
  assert.equal(buildSpaceQuotaPercent(100, 0), 0);
});
