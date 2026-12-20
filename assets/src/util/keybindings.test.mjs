import assert from "node:assert/strict";
import test from "node:test";
import {
  DEFAULT_KEYBINDINGS,
  detectKeybindingConflict,
  eventToBindingString,
  formatBindingLabel,
  formatBindingTokens,
  isInputOrEditorTarget,
  matchesKeybinding,
  normalizeBindingString,
  readKeybindings,
  resetActionKeybinding,
  resetAllKeybindings,
  setActionKeybinding,
} from "./keybindings.ts";

function makeMemoryStorage() {
  const map = new Map();
  return {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => map.set(k, v),
    removeItem: (k) => map.delete(k),
  };
}

test("normalizeBindingString canonicalizes order and rejects bare modifiers", () => {
  assert.equal(normalizeBindingString("shift+cmd+k"), "Mod+Shift+K");
  assert.equal(normalizeBindingString("alt+k"), "Alt+K");
  assert.equal(normalizeBindingString("space"), "Space");
  assert.equal(normalizeBindingString("?"), "Shift+/");
  assert.equal(normalizeBindingString("f2"), "F2");
  assert.equal(normalizeBindingString("Shift"), null);
  assert.equal(normalizeBindingString("Control"), null);
  assert.equal(normalizeBindingString(""), null);
});

test("matchesKeybinding adapts Mod for macOS and Windows/Linux and handles ? shortcut", () => {
  assert.equal(matchesKeybinding({ key: "k", metaKey: true }, "Mod+K", true), true);
  assert.equal(matchesKeybinding({ key: "k", ctrlKey: true }, "Mod+K", true), false);
  assert.equal(matchesKeybinding({ key: "k", ctrlKey: true }, "Mod+K", false), true);
  assert.equal(matchesKeybinding({ key: "k", metaKey: true }, "Mod+K", false), false);

  assert.equal(matchesKeybinding({ key: "?", shiftKey: true }, "Shift+/", true), true);
  assert.equal(matchesKeybinding({ key: "?", shiftKey: false }, "Shift+/", false), true);
  assert.equal(matchesKeybinding({ key: "/", shiftKey: true }, "Shift+/", true), true);
  assert.equal(matchesKeybinding({ key: "/", shiftKey: false }, "Shift+/", true), false);

  assert.equal(matchesKeybinding({ key: " ", code: "Space" }, "Space", true), true);
  assert.equal(matchesKeybinding({ key: "s", repeat: true }, "S", true), false);
  assert.equal(matchesKeybinding({ key: "s", isComposing: true }, "S", true), false);

  assert.equal(eventToBindingString({ key: "k", metaKey: true, code: "KeyK" }, true), "Mod+K");
  assert.equal(eventToBindingString({ key: "k", ctrlKey: true, code: "KeyK" }, false), "Mod+K");
  assert.equal(eventToBindingString({ key: "N", shiftKey: true, code: "KeyN" }, true), "Shift+N");
  assert.equal(eventToBindingString({ key: "Shift", shiftKey: true }, true), null);
});

test("formatBindingTokens renders platform-aware keycaps", () => {
  assert.deepEqual(formatBindingTokens("Mod+K", true), ["⌘", "K"]);
  assert.deepEqual(formatBindingTokens("Mod+K", false), ["Ctrl", "K"]);
  assert.deepEqual(formatBindingTokens("Alt+K", true), ["⌥", "K"]);
  assert.deepEqual(formatBindingTokens("Shift+/", true), ["?"]);
  assert.equal(formatBindingLabel("Mod+K", true), "⌘K");
  assert.equal(formatBindingLabel("Mod+K", false), "Ctrl + K");
});

test("isInputOrEditorTarget guards inputs, contenteditable, CodeMirror, and Monaco", () => {
  assert.equal(isInputOrEditorTarget({ tagName: "INPUT" }), true);
  assert.equal(isInputOrEditorTarget({ tagName: "TEXTAREA" }), true);
  assert.equal(isInputOrEditorTarget({ tagName: "DIV", isContentEditable: true }), true);
  assert.equal(
    isInputOrEditorTarget({
      tagName: "DIV",
      closest: (sel) => (sel.includes(".cm-editor") ? {} : null),
    }),
    true,
  );
  assert.equal(
    isInputOrEditorTarget({
      tagName: "DIV",
      classList: { contains: (c) => c === "cm-content" },
    }),
    true,
  );
  assert.equal(isInputOrEditorTarget({ tagName: "DIV", closest: () => null }), false);
});

test("conflict detection blocks silent overwrite and persistence/reset work cleanly", () => {
  const storage = makeMemoryStorage();
  assert.equal(detectKeybindingConflict("toggle_star", "Space", DEFAULT_KEYBINDINGS), "quick_look");
  assert.equal(detectKeybindingConflict("toggle_star", "S", DEFAULT_KEYBINDINGS), null);

  const blocked = setActionKeybinding("toggle_star", "Mod+K", storage);
  assert.equal(blocked.ok, false);
  assert.equal(blocked.error, "conflict");
  assert.equal(blocked.conflictWith, "command_palette");
  assert.equal(readKeybindings(storage).toggle_star, "S");

  const updated = setActionKeybinding("toggle_star", "Alt+S", storage);
  assert.equal(updated.ok, true);
  assert.equal(readKeybindings(storage).toggle_star, "Alt+S");

  resetActionKeybinding("toggle_star", storage);
  assert.equal(readKeybindings(storage).toggle_star, "S");

  setActionKeybinding("rename", "Alt+R", storage);
  assert.equal(readKeybindings(storage).rename, "Alt+R");
  resetAllKeybindings(storage);
  assert.deepEqual(readKeybindings(storage), DEFAULT_KEYBINDINGS);
});
