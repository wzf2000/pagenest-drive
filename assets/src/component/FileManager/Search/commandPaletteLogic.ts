export interface ShortcutKeyEventLike {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey?: boolean;
  defaultPrevented?: boolean;
  isComposing?: boolean;
  target?: EventTarget | null;
}

export interface ElementLike {
  tagName?: string;
  isContentEditable?: boolean;
  getAttribute?: (name: string) => string | null;
  closest?: (selector: string) => unknown;
}

export interface CommandActionDescriptor {
  id: string;
  title: string;
  subtitle?: string;
  keywords?: string[];
  group: "action" | "navigation";
}

const EDITABLE_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

export const isMacPlatform = (platform?: string, userAgent?: string): boolean => {
  const source = `${platform ?? ""} ${userAgent ?? ""}`.toLowerCase();
  return source.includes("mac") || source.includes("iphone") || source.includes("ipad");
};

export const formatPrimaryShortcut = (isMac: boolean): string => (isMac ? "⌘K" : "Ctrl K");

export const isEditableTarget = (target: EventTarget | null | undefined): boolean => {
  if (!target || typeof target !== "object") {
    return false;
  }

  const el = target as ElementLike;
  const tag = typeof el.tagName === "string" ? el.tagName.toUpperCase() : "";
  if (EDITABLE_TAGS.has(tag)) {
    return true;
  }

  if (el.isContentEditable === true) {
    return true;
  }

  if (typeof el.getAttribute === "function") {
    const contentEditable = el.getAttribute("contenteditable");
    if (contentEditable === "" || contentEditable === "true" || contentEditable === "plaintext-only") {
      return true;
    }
    if (el.getAttribute("role") === "textbox") {
      return true;
    }
  }

  if (typeof el.closest === "function") {
    if (
      el.closest(
        'input, textarea, select, [contenteditable="true"], [contenteditable=""], [contenteditable="plaintext-only"], [role="textbox"], .monaco-editor, .mdxeditor',
      )
    ) {
      return true;
    }
  }

  return false;
};

export const resolvePaletteShortcut = (
  e: ShortcutKeyEventLike,
  opts: {
    isOpen: boolean;
    hasBlockingOverlay: boolean;
    activeElement?: EventTarget | null;
  },
): "toggle" | "open" | null => {
  if (e.isComposing) {
    return null;
  }

  const keyLower = (e.key ?? "").toLowerCase();
  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && keyLower === "k") {
    if (opts.isOpen) {
      return "toggle";
    }
    if (!opts.hasBlockingOverlay) {
      return "toggle";
    }
    return null;
  }

  if (!e.metaKey && !e.ctrlKey && !e.altKey && e.key === "/") {
    if (
      !opts.isOpen &&
      !opts.hasBlockingOverlay &&
      !e.defaultPrevented &&
      !isEditableTarget(e.target) &&
      !isEditableTarget(opts.activeElement)
    ) {
      return "open";
    }
  }

  return null;
};

export const filterCommandActions = <T extends CommandActionDescriptor>(actions: T[], rawQuery: string): T[] => {
  const query = rawQuery.trim().toLowerCase();
  if (!query) {
    return actions;
  }

  const tokens = query.split(/\s+/).filter(Boolean);
  const scored: { item: T; score: number }[] = [];

  for (const item of actions) {
    const title = item.title.toLowerCase();
    const subtitle = (item.subtitle ?? "").toLowerCase();
    const keywords = (item.keywords ?? []).map((k) => k.toLowerCase());
    const haystack = [title, subtitle, ...keywords];

    const matchedAll = tokens.every((token) => haystack.some((field) => field.includes(token)));
    if (!matchedAll) {
      continue;
    }

    let score = 0;
    if (title === query) {
      score = 100;
    } else if (title.startsWith(query)) {
      score = 80;
    } else if (title.includes(query)) {
      score = 60;
    } else if (keywords.some((k) => k.startsWith(query))) {
      score = 50;
    } else if (keywords.some((k) => k.includes(query))) {
      score = 40;
    } else {
      score = 20;
    }

    scored.push({ item, score });
  }

  scored.sort((a, b) => b.score - a.score);
  return scored.map((entry) => entry.item);
};

export const nextActiveIndex = (current: number, delta: number, total: number): number => {
  if (total <= 0) {
    return -1;
  }
  if (current < 0 || current >= total) {
    return delta >= 0 ? 0 : total - 1;
  }
  return (((current + delta) % total) + total) % total;
};
