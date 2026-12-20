export type KeybindingActionId =
  | "command_palette"
  | "quick_look"
  | "toggle_star"
  | "copy"
  | "cut"
  | "paste"
  | "rename"
  | "new_folder"
  | "toggle_inspector"
  | "open_knowledge"
  | "shortcut_help";

export type KeybindingCategory = "navigation" | "files" | "workspace";

export interface KeybindingDefinition {
  id: KeybindingActionId;
  category: KeybindingCategory;
  defaultBinding: string;
  labelKey: string;
  descKey: string;
}

export type KeybindingMap = Record<KeybindingActionId, string>;

export interface KeyEventLike {
  key: string;
  code?: string;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  shiftKey?: boolean;
  repeat?: boolean;
  isComposing?: boolean;
  target?: EventTarget | null;
}

export interface StorageLike {
  getItem: (key: string) => string | null;
  setItem: (key: string, value: string) => void;
  removeItem: (key: string) => void;
}

export const KEYBINDINGS_STORAGE_KEY = "pagenest_keybindings_v1";
export const KEYBINDINGS_CHANGED_EVENT = "pagenest:keybindings-updated";

export const KEYBINDING_DEFINITIONS: KeybindingDefinition[] = [
  {
    id: "command_palette",
    category: "navigation",
    defaultBinding: "Mod+K",
    labelKey: "shortcuts.actionCommandPalette",
    descKey: "shortcuts.descCommandPalette",
  },
  {
    id: "open_knowledge",
    category: "navigation",
    defaultBinding: "Alt+K",
    labelKey: "shortcuts.actionOpenKnowledge",
    descKey: "shortcuts.descOpenKnowledge",
  },
  {
    id: "quick_look",
    category: "files",
    defaultBinding: "Space",
    labelKey: "shortcuts.actionQuickLook",
    descKey: "shortcuts.descQuickLook",
  },
  {
    id: "toggle_star",
    category: "files",
    defaultBinding: "S",
    labelKey: "shortcuts.actionToggleStar",
    descKey: "shortcuts.descToggleStar",
  },
  {
    id: "copy",
    category: "files",
    defaultBinding: "Mod+C",
    labelKey: "shortcuts.actionCopy",
    descKey: "shortcuts.descCopy",
  },
  {
    id: "cut",
    category: "files",
    defaultBinding: "Mod+X",
    labelKey: "shortcuts.actionCut",
    descKey: "shortcuts.descCut",
  },
  {
    id: "paste",
    category: "files",
    defaultBinding: "Mod+V",
    labelKey: "shortcuts.actionPaste",
    descKey: "shortcuts.descPaste",
  },
  {
    id: "rename",
    category: "files",
    defaultBinding: "F2",
    labelKey: "shortcuts.actionRename",
    descKey: "shortcuts.descRename",
  },
  {
    id: "new_folder",
    category: "files",
    defaultBinding: "Shift+N",
    labelKey: "shortcuts.actionNewFolder",
    descKey: "shortcuts.descNewFolder",
  },
  {
    id: "toggle_inspector",
    category: "workspace",
    defaultBinding: "I",
    labelKey: "shortcuts.actionToggleInspector",
    descKey: "shortcuts.descToggleInspector",
  },
  {
    id: "shortcut_help",
    category: "workspace",
    defaultBinding: "Shift+/",
    labelKey: "shortcuts.actionShortcutHelp",
    descKey: "shortcuts.descShortcutHelp",
  },
];

export const DEFAULT_KEYBINDINGS: KeybindingMap = KEYBINDING_DEFINITIONS.reduce((acc, def) => {
  acc[def.id] = def.defaultBinding;
  return acc;
}, {} as KeybindingMap);

const MODIFIER_NAMES = new Set(["MOD", "CTRL", "CONTROL", "META", "CMD", "COMMAND", "ALT", "OPTION", "SHIFT"]);
const EDITABLE_TAG_NAMES = new Set(["INPUT", "TEXTAREA", "SELECT"]);

export function isMacKeyPlatform(platform?: string, userAgent?: string): boolean {
  const src =
    platform !== undefined || userAgent !== undefined
      ? `${platform ?? ""} ${userAgent ?? ""}`
      : typeof navigator !== "undefined"
        ? `${navigator.platform ?? ""} ${navigator.userAgent ?? ""}`
        : "";
  const lower = src.toLowerCase();
  return lower.includes("mac") || lower.includes("iphone") || lower.includes("ipad");
}

function normalizeMainKeyToken(rawKey: string): string | null {
  const trimmed = rawKey.trim();
  if (!trimmed) return null;
  const upper = trimmed.toUpperCase();
  if (MODIFIER_NAMES.has(upper)) {
    return null;
  }
  if (trimmed === " " || upper === "SPACE" || upper === "SPACEBAR") return "Space";
  if (upper === "ESC" || upper === "ESCAPE") return "Escape";
  if (upper === "ENTER" || upper === "RETURN") return "Enter";
  if (upper === "TAB") return "Tab";
  if (upper === "BACKSPACE") return "Backspace";
  if (upper === "DELETE" || upper === "DEL") return "Delete";
  if (upper === "ARROWUP" || upper === "UP") return "ArrowUp";
  if (upper === "ARROWDOWN" || upper === "DOWN") return "ArrowDown";
  if (upper === "ARROWLEFT" || upper === "LEFT") return "ArrowLeft";
  if (upper === "ARROWRIGHT" || upper === "RIGHT") return "ArrowRight";
  if (/^F([1-9]|1[0-2])$/.test(upper)) return upper;
  if (trimmed === "?") return "/";
  if (trimmed.length === 1) {
    return trimmed.toUpperCase();
  }
  return trimmed;
}

/**
 * Canonicalizes a shortcut string into ordered tokens: Mod+Ctrl+Alt+Shift+Key.
 * Returns null if invalid or modifier-only.
 */
export function normalizeBindingString(raw: string): string | null {
  if (!raw || typeof raw !== "string") return null;
  const parts = raw
    .split("+")
    .map((p) => p.trim())
    .filter(Boolean);
  if (parts.length === 0) return null;

  let mod = false;
  let ctrl = false;
  let alt = false;
  let shift = false;
  let mainKey: string | null = null;

  for (const part of parts) {
    const upper = part.toUpperCase();
    if (upper === "MOD" || upper === "CMD" || upper === "COMMAND" || upper === "META") {
      mod = true;
    } else if (upper === "CTRL" || upper === "CONTROL") {
      ctrl = true;
    } else if (upper === "ALT" || upper === "OPTION") {
      alt = true;
    } else if (upper === "SHIFT") {
      shift = true;
    } else {
      if (mainKey !== null) {
        return null;
      }
      if (part === "?") {
        shift = true;
        mainKey = "/";
      } else {
        mainKey = normalizeMainKeyToken(part);
        if (!mainKey) return null;
      }
    }
  }

  if (!mainKey) return null;
  const ordered: string[] = [];
  if (mod) ordered.push("Mod");
  if (ctrl) ordered.push("Ctrl");
  if (alt) ordered.push("Alt");
  if (shift) ordered.push("Shift");
  ordered.push(mainKey);
  return ordered.join("+");
}

export function eventToBindingString(e: KeyEventLike, isMac: boolean): string | null {
  if (!e || e.isComposing) return null;
  const key = e.key ?? "";
  if (MODIFIER_NAMES.has(key.toUpperCase()) || key === "Process" || key === "Dead") {
    return null;
  }

  let mod = false;
  let ctrl = false;
  const alt = Boolean(e.altKey);
  let shift = Boolean(e.shiftKey);

  if (isMac) {
    if (e.metaKey) mod = true;
    if (e.ctrlKey) ctrl = true;
  } else {
    if (e.ctrlKey) mod = true;
    if (e.metaKey) return null; // Avoid OS-level Win/Super shortcuts on non-Mac.
  }

  let mainKey: string | null = null;
  if (key === "?" ) {
    shift = true;
    mainKey = "/";
  } else if (e.code === "Space" || key === " ") {
    mainKey = "Space";
  } else if (e.code && /^Key([A-Z])$/.test(e.code)) {
    mainKey = e.code.slice(3).toUpperCase();
  } else if (e.code && /^Digit([0-9])$/.test(e.code)) {
    mainKey = e.code.slice(5);
  } else if (e.code === "Slash" && shift) {
    mainKey = "/";
  } else {
    mainKey = normalizeMainKeyToken(key);
  }

  if (!mainKey) return null;

  const parts: string[] = [];
  if (mod) parts.push("Mod");
  if (ctrl) parts.push("Ctrl");
  if (alt) parts.push("Alt");
  if (shift) parts.push("Shift");
  parts.push(mainKey);
  return parts.join("+");
}

export function matchesKeybinding(
  e: KeyEventLike,
  binding: string,
  isMac: boolean,
  opts?: { allowRepeat?: boolean },
): boolean {
  if (!e || e.isComposing) return false;
  if (!opts?.allowRepeat && e.repeat) return false;

  const normalized = normalizeBindingString(binding);
  if (!normalized) return false;

  const tokens = normalized.split("+");
  const expectMod = tokens.includes("Mod");
  const expectCtrl = tokens.includes("Ctrl");
  const expectAlt = tokens.includes("Alt");
  const expectShift = tokens.includes("Shift");
  const expectedKey = tokens[tokens.length - 1];

  const actualMod = isMac ? Boolean(e.metaKey) : Boolean(e.ctrlKey);
  const actualCtrl = isMac ? Boolean(e.ctrlKey) : false;

  if (actualMod !== expectMod) return false;
  if (actualCtrl !== expectCtrl) return false;
  if (Boolean(e.altKey) !== expectAlt) return false;

  // Special ergonomic support: `?` often arrives with key="?" and shiftKey=true (or false on some IMEs/synthetics).
  if (expectedKey === "/" && expectShift && e.key === "?") {
    return true;
  }

  if (Boolean(e.shiftKey) !== expectShift) return false;

  let actualKey: string | null = null;
  if (e.code === "Space" || e.key === " ") {
    actualKey = "Space";
  } else if (e.code && /^Key([A-Z])$/.test(e.code)) {
    actualKey = e.code.slice(3).toUpperCase();
  } else if (e.code && /^Digit([0-9])$/.test(e.code)) {
    actualKey = e.code.slice(5);
  } else {
    actualKey = normalizeMainKeyToken(e.key ?? "");
  }

  return actualKey === expectedKey;
}

export function formatBindingTokens(binding: string, isMac: boolean): string[] {
  const normalized = normalizeBindingString(binding);
  if (!normalized) return [];
  if (normalized === "Shift+/") {
    return ["?"];
  }
  const tokens = normalized.split("+");
  return tokens.map((tok) => {
    switch (tok) {
      case "Mod":
        return isMac ? "⌘" : "Ctrl";
      case "Ctrl":
        return isMac ? "⌃" : "Ctrl";
      case "Alt":
        return isMac ? "⌥" : "Alt";
      case "Shift":
        return isMac ? "⇧" : "Shift";
      case "ArrowUp":
        return "↑";
      case "ArrowDown":
        return "↓";
      case "ArrowLeft":
        return "←";
      case "ArrowRight":
        return "→";
      case "Escape":
        return "Esc";
      default:
        return tok;
    }
  });
}

export function formatBindingLabel(binding: string, isMac: boolean): string {
  const tokens = formatBindingTokens(binding, isMac);
  if (tokens.length === 0) return "";
  return isMac ? tokens.join("") : tokens.join(" + ");
}

/**
 * Returns true when keyboard events originate from editable inputs or code/rich-text editors
 * (input, textarea, select, contenteditable, role=textbox, CodeMirror, Monaco, MDXEditor).
 */
export function isInputOrEditorTarget(target: EventTarget | null | undefined): boolean {
  if (!target || typeof target !== "object") return false;
  const el = target as {
    tagName?: string;
    isContentEditable?: boolean;
    getAttribute?: (name: string) => string | null;
    closest?: (selector: string) => unknown;
    classList?: { contains?: (cls: string) => boolean };
  };
  const tag = typeof el.tagName === "string" ? el.tagName.toUpperCase() : "";
  if (EDITABLE_TAG_NAMES.has(tag)) return true;
  if (el.isContentEditable === true) return true;
  if (typeof el.getAttribute === "function") {
    const ce = el.getAttribute("contenteditable");
    if (ce === "" || ce === "true" || ce === "plaintext-only") return true;
    if (el.getAttribute("role") === "textbox") return true;
  }
  if (el.classList?.contains) {
    if (el.classList.contains("cm-content") || el.classList.contains("inputarea")) {
      return true;
    }
  }
  if (typeof el.closest === "function") {
    if (
      el.closest(
        'input, textarea, select, [contenteditable="true"], [contenteditable=""], [contenteditable="plaintext-only"], [role="textbox"], .monaco-editor, .cm-editor, .mdxeditor',
      )
    ) {
      return true;
    }
  }
  return false;
}

export function detectKeybindingConflict(
  actionId: KeybindingActionId,
  candidate: string,
  currentMap: KeybindingMap,
): KeybindingActionId | null {
  const norm = normalizeBindingString(candidate);
  if (!norm) return null;
  for (const def of KEYBINDING_DEFINITIONS) {
    if (def.id === actionId) continue;
    const otherNorm = normalizeBindingString(currentMap[def.id]);
    if (otherNorm && otherNorm === norm) {
      return def.id;
    }
  }
  return null;
}

function defaultStorage(storage?: StorageLike): StorageLike | undefined {
  if (storage) return storage;
  if (typeof window !== "undefined" && window.localStorage) return window.localStorage;
  return undefined;
}

function emitKeybindingsChanged(): void {
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    window.dispatchEvent(new CustomEvent(KEYBINDINGS_CHANGED_EVENT));
  }
}

export function readKeybindingOverrides(storage?: StorageLike): Partial<KeybindingMap> {
  try {
    const raw = defaultStorage(storage)?.getItem(KEYBINDINGS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const validIds = new Set<string>(KEYBINDING_DEFINITIONS.map((d) => d.id));
    const out: Partial<KeybindingMap> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (!validIds.has(k) || typeof v !== "string") continue;
      const norm = normalizeBindingString(v);
      if (norm) {
        out[k as KeybindingActionId] = norm;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function readKeybindings(storage?: StorageLike): KeybindingMap {
  const overrides = readKeybindingOverrides(storage);
  const map: KeybindingMap = { ...DEFAULT_KEYBINDINGS };
  const used = new Set<string>();

  // First apply overrides deterministically while preventing persisted duplicates.
  for (const def of KEYBINDING_DEFINITIONS) {
    const candidate = overrides[def.id];
    if (candidate && !used.has(candidate)) {
      map[def.id] = candidate;
      used.add(candidate);
    }
  }
  // Then fill remaining actions with defaults (if a custom action claimed their default, keep default empty only if truly colliding).
  for (const def of KEYBINDING_DEFINITIONS) {
    if (!overrides[def.id]) {
      const defNorm = normalizeBindingString(def.defaultBinding) ?? def.defaultBinding;
      map[def.id] = defNorm;
    }
  }
  return map;
}

export function writeKeybindingOverrides(
  overrides: Partial<KeybindingMap>,
  storage?: StorageLike,
): void {
  try {
    const store = defaultStorage(storage);
    if (!store) return;
    const cleaned: Partial<KeybindingMap> = {};
    for (const def of KEYBINDING_DEFINITIONS) {
      const val = overrides[def.id];
      const norm = val ? normalizeBindingString(val) : null;
      if (norm && norm !== def.defaultBinding) {
        cleaned[def.id] = norm;
      }
    }
    if (Object.keys(cleaned).length === 0) {
      store.removeItem(KEYBINDINGS_STORAGE_KEY);
    } else {
      store.setItem(KEYBINDINGS_STORAGE_KEY, JSON.stringify(cleaned));
    }
    if (!storage) {
      emitKeybindingsChanged();
    }
  } catch {
    // Ignore storage quota errors safely.
  }
}

export function setActionKeybinding(
  actionId: KeybindingActionId,
  candidate: string,
  storage?: StorageLike,
): { ok: boolean; error?: "invalid" | "conflict"; conflictWith?: KeybindingActionId; map: KeybindingMap } {
  const current = readKeybindings(storage);
  const norm = normalizeBindingString(candidate);
  if (!norm) {
    return { ok: false, error: "invalid", map: current };
  }
  const conflict = detectKeybindingConflict(actionId, norm, current);
  if (conflict) {
    return { ok: false, error: "conflict", conflictWith: conflict, map: current };
  }
  const overrides = readKeybindingOverrides(storage);
  const def = KEYBINDING_DEFINITIONS.find((d) => d.id === actionId);
  if (def && norm === def.defaultBinding) {
    delete overrides[actionId];
  } else {
    overrides[actionId] = norm;
  }
  writeKeybindingOverrides(overrides, storage);
  return { ok: true, map: readKeybindings(storage) };
}

export function resetActionKeybinding(actionId: KeybindingActionId, storage?: StorageLike): KeybindingMap {
  const overrides = readKeybindingOverrides(storage);
  delete overrides[actionId];
  writeKeybindingOverrides(overrides, storage);
  return readKeybindings(storage);
}

export function resetAllKeybindings(storage?: StorageLike): KeybindingMap {
  writeKeybindingOverrides({}, storage);
  return { ...DEFAULT_KEYBINDINGS };
}
