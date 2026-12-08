// Unit tests for global clipboard paste upload guards, Markdown detection, and file synthesis.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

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

const paletteLogic = loadTsModule(new URL("../FileManager/Search/commandPaletteLogic.ts", import.meta.url));
const clipboardPaste = loadTsModule(new URL("./clipboardPaste.ts", import.meta.url), {
  "../FileManager/Search/commandPaletteLogic.ts": paletteLogic,
});

const {
  hasActiveBlockingOverlay,
  canHandleGlobalPaste,
  looksLikeMarkdown,
  buildSynthesizedTextFile,
  extractClipboardFiles,
  isGenericClipboardImageName,
  resolveClipboardImageExtension,
} = clipboardPaste;

const createMockFile = (parts, name, options = {}) => ({
  name,
  type: options.type ?? "",
  textContent: parts.join(""),
  size: parts.join("").length,
});

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("hasActiveBlockingOverlay detects Redux dialogs, viewers, and file manager modals", () => {
  assert.equal(hasActiveBlockingOverlay({ globalState: {}, fileManagerMain: {} }, { documentRef: null }), false);
  assert.equal(
    hasActiveBlockingOverlay({ globalState: { createNewDialogOpen: true } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: { uploadFromClipboardDialogOpen: true } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: { markdownViewer: { open: true } } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: { imageViewer: { open: true } } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: {}, fileManagerMain: { renameFileModalOpen: true } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: {}, fileManagerMain: { deleteFileModalOpen: true } }, { documentRef: null }),
    true,
  );
});

run("hasActiveBlockingOverlay supports ignoreSearchPopup and non-blocking dialog DOM attribute", () => {
  assert.equal(
    hasActiveBlockingOverlay({ globalState: { searchPopupOpen: true } }, { documentRef: null }),
    true,
  );
  assert.equal(
    hasActiveBlockingOverlay(
      { globalState: { searchPopupOpen: true } },
      { ignoreSearchPopup: true, documentRef: null },
    ),
    false,
  );

  const nonBlockingDoc = {
    querySelectorAll: () => [
      { getAttribute: (k) => (k === "data-pagenest-nonblocking-dialog" ? "true" : null) },
    ],
  };
  assert.equal(hasActiveBlockingOverlay({ globalState: {} }, { documentRef: nonBlockingDoc }), false);

  const blockingDoc = {
    querySelectorAll: () => [{ getAttribute: () => null }],
  };
  assert.equal(hasActiveBlockingOverlay({ globalState: {} }, { documentRef: blockingDoc }), true);

  const paletteDoc = {
    querySelectorAll: () => [
      { getAttribute: (k) => (k === "data-pagenest-command-palette" ? "true" : null) },
    ],
  };
  assert.equal(
    hasActiveBlockingOverlay({ globalState: {} }, { ignoreSearchPopup: true, documentRef: paletteDoc }),
    false,
  );
  assert.equal(
    hasActiveBlockingOverlay({ globalState: {} }, { ignoreSearchPopup: false, documentRef: paletteDoc }),
    true,
  );
});

run("canHandleGlobalPaste enforces uploadEnabled, route, dialog, and editable guards", () => {
  const base = {
    uploadEnabled: true,
    isHomeRoute: true,
    uploadFromClipboardDialogOpen: false,
    hasBlockingOverlay: false,
    defaultPrevented: false,
    target: { tagName: "DIV" },
    activeElement: { tagName: "BODY" },
  };

  assert.equal(canHandleGlobalPaste(base), true);
  assert.equal(canHandleGlobalPaste({ ...base, uploadEnabled: false }), false);
  assert.equal(canHandleGlobalPaste({ ...base, isHomeRoute: false }), false);
  assert.equal(canHandleGlobalPaste({ ...base, uploadFromClipboardDialogOpen: true }), false);
  assert.equal(canHandleGlobalPaste({ ...base, hasBlockingOverlay: true }), false);
  assert.equal(canHandleGlobalPaste({ ...base, defaultPrevented: true }), false);
  assert.equal(canHandleGlobalPaste({ ...base, target: { tagName: "INPUT" } }), false);
  assert.equal(canHandleGlobalPaste({ ...base, activeElement: { tagName: "TEXTAREA" } }), false);
  assert.equal(canHandleGlobalPaste({ ...base, target: { tagName: "DIV", isContentEditable: true } }), false);
});

run("looksLikeMarkdown distinguishes Markdown documents from plain text", () => {
  assert.equal(looksLikeMarkdown("# Project Notes\n\nSome content."), true);
  assert.equal(looksLikeMarkdown("```ts\nconst x = 1;\n```"), true);
  assert.equal(looksLikeMarkdown("- [x] Done\n- [ ] Todo"), true);
  assert.equal(looksLikeMarkdown("See [PageNest](https://example.com) for details."), true);
  assert.equal(looksLikeMarkdown("| Key | Value |\n| --- | --- |\n| a | 1 |"), true);
  assert.equal(looksLikeMarkdown("> Quote\n\n- bullet with **bold**"), true);
  assert.equal(looksLikeMarkdown("Just a plain sentence without markdown."), false);
  assert.equal(looksLikeMarkdown("   \n\t  "), false);
});

run("buildSynthesizedTextFile generates timestamped .md and .txt files", () => {
  const fixedDate = new Date(2026, 11, 9, 8, 5, 7);
  const mdFile = buildSynthesizedTextFile("## Hello\n\nWorld", fixedDate, createMockFile);
  assert.equal(mdFile.name, "Clipboard-20261209-080507.md");
  assert.equal(mdFile.type, "text/markdown;charset=utf-8");

  const txtFile = buildSynthesizedTextFile("Plain clipboard note", fixedDate, createMockFile);
  assert.equal(txtFile.name, "Clipboard-20261209-080507.txt");
  assert.equal(txtFile.type, "text/plain;charset=utf-8");

  assert.equal(buildSynthesizedTextFile("   ", fixedDate, createMockFile), null);
});

run("extractClipboardFiles prefers pasted files/images and falls back to synthesized text/md", () => {
  const fixedDate = new Date(2026, 11, 9, 8, 5, 7);
  const imgFile = createMockFile(["png-bytes"], "image.png", { type: "image/png" });

  // From clipboardData.items
  const fromItems = extractClipboardFiles(
    {
      items: [
        { kind: "string", getAsFile: () => null },
        { kind: "file", getAsFile: () => imgFile },
      ],
      getData: () => "# Ignored text when file exists",
    },
    { now: fixedDate, createFile: createMockFile },
  );
  assert.deepEqual(fromItems, [imgFile]);

  // Fallback to clipboardData.files
  const fromFiles = extractClipboardFiles(
    {
      items: [],
      files: [imgFile],
    },
    { now: fixedDate, createFile: createMockFile },
  );
  assert.deepEqual(fromFiles, [imgFile]);

  // Text fallback -> .md
  const fromMarkdown = extractClipboardFiles(
    {
      items: [{ kind: "string", getAsFile: () => null }],
      files: [],
      getData: (fmt) => (fmt === "text/plain" ? "# Title\n\nBody" : ""),
    },
    { now: fixedDate, createFile: createMockFile },
  );
  assert.equal(fromMarkdown.length, 1);
  assert.equal(fromMarkdown[0].name, "Clipboard-20261209-080507.md");

  // Text fallback -> .txt
  const fromPlainText = extractClipboardFiles(
    {
      items: [],
      files: [],
      getData: (fmt) => (fmt === "text/plain" ? "Quick snippet" : ""),
    },
    { now: fixedDate, createFile: createMockFile },
  );
  assert.equal(fromPlainText.length, 1);
  assert.equal(fromPlainText[0].name, "Clipboard-20261209-080507.txt");

  // Empty clipboard -> []
  assert.deepEqual(extractClipboardFiles({ items: [], files: [], getData: () => "   " }), []);
  assert.deepEqual(extractClipboardFiles(null), []);
});

run("generic clipboard image name detection and MIME extension mapping", () => {
  assert.equal(isGenericClipboardImageName("image.png", "image/png"), true);
  assert.equal(isGenericClipboardImageName("", "image/webp"), true);
  assert.equal(isGenericClipboardImageName("screenshot-final.png", "image/png"), false);
  assert.equal(isGenericClipboardImageName("image.png", "text/plain"), false);

  assert.equal(resolveClipboardImageExtension("image/png"), "png");
  assert.equal(resolveClipboardImageExtension("image/jpeg"), "jpg");
  assert.equal(resolveClipboardImageExtension("image/webp"), "webp");
  assert.equal(resolveClipboardImageExtension("image/gif"), "gif");
});

console.log(
  JSON.stringify({
    scope: "Global clipboard paste upload guard, Markdown detection, and file synthesis unit tests",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
