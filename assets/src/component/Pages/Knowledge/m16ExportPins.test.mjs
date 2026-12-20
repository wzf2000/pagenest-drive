import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadTS(relPath, mocks = {}) {
  const fullPath = path.resolve(relPath);
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  const fakeRequire = (id) => {
    if (mocks[id]) return mocks[id];
    throw new Error(`Unexpected import ${id} in ${relPath}`);
  };
  new Function("exports", "module", "require", transpiled)(mod.exports, mod, fakeRequire);
  return mod.exports;
}

test("knowledgeExportLogic validates folder prefixes and parses Content-Disposition filenames", () => {
  const exp = loadTS("assets/src/component/Pages/Knowledge/knowledgeExportLogic.ts");

  assert.equal(exp.normalizeExportFolderPrefix("Research/AI"), "/Research/AI");
  assert.equal(exp.normalizeExportFolderPrefix("cloudreve://my/Books/"), "/Books");
  assert.equal(exp.normalizeExportFolderPrefix("/a/../b"), "");

  assert.equal(exp.isInvalidExportFolderPrefix(""), true);
  assert.equal(exp.isInvalidExportFolderPrefix("/vault"), true);
  assert.equal(exp.isInvalidExportFolderPrefix("/vault/secret"), true);
  assert.equal(exp.isInvalidExportFolderPrefix("/Research/../etc"), true);
  assert.equal(exp.isInvalidExportFolderPrefix("/Research"), false);

  const payload = exp.buildExportVaultPayload({
    scope: "folder",
    pathPrefix: "Research/Notes",
    includeHighlights: true,
    includeMOC: false,
    includeGraph: true,
  });
  assert.deepEqual(payload, {
    scope: "folder",
    path_prefix: "/Research/Notes",
    include_highlights: true,
    include_moc: false,
    include_graph: true,
  });

  assert.equal(
    exp.parseContentDispositionFilename(
      `attachment; filename="pagenest-knowledge-vault-2026-12-20.zip"`,
      "fallback.zip",
    ),
    "pagenest-knowledge-vault-2026-12-20.zip",
  );
  assert.equal(
    exp.parseContentDispositionFilename(
      `attachment; filename*=UTF-8''%E7%9F%A5%E8%AF%86%E5%BA%93.zip`,
      "fallback.zip",
    ),
    "知识库.zip",
  );
  assert.equal(exp.parseContentDispositionFilename(null, "fallback.zip"), "fallback.zip");
});

test("folderPinLogic guards root, /vault, trash, and non-folder items", () => {
  const preset = loadTS("assets/src/component/FileManager/folderPresetLogic.ts");
  const pins = loadTS("assets/src/component/FileManager/folderPinLogic.ts", {
    "./folderPresetLogic.ts": preset,
  });

  assert.equal(
    pins.canPinFolder({ id: "f1", type: 1, owned: true, path: "cloudreve://my/Research" }),
    true,
  );
  assert.equal(pins.canPinFolder({ id: "f0", type: 1, owned: true, path: "cloudreve://my" }), false);
  assert.equal(pins.canPinFolder({ id: "f0", type: 1, owned: true, path: "cloudreve://my/" }), false);
  assert.equal(pins.canPinFolder({ id: "fv", type: 1, owned: true, path: "cloudreve://my/vault" }), false);
  assert.equal(pins.canPinFolder({ id: "fvs", type: 1, owned: true, path: "cloudreve://my/vault/sub" }), false);
  assert.equal(pins.canPinFolder({ id: "f2", type: 0, owned: true, path: "cloudreve://my/doc.md" }), false);
  assert.equal(pins.canPinFolder({ id: "f3", type: 1, owned: false, path: "cloudreve://my/shared" }), false);
  assert.equal(
    pins.canPinFolder({
      id: "f4",
      type: 1,
      owned: true,
      path: "cloudreve://my/TrashDir",
      metadata: { "sys:restore_uri": "cloudreve://my/old" },
    }),
    false,
  );

  assert.equal(pins.isFolderPinned({ metadata: { "ext:pinned": "1" } }), true);
  assert.equal(pins.isFolderPinned({ metadata: {} }), false);
  assert.deepEqual(pins.patchMetadataWithPin({ a: "1" }, true), { a: "1", "ext:pinned": "1" });
  assert.deepEqual(pins.patchMetadataWithPin({ a: "1", "ext:pinned": "1" }, false), { a: "1" });
  assert.equal(pins.getPinnedFolderAccent({ color: "#355848" }, "light", "#999"), "#355848");
  assert.equal(pins.getPinnedFolderAccent({ banner_color: "sage" }, "light", "#999"), "#355848");
  assert.equal(pins.getPinnedFolderAccent({}, "light", "#999"), "#999");
});
