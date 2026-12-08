// Unit tests for Command Palette shortcut resolution, filtering, and keyboard navigation.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./commandPaletteLogic.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const exported = {};
new Function("exports", compiled)(exported);

const {
  isMacPlatform,
  formatPrimaryShortcut,
  isEditableTarget,
  resolvePaletteShortcut,
  filterCommandActions,
  nextActiveIndex,
} = exported;

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("platform detection and shortcut formatting", () => {
  assert.equal(isMacPlatform("MacIntel", ""), true);
  assert.equal(isMacPlatform("", "Mozilla/5.0 (Macintosh; Intel Mac OS X)"), true);
  assert.equal(isMacPlatform("Win32", "Windows NT 10.0"), false);
  assert.equal(formatPrimaryShortcut(true), "⌘K");
  assert.equal(formatPrimaryShortcut(false), "Ctrl K");
});

run("editable target detection covers inputs, textareas, contenteditable, and editors", () => {
  assert.equal(isEditableTarget(null), false);
  assert.equal(isEditableTarget({ tagName: "DIV" }), false);
  assert.equal(isEditableTarget({ tagName: "BUTTON" }), false);
  assert.equal(isEditableTarget({ tagName: "INPUT" }), true);
  assert.equal(isEditableTarget({ tagName: "textarea" }), true);
  assert.equal(isEditableTarget({ tagName: "SELECT" }), true);
  assert.equal(isEditableTarget({ tagName: "DIV", isContentEditable: true }), true);
  assert.equal(
    isEditableTarget({ tagName: "DIV", getAttribute: (k) => (k === "contenteditable" ? "true" : null) }),
    true,
  );
  assert.equal(
    isEditableTarget({ tagName: "DIV", getAttribute: (k) => (k === "role" ? "textbox" : null) }),
    true,
  );
  assert.equal(
    isEditableTarget({ tagName: "SPAN", closest: (sel) => (sel.includes(".monaco-editor") ? {} : null) }),
    true,
  );
});

run("Cmd/Ctrl+K toggles palette when not blocked by another modal/viewer", () => {
  assert.equal(
    resolvePaletteShortcut(
      { key: "k", metaKey: true, ctrlKey: false, altKey: false },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    "toggle",
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "K", metaKey: false, ctrlKey: true, altKey: false },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    "toggle",
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "k", metaKey: true, ctrlKey: false, altKey: false },
      { isOpen: true, hasBlockingOverlay: true },
    ),
    "toggle",
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "k", metaKey: true, ctrlKey: false, altKey: false },
      { isOpen: false, hasBlockingOverlay: true },
    ),
    null,
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "k", metaKey: true, ctrlKey: false, altKey: false, shiftKey: true },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    null,
  );
});

run("slash opens palette only outside editable elements and without modifiers", () => {
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "DIV" } },
      { isOpen: false, hasBlockingOverlay: false, activeElement: { tagName: "BODY" } },
    ),
    "open",
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "INPUT" } },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    null,
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "DIV" } },
      { isOpen: false, hasBlockingOverlay: false, activeElement: { tagName: "TEXTAREA" } },
    ),
    null,
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false },
      { isOpen: true, hasBlockingOverlay: false },
    ),
    null,
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false, isComposing: true },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    null,
  );
  assert.equal(
    resolvePaletteShortcut(
      { key: "/", metaKey: false, ctrlKey: false, altKey: false, defaultPrevented: true },
      { isOpen: false, hasBlockingOverlay: false },
    ),
    null,
  );
});

run("filterCommandActions supports multi-token bilingual matching and relevance ordering", () => {
  const actions = [
    { id: "theme", title: "Toggle Light / Dark Theme", keywords: ["深色", "dark", "mode"], group: "action" },
    { id: "folder", title: "New Folder", keywords: ["mkdir", "新建文件夹"], group: "action" },
    { id: "admin", title: "Dashboard", subtitle: "/admin/home", keywords: ["管理面板", "admin"], group: "navigation" },
  ];

  assert.equal(filterCommandActions(actions, "").length, 3);
  assert.deepEqual(
    filterCommandActions(actions, "dark mode").map((a) => a.id),
    ["theme"],
  );
  assert.deepEqual(
    filterCommandActions(actions, "新建").map((a) => a.id),
    ["folder"],
  );
  assert.deepEqual(
    filterCommandActions(actions, "/admin").map((a) => a.id),
    ["admin"],
  );

  const ranked = filterCommandActions(
    [
      { id: "sub", title: "My Shares", group: "navigation" },
      { id: "exact", title: "Share", group: "action" },
      { id: "prefix", title: "Shared with me", group: "navigation" },
    ],
    "share",
  );
  assert.deepEqual(
    ranked.map((a) => a.id),
    ["exact", "prefix", "sub"],
  );
});

run("nextActiveIndex wraps cleanly forward and backward", () => {
  assert.equal(nextActiveIndex(0, 1, 0), -1);
  assert.equal(nextActiveIndex(-1, 1, 3), 0);
  assert.equal(nextActiveIndex(-1, -1, 3), 2);
  assert.equal(nextActiveIndex(2, 1, 3), 0);
  assert.equal(nextActiveIndex(0, -1, 3), 2);
  assert.equal(nextActiveIndex(1, 1, 3), 2);
});

console.log(
  JSON.stringify({
    scope: "CommandPalette pure shortcut, filtering, and keyboard navigation unit tests",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
