import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadFolderPresetLogic() {
  const fullPath = path.resolve("assets/src/component/FileManager/folderPresetLogic.ts");
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;
  const mod = { exports: {} };
  new Function("exports", "module", transpiled)(mod.exports, mod);
  return mod.exports;
}

test("parseFolderPreferences validates allowed values and computes hasBanner/hasPreset", () => {
  const { parseFolderPreferences } = loadFolderPresetLogic();
  const empty = parseFolderPreferences({});
  assert.equal(empty.hasPreset, false);
  assert.equal(empty.hasBanner, false);

  const viewOnly = parseFolderPreferences({ "ext:folder_view": "bookshelf" });
  assert.equal(viewOnly.view, "bookshelf");
  assert.equal(viewOnly.hasPreset, true);
  assert.equal(viewOnly.hasBanner, false);

  const invalid = parseFolderPreferences({
    "ext:folder_view": "kanban",
    "ext:folder_sort": "random",
    "ext:folder_banner_color": "neon",
    "ext:folder_template": "unknown",
  });
  assert.equal(invalid.view, "");
  assert.equal(invalid.sort, "");
  assert.equal(invalid.bannerColor, "");
  assert.equal(invalid.template, "");
  assert.equal(invalid.hasPreset, false);

  const full = parseFolderPreferences({
    "ext:folder_view": "list",
    "ext:folder_sort": "name",
    "ext:folder_sort_dir": "asc",
    "ext:folder_banner_color": "sage",
    "ext:folder_banner_desc": "Core systems library",
    "ext:folder_template": "books",
  });
  assert.equal(full.hasBanner, true);
  assert.equal(full.bannerColor, "sage");
  assert.equal(full.template, "books");
});

test("extractMetaTemplateFields and detectActiveTemplate infer bound or existing template", () => {
  const { extractMetaTemplateFields, detectActiveTemplate } = loadFolderPresetLogic();
  const fileMeta = {
    "ext:starred": "1",
    "ext:meta:doi": "10.1145/12345",
    "ext:meta:venue": "SOSP",
  };
  assert.deepEqual(extractMetaTemplateFields(fileMeta), {
    doi: "10.1145/12345",
    venue: "SOSP",
  });
  assert.equal(detectActiveTemplate(fileMeta, {}), "papers");
  assert.equal(detectActiveTemplate({}, { "ext:folder_template": "projects" }), "projects");
  assert.equal(detectActiveTemplate({}, {}), "");
});

test("isVaultVirtualPath protects /vault and nested paths", () => {
  const { isVaultVirtualPath } = loadFolderPresetLogic();
  assert.equal(isVaultVirtualPath("cloudreve://my/vault"), true);
  assert.equal(isVaultVirtualPath("cloudreve://my/vault/keys"), true);
  assert.equal(isVaultVirtualPath("/vault/"), true);
  assert.equal(isVaultVirtualPath("cloudreve://my/vault-docs"), false);
  assert.equal(isVaultVirtualPath("cloudreve://my/Books"), false);
});
