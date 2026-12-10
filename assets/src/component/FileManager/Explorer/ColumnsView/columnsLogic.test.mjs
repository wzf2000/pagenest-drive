import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");

const loadTsModule = (url, deps = {}) => {
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText;
  const exported = {};
  const customRequire = (specifier) => {
    if (specifier in deps) {
      return deps[specifier];
    }
    throw new Error(`Unexpected require: ${specifier}`);
  };
  new Function("exports", "require", compiled)(exported, customRequire);
  return exported;
};

const paletteLogic = loadTsModule(new URL("../../Search/commandPaletteLogic.ts", import.meta.url));
const clipboardPaste = loadTsModule(new URL("../../../Uploader/clipboardPaste.ts", import.meta.url), {
  "../FileManager/Search/commandPaletteLogic.ts": paletteLogic,
});
const clipboardLogic = loadTsModule(new URL("../../clipboardLogic.ts", import.meta.url), {
  "../Uploader/clipboardPaste.ts": clipboardPaste,
  "./Search/commandPaletteLogic.ts": paletteLogic,
});
const inspectorNav = loadTsModule(new URL("../../inspectorNavigation.ts", import.meta.url), {
  "./Search/commandPaletteLogic.ts": paletteLogic,
});
const columnsLogic = loadTsModule(new URL("./columnsLogic.ts", import.meta.url), {
  "../../clipboardLogic.ts": clipboardLogic,
  "../../Search/commandPaletteLogic.ts": paletteLogic,
  "../../inspectorNavigation.ts": inspectorNav,
});

const {
  buildColumnPathChain,
  getColumnLabel,
  orderColumnFiles,
  filterColumnFiles,
  resolveActiveColumnIndex,
  computeColumnsNavCursor,
} = columnsLogic;

const mk = (id, name, path, type = 0) => ({ id, name, path, type });

test("buildColumnPathChain splits nested cloudreve URIs progressively and preserves search URIs", () => {
  assert.deepEqual(buildColumnPathChain("cloudreve://my"), ["cloudreve://my"]);
  assert.deepEqual(buildColumnPathChain("cloudreve://my/Docs/2026%20Plan/Notes"), [
    "cloudreve://my",
    "cloudreve://my/Docs",
    "cloudreve://my/Docs/2026%20Plan",
    "cloudreve://my/Docs/2026%20Plan/Notes",
  ]);
  assert.deepEqual(buildColumnPathChain("cloudreve://abc123@share/Books"), [
    "cloudreve://abc123@share",
    "cloudreve://abc123@share/Books",
  ]);
  assert.deepEqual(buildColumnPathChain("cloudreve://my?name=report"), ["cloudreve://my?name=report"]);

  assert.equal(getColumnLabel("cloudreve://my", "Root"), "Root");
  assert.equal(getColumnLabel("cloudreve://my/Docs/2026%20Plan", "Root"), "2026 Plan");
});

test("orderColumnFiles puts folders first unless mixedType and filterColumnFiles matches case-insensitively", () => {
  const items = [
    mk("1", "readme.md", "cloudreve://my/readme.md", 0),
    mk("2", "Projects", "cloudreve://my/Projects", 1),
    mk("3", "draft.txt", "cloudreve://my/draft.txt", 0),
  ];
  assert.deepEqual(
    orderColumnFiles(items, false).map((f) => f.id),
    ["2", "1", "3"],
  );
  assert.deepEqual(
    orderColumnFiles(items, true).map((f) => f.id),
    ["1", "2", "3"],
  );
  assert.deepEqual(
    filterColumnFiles(items, "PRO").map((f) => f.id),
    ["2"],
  );
});

test("computeColumnsNavCursor handles 4-way navigation (Arrow/vim keys), enter, and parent backtracking", () => {
  const rootDocs = mk("d1", "Docs", "cloudreve://my/Docs", 1);
  const rootMedia = mk("d2", "Media", "cloudreve://my/Media", 1);
  const rootReadme = mk("f0", "readme.md", "cloudreve://my/readme.md", 0);

  const subNotes = mk("d3", "Notes", "cloudreve://my/Docs/Notes", 1);
  const subSpec = mk("f1", "spec.md", "cloudreve://my/Docs/spec.md", 0);

  const noteDiary = mk("f2", "diary.md", "cloudreve://my/Docs/Notes/diary.md", 0);

  const columns = [
    { path: "cloudreve://my", files: [rootDocs, rootMedia, rootReadme] },
    { path: "cloudreve://my/Docs", files: [subNotes, subSpec] },
  ];

  const base = {
    enabled: true,
    hasBlockingOverlay: false,
    contextMenuOpen: false,
    activeElement: { tagName: "BODY" },
    columns,
    activeColIndex: 1,
    activeFilePath: null,
  };

  // Down in column 1 selects first item
  const down1 = computeColumnsNavCursor({ key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false }, base);
  assert.equal(down1?.type, "select_item");
  assert.equal(down1?.file?.id, "d3");

  // j from d3 moves to spec.md
  const down2 = computeColumnsNavCursor(
    { key: "j", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, activeFilePath: subNotes.path },
  );
  assert.equal(down2?.type, "select_item");
  assert.equal(down2?.file?.id, "f1");

  // k from f1 moves back to d3
  const up1 = computeColumnsNavCursor(
    { key: "k", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, activeFilePath: subSpec.path },
  );
  assert.equal(up1?.type, "select_item");
  assert.equal(up1?.file?.id, "d3");

  // ArrowRight on folder d3 requests entering folder
  const rightFolder = computeColumnsNavCursor(
    { key: "ArrowRight", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, activeFilePath: subNotes.path },
  );
  assert.equal(rightFolder?.type, "enter_folder");
  assert.equal(rightFolder?.folder?.id, "d3");

  // ArrowRight on folder when child column already loaded focuses child's first item
  const withLoadedChild = [
    ...columns,
    { path: "cloudreve://my/Docs/Notes", files: [noteDiary] },
  ];
  const rightLoaded = computeColumnsNavCursor(
    { key: "l", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, columns: withLoadedChild, activeColIndex: 1, activeFilePath: subNotes.path },
  );
  assert.equal(rightLoaded?.type, "select_item");
  assert.equal(rightLoaded?.colIndex, 2);
  assert.equal(rightLoaded?.file?.id, "f2");

  // ArrowRight on regular file returns null
  assert.equal(
    computeColumnsNavCursor(
      { key: "ArrowRight", metaKey: false, ctrlKey: false, altKey: false },
      { ...base, activeFilePath: subSpec.path },
    ),
    null,
  );

  // ArrowLeft / h returns focus to parent column and selects the folder we came from
  const leftParent = computeColumnsNavCursor(
    { key: "h", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, activeColIndex: 1, activeFilePath: subSpec.path },
  );
  assert.equal(leftParent?.type, "focus_parent");
  assert.equal(leftParent?.colIndex, 0);
  assert.equal(leftParent?.file?.id, "d1");

  // Enter on file opens it
  const enterFile = computeColumnsNavCursor(
    { key: "Enter", metaKey: false, ctrlKey: false, altKey: false },
    { ...base, activeFilePath: subSpec.path },
  );
  assert.equal(enterFile?.type, "open_file");
  assert.equal(enterFile?.file?.id, "f1");

  // Guarded on INPUT
  assert.equal(
    computeColumnsNavCursor(
      { key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "INPUT" } },
      base,
    ),
    null,
  );
});

test("resolveActiveColumnIndex infers active column from focused path or selected item parent", () => {
  const paths = ["cloudreve://my", "cloudreve://my/Docs", "cloudreve://my/Docs/Notes"];
  assert.equal(resolveActiveColumnIndex(paths, "cloudreve://my/Docs", null), 1);
  assert.equal(resolveActiveColumnIndex(paths, null, "cloudreve://my/Docs/spec.md"), 1);
  assert.equal(resolveActiveColumnIndex(paths, null, null), 2);
});
