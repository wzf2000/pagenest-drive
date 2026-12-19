export type HighlightColor = "sage" | "amber" | "sky" | "rose";

export interface AnnotationRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface RectLike {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface HighlightPaletteEntry {
  accent: string;
  lightFill: string;
  darkFill: string;
  lightBorder: string;
  darkBorder: string;
}

export const MAX_HIGHLIGHT_RECTS = 40;
export const MAX_ANCHOR_CONTEXT_CHARS = 120;

export const HIGHLIGHT_COLORS: HighlightColor[] = ["sage", "amber", "sky", "rose"];

export const HIGHLIGHT_PALETTE: Record<HighlightColor, HighlightPaletteEntry> = {
  sage: {
    accent: "#355848",
    lightFill: "rgba(96, 152, 122, 0.28)",
    darkFill: "rgba(124, 176, 150, 0.28)",
    lightBorder: "rgba(53, 88, 72, 0.45)",
    darkBorder: "rgba(124, 176, 150, 0.55)",
  },
  amber: {
    accent: "#B45309",
    lightFill: "rgba(225, 166, 62, 0.30)",
    darkFill: "rgba(225, 170, 74, 0.26)",
    lightBorder: "rgba(180, 83, 9, 0.45)",
    darkBorder: "rgba(225, 170, 74, 0.55)",
  },
  sky: {
    accent: "#0369A1",
    lightFill: "rgba(74, 150, 206, 0.26)",
    darkFill: "rgba(96, 165, 214, 0.26)",
    lightBorder: "rgba(3, 105, 161, 0.45)",
    darkBorder: "rgba(96, 165, 214, 0.55)",
  },
  rose: {
    accent: "#BE123C",
    lightFill: "rgba(214, 102, 124, 0.26)",
    darkFill: "rgba(224, 120, 140, 0.26)",
    lightBorder: "rgba(190, 18, 60, 0.42)",
    darkBorder: "rgba(224, 120, 140, 0.55)",
  },
};

function round4(n: number): number {
  return Math.round(n * 10000) / 10000;
}

function clamp01(n: number): number {
  if (!Number.isFinite(n)) return 0;
  if (n < 0) return 0;
  if (n > 1) return 1;
  return n;
}

/**
 * Converts client DOMRects into normalized [0, 1] page-relative rectangles, dropping degenerate rects.
 */
export function normalizeClientRects(
  clientRects: ArrayLike<RectLike>,
  pageRect: RectLike,
  maxRects: number = MAX_HIGHLIGHT_RECTS,
): AnnotationRect[] {
  if (!pageRect || pageRect.width <= 0 || pageRect.height <= 0 || maxRects <= 0) {
    return [];
  }
  const out: AnnotationRect[] = [];
  for (let i = 0; i < clientRects.length; i++) {
    const r = clientRects[i];
    if (!r || !Number.isFinite(r.left) || !Number.isFinite(r.top) || r.width <= 0 || r.height <= 0) {
      continue;
    }
    const rawX1 = (r.left - pageRect.left) / pageRect.width;
    const rawY1 = (r.top - pageRect.top) / pageRect.height;
    const rawX2 = (r.left + r.width - pageRect.left) / pageRect.width;
    const rawY2 = (r.top + r.height - pageRect.top) / pageRect.height;

    const x1 = clamp01(rawX1);
    const y1 = clamp01(rawY1);
    const x2 = clamp01(rawX2);
    const y2 = clamp01(rawY2);
    const w = x2 - x1;
    const h = y2 - y1;
    if (w < 0.001 || h < 0.001) {
      continue;
    }
    out.push({
      x: round4(x1),
      y: round4(y1),
      w: round4(Math.min(w, 1 - x1)),
      h: round4(Math.min(h, 1 - y1)),
    });
  }
  return mergeLineRects(out, maxRects);
}

/**
 * Merges adjacent or overlapping rectangles on the same text line so multi-span PDF text layers
 * render smooth, continuous highlighter strokes while staying under maxRects.
 */
export function mergeLineRects(rects: AnnotationRect[], maxRects: number = MAX_HIGHLIGHT_RECTS): AnnotationRect[] {
  const valid = sanitizeHighlightRects(rects, 200);
  if (valid.length <= 1) {
    return valid.slice(0, maxRects);
  }
  const sorted = [...valid].sort((a, b) => {
    const cyA = a.y + a.h / 2;
    const cyB = b.y + b.h / 2;
    const tol = Math.min(a.h, b.h) * 0.55;
    if (Math.abs(cyA - cyB) <= Math.max(0.004, tol)) {
      return a.x - b.x;
    }
    return cyA - cyB;
  });

  const merged: AnnotationRect[] = [];
  for (const r of sorted) {
    const last = merged[merged.length - 1];
    if (last) {
      const cyLast = last.y + last.h / 2;
      const cyCur = r.y + r.h / 2;
      const minH = Math.min(last.h, r.h);
      const overlapY = Math.min(last.y + last.h, r.y + r.h) - Math.max(last.y, r.y);
      const sameLine = Math.abs(cyLast - cyCur) <= Math.max(0.004, minH * 0.55) || overlapY > minH * 0.45;
      const gapX = r.x - (last.x + last.w);
      if (sameLine && gapX <= 0.015) {
        const nx = Math.min(last.x, r.x);
        const ny = Math.min(last.y, r.y);
        const nx2 = Math.min(1, Math.max(last.x + last.w, r.x + r.w));
        const ny2 = Math.min(1, Math.max(last.y + last.h, r.y + r.h));
        last.x = round4(nx);
        last.y = round4(ny);
        last.w = round4(Math.max(0.001, nx2 - nx));
        last.h = round4(Math.max(0.001, ny2 - ny));
        continue;
      }
    }
    merged.push({ ...r });
  }

  return merged.slice(0, maxRects);
}

/**
 * Validates and normalizes incoming persisted rects before rendering overlay layers.
 */
export function sanitizeHighlightRects(
  rects: AnnotationRect[] | undefined | null,
  maxRects: number = MAX_HIGHLIGHT_RECTS,
): AnnotationRect[] {
  if (!Array.isArray(rects) || rects.length === 0 || maxRects <= 0) {
    return [];
  }
  const out: AnnotationRect[] = [];
  for (const r of rects) {
    if (
      !r ||
      !Number.isFinite(r.x) ||
      !Number.isFinite(r.y) ||
      !Number.isFinite(r.w) ||
      !Number.isFinite(r.h) ||
      r.w <= 0 ||
      r.h <= 0
    ) {
      continue;
    }
    const x = clamp01(r.x);
    const y = clamp01(r.y);
    const w = Math.min(clamp01(r.w), 1 - x);
    const h = Math.min(clamp01(r.h), 1 - y);
    if (w <= 0.0005 || h <= 0.0005) {
      continue;
    }
    out.push({ x: round4(x), y: round4(y), w: round4(w), h: round4(h) });
    if (out.length >= maxRects) {
      break;
    }
  }
  return out;
}

/**
 * Extracts bounded prefix and suffix context around a selection offset in a text block.
 */
export function extractQuoteContext(
  fullText: string,
  startOffset: number,
  endOffset: number,
  maxLen: number = MAX_ANCHOR_CONTEXT_CHARS,
): { prefix: string; suffix: string } {
  if (!fullText || maxLen <= 0) {
    return { prefix: "", suffix: "" };
  }
  const s = Math.max(0, Math.min(fullText.length, startOffset));
  const e = Math.max(s, Math.min(fullText.length, endOffset));
  const rawPrefix = fullText.slice(Math.max(0, s - maxLen * 2), s).replace(/\s+/g, " ").trimStart();
  const rawSuffix = fullText.slice(e, Math.min(fullText.length, e + maxLen * 2)).replace(/\s+/g, " ").trimEnd();
  return {
    prefix: rawPrefix.slice(Math.max(0, rawPrefix.length - maxLen)).trim(),
    suffix: rawSuffix.slice(0, maxLen).trim(),
  };
}

function suffixMatchScore(text: string, target: string): number {
  const a = text.replace(/\s+/g, " ").trimEnd();
  const b = target.replace(/\s+/g, " ").trimEnd();
  if (!a || !b) return 0;
  let score = 0;
  const max = Math.min(a.length, b.length);
  for (let i = 1; i <= max; i++) {
    if (a[a.length - i] === b[b.length - i]) {
      score += 1;
    } else {
      break;
    }
  }
  return score;
}

function prefixMatchScore(text: string, target: string): number {
  const a = text.replace(/\s+/g, " ").trimStart();
  const b = target.replace(/\s+/g, " ").trimStart();
  if (!a || !b) return 0;
  let score = 0;
  const max = Math.min(a.length, b.length);
  for (let i = 0; i < max; i++) {
    if (a[i] === b[i]) {
      score += 1;
    } else {
      break;
    }
  }
  return score;
}

/**
 * Finds the best-matching [start, end) character range for a saved highlight quote inside fullText,
 * using optional prefix/suffix context to disambiguate repeated phrases.
 */
export function findQuoteOccurrenceRange(
  fullText: string,
  quote: string,
  prefix?: string,
  suffix?: string,
): { start: number; end: number } | null {
  if (!fullText || !quote) {
    return null;
  }
  const needle = quote.trim();
  if (!needle) {
    return null;
  }

  const candidates: Array<{ start: number; end: number; score: number }> = [];
  let searchFrom = 0;
  while (searchFrom < fullText.length) {
    const idx = fullText.indexOf(needle, searchFrom);
    if (idx < 0) {
      break;
    }
    const end = idx + needle.length;
    let score = 0;
    if (prefix) {
      const ctxBefore = fullText.slice(Math.max(0, idx - Math.max(prefix.length * 2, 160)), idx);
      score += suffixMatchScore(ctxBefore, prefix);
    }
    if (suffix) {
      const ctxAfter = fullText.slice(end, Math.min(fullText.length, end + Math.max(suffix.length * 2, 160)));
      score += prefixMatchScore(ctxAfter, suffix);
    }
    candidates.push({ start: idx, end, score });
    searchFrom = idx + Math.max(1, needle.length);
    if (candidates.length >= 25) {
      break;
    }
  }

  if (candidates.length === 0) {
    return null;
  }
  candidates.sort((a, b) => b.score - a.score || a.start - b.start);
  return { start: candidates[0].start, end: candidates[0].end };
}

/**
 * Computes a viewport-clamped position for the floating highlight toolbar above or below a selection.
 */
export function clampFloatingToolbarPosition(
  selectionRect: RectLike,
  viewportWidth: number,
  viewportHeight: number,
  toolbarWidth: number = 290,
  toolbarHeight: number = 44,
  margin: number = 10,
): { top: number; left: number; placement: "above" | "below" } {
  const centerX = selectionRect.left + selectionRect.width / 2;
  const left = Math.max(margin, Math.min(viewportWidth - toolbarWidth - margin, Math.round(centerX - toolbarWidth / 2)));
  const aboveTop = selectionRect.top - toolbarHeight - 8;
  if (aboveTop >= margin) {
    return { top: Math.round(aboveTop), left, placement: "above" };
  }
  const belowTop = Math.min(viewportHeight - toolbarHeight - margin, Math.round(selectionRect.top + selectionRect.height + 8));
  return { top: Math.max(margin, belowTop), left, placement: "below" };
}
