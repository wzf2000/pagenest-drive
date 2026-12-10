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

const paletteLogic = loadTsModule(new URL("./Search/commandPaletteLogic.ts", import.meta.url));
const clipboardPaste = loadTsModule(new URL("../Uploader/clipboardPaste.ts", import.meta.url), {
  "../FileManager/Search/commandPaletteLogic.ts": paletteLogic,
});
const clipboardLogic = loadTsModule(new URL("./clipboardLogic.ts", import.meta.url), {
  "../Uploader/clipboardPaste.ts": clipboardPaste,
  "./Search/commandPaletteLogic.ts": paletteLogic,
});

const {
  EMPTY_FILE_CLIPBOARD,
  normalizeCrUriPath,
  getCrUriParent,
  isSelfOrDescendant,
  isClipboardItemCut,
  canCopyOrCutItems,
  isWritablePasteDestination,
  validateClipboardPaste,
  resolveGlobalPasteAction,
  resolveClipboardShortcut,
} = clipboardLogic;

const makeFile = (name, path, overrides = {}) => ({
  id: `id-${name}`,
  name,
  path,
  type: 0,
  owned: true,
  metadata: {},
  ...overrides,
});

test("isSelfOrDescendant catches exact folder, nested descendants, and avoids prefix false-positives", () => {
  assert.equal(isSelfOrDescendant("cloudreve://my/Docs", "cloudreve://my/Docs"), true);
  assert.equal(isSelfOrDescendant("cloudreve://my/Docs", "cloudreve://my/Docs/Sub/Deep"), true);
  assert.equal(isSelfOrDescendant("cloudreve://my/Docs%20A", "cloudreve://my/Docs A/Sub"), true);
  assert.equal(isSelfOrDescendant("cloudreve://my/Docs", "cloudreve://my/Docs2"), false);
  assert.equal(isSelfOrDescendant("cloudreve://my/Docs", "cloudreve://my/Archive"), false);
  assert.equal(isSelfOrDescendant("cloudreve://u1@my/Docs", "cloudreve://u2@my/Docs/Sub"), false);
});

test("normalizeCrUriPath and getCrUriParent handle trailing slashes, queries, and encodings", () => {
  assert.equal(normalizeCrUriPath("cloudreve://my/Work/My%20File.md?name=test"), "cloudreve://my/Work/My File.md");
  assert.equal(getCrUriParent("cloudreve://my/Work/My%20File.md"), "cloudreve://my/Work");
  assert.equal(getCrUriParent("cloudreve://my/Work"), "cloudreve://my");
});

test("canCopyOrCutItems blocks trash, readonly shares, and unowned files", () => {
  const normal = makeFile("note.md", "cloudreve://my/note.md");
  const trash = makeFile("del.md", "cloudreve://trash/del.md", { metadata: { "sys:restore_uri": "cloudreve://my/del.md" } });
  const shared = makeFile("pub.md", "cloudreve://s1@share/pub.md", { owned: false });

  assert.deepEqual(canCopyOrCutItems([normal], "cloudreve://my"), { canCopy: true, canCut: true });
  assert.deepEqual(canCopyOrCutItems([trash], "cloudreve://trash"), { canCopy: false, canCut: false });
  assert.deepEqual(canCopyOrCutItems([shared], "cloudreve://s1@share"), { canCopy: false, canCut: false });
  assert.deepEqual(canCopyOrCutItems([normal], "cloudreve://shared_with_me"), { canCopy: false, canCut: false });
});

test("isWritablePasteDestination and validateClipboardPaste guard trash, readonly, cross-fs, self, and same-dir", () => {
  const folder = makeFile("Projects", "cloudreve://my/Projects", { type: 1 });
  const clip = { mode: "cut", items: [folder], sourcePath: "cloudreve://my", copiedAt: 100 };

  assert.equal(isWritablePasteDestination("cloudreve://my/Archive").writable, true);
  assert.equal(isWritablePasteDestination("cloudreve://trash").reason, "trash_restricted");
  assert.equal(isWritablePasteDestination("cloudreve://abc@share/Sub").reason, "readonly_destination");
  assert.equal(isWritablePasteDestination("cloudreve://my?name=foo").reason, "readonly_destination");
  assert.equal(isWritablePasteDestination("cloudreve://my/Sub", { owned: false }).reason, "readonly_destination");

  assert.deepEqual(validateClipboardPaste(EMPTY_FILE_CLIPBOARD, "cloudreve://my/Archive"), { ok: false, reason: "empty" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://trash"), { ok: false, reason: "trash_restricted" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://abc@share"), { ok: false, reason: "readonly_destination" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://my/Projects"), { ok: false, reason: "self_or_descendant" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://my/Projects/2026"), { ok: false, reason: "self_or_descendant" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://my"), { ok: false, reason: "same_directory" });
  assert.deepEqual(validateClipboardPaste(clip, "cloudreve://my/Archive"), { ok: true });

  const crossUserClip = { mode: "copy", items: [makeFile("x.txt", "cloudreve://u1@my/x.txt")], sourcePath: "cloudreve://u1@my", copiedAt: 100 };
  assert.deepEqual(validateClipboardPaste(crossUserClip, "cloudreve://my/Archive"), { ok: false, reason: "cross_filesystem" });
});

test("resolveGlobalPasteAction strictly prioritizes real external files/images over drive clipboard and plain text", () => {
  const imageFile = { name: "image.png", type: "image/png" };
  const driveClipboard = {
    mode: "copy",
    items: [makeFile("a.md", "cloudreve://my/a.md")],
    sourcePath: "cloudreve://my",
    copiedAt: 100,
  };

  // 1. External image always wins when uploadEnabled
  assert.equal(
    resolveGlobalPasteAction({
      uploadEnabled: true,
      clipboardData: {
        items: [{ kind: "file", type: "image/png", getAsFile: () => imageFile }],
        getData: () => "",
      },
      fileClipboard: driveClipboard,
    }),
    "upload_external",
  );

  // 2. External image when upload disabled -> noop (never hijacked into drive paste)
  assert.equal(
    resolveGlobalPasteAction({
      uploadEnabled: false,
      clipboardData: {
        files: [imageFile],
      },
      fileClipboard: driveClipboard,
    }),
    "noop",
  );

  // 3. No external file/image + drive clipboard active -> drive_paste (even if stale text exists or upload disabled so validation warns)
  assert.equal(
    resolveGlobalPasteAction({
      uploadEnabled: true,
      clipboardData: {
        items: [{ kind: "string", getAsFile: () => null }],
        files: [],
        getData: () => "stale copied text",
      },
      fileClipboard: driveClipboard,
    }),
    "drive_paste",
  );
  assert.equal(
    resolveGlobalPasteAction({
      uploadEnabled: false,
      clipboardData: { items: [], files: [], getData: () => "" },
      fileClipboard: driveClipboard,
    }),
    "drive_paste",
  );

  // 4. Empty drive clipboard + plain text -> upload_text
  assert.equal(
    resolveGlobalPasteAction({
      uploadEnabled: true,
      clipboardData: {
        items: [{ kind: "string", getAsFile: () => null }],
        files: [],
        getData: () => "# Markdown Note",
      },
      fileClipboard: EMPTY_FILE_CLIPBOARD,
    }),
    "upload_text",
  );
});

test("isClipboardItemCut and resolveClipboardShortcut behave safely across states", () => {
  const clip = {
    mode: "cut",
    items: [makeFile("draft.md", "cloudreve://my/Docs/draft.md")],
    sourcePath: "cloudreve://my/Docs",
    copiedAt: 1,
  };
  assert.equal(isClipboardItemCut(clip, "cloudreve://my/Docs/draft.md"), true);
  assert.equal(isClipboardItemCut({ ...clip, mode: "copy" }, "cloudreve://my/Docs/draft.md"), false);

  const baseCtx = {
    enabled: true,
    hasBlockingOverlay: false,
    contextMenuOpen: false,
    hasSelection: true,
    hasClipboard: true,
    hasNativeTextSelection: false,
  };
  assert.equal(resolveClipboardShortcut({ key: "c", metaKey: true, ctrlKey: false, altKey: false }, baseCtx), "copy");
  assert.equal(resolveClipboardShortcut({ key: "X", metaKey: false, ctrlKey: true, altKey: false }, baseCtx), "cut");
  assert.equal(resolveClipboardShortcut({ key: "Escape", metaKey: false, ctrlKey: false, altKey: false }, baseCtx), "clear_clipboard");
  assert.equal(
    resolveClipboardShortcut({ key: "c", metaKey: true, ctrlKey: false, altKey: false }, { ...baseCtx, hasNativeTextSelection: true }),
    null,
  );
  assert.equal(
    resolveClipboardShortcut({ key: "c", metaKey: true, ctrlKey: false, altKey: false, target: { tagName: "INPUT" } }, baseCtx),
    null,
  );
});
