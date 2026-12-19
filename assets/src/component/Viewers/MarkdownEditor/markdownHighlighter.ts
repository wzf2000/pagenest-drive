import type { ReadingAnnotationDTO } from "../../../api/extReading.ts";
import { findQuoteOccurrenceRange, HIGHLIGHT_PALETTE, type HighlightColor } from "../highlightLogic.ts";

const LAYER_CLASS = "pn-md-hl-layer";
const RECT_CLASS = "pn-md-hl-rect";
const ANN_ID_ATTR = "data-pn-ann-id";
const PULSE_CLASS = "pn-md-hl-pulse";
const SKIP_SELECTOR = "pre, code, .cm-editor, .cm-content, .katex, .MathJax, a[href], button, script, style, textarea, input";

export function clearMarkdownHighlights(root: HTMLElement | null | undefined): void {
  if (!root) return;
  root.querySelectorAll(`:scope > .${LAYER_CLASS}`).forEach((el) => el.remove());
}

interface IndexedTextNode {
  node: Text;
  start: number;
  end: number;
}

function collectEligibleTextNodes(root: HTMLElement): { nodes: IndexedTextNode[]; fullText: string } {
  const nodes: IndexedTextNode[] = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent || !node.nodeValue) {
        return NodeFilter.FILTER_REJECT;
      }
      if (parent.closest(SKIP_SELECTOR) || parent.closest(`.${LAYER_CLASS}`)) {
        return NodeFilter.FILTER_REJECT;
      }
      return NodeFilter.FILTER_ACCEPT;
    },
  });

  let cursor = 0;
  let fullText = "";
  let current = walker.nextNode();
  while (current) {
    const textNode = current as Text;
    const len = textNode.nodeValue?.length ?? 0;
    if (len > 0) {
      nodes.push({ node: textNode, start: cursor, end: cursor + len });
      fullText += textNode.nodeValue ?? "";
      cursor += len;
    }
    current = walker.nextNode();
  }
  return { nodes, fullText };
}

function getPixelRectsForRange(
  nodes: IndexedTextNode[],
  rangeStart: number,
  rangeEnd: number,
  containerRect: DOMRect,
): Array<{ left: number; top: number; width: number; height: number }> {
  const slices: Array<{ node: Text; localStart: number; localEnd: number }> = [];
  for (const item of nodes) {
    if (item.end <= rangeStart) continue;
    if (item.start >= rangeEnd) break;
    const localStart = Math.max(0, rangeStart - item.start);
    const localEnd = Math.min(item.end - item.start, rangeEnd - item.start);
    if (localEnd > localStart) {
      slices.push({ node: item.node, localStart, localEnd });
    }
  }
  if (slices.length === 0) return [];

  const raw: Array<{ left: number; top: number; width: number; height: number }> = [];
  for (const s of slices) {
    try {
      const range = document.createRange();
      range.setStart(s.node, s.localStart);
      range.setEnd(s.node, s.localEnd);
      const clientRects = range.getClientRects();
      for (let i = 0; i < clientRects.length; i++) {
        const cr = clientRects[i];
        if (cr.width <= 1 || cr.height <= 1) continue;
        raw.push({
          left: cr.left - containerRect.left,
          top: cr.top - containerRect.top,
          width: cr.width,
          height: cr.height,
        });
      }
    } catch {
      // Skip partial boundaries safely without mutating the editor DOM.
    }
  }

  // Merge adjacent rects on the same horizontal line for smooth unbroken highlighter strokes.
  raw.sort((a, b) => {
    const cyA = a.top + a.height / 2;
    const cyB = b.top + b.height / 2;
    if (Math.abs(cyA - cyB) <= Math.min(a.height, b.height) * 0.55) {
      return a.left - b.left;
    }
    return cyA - cyB;
  });

  const merged: Array<{ left: number; top: number; width: number; height: number }> = [];
  for (const r of raw) {
    const last = merged[merged.length - 1];
    if (last) {
      const cyLast = last.top + last.height / 2;
      const cyCur = r.top + r.height / 2;
      const minH = Math.min(last.height, r.height);
      const sameLine = Math.abs(cyLast - cyCur) <= minH * 0.55;
      const gapX = r.left - (last.left + last.width);
      if (sameLine && gapX <= 6) {
        const nx = Math.min(last.left, r.left);
        const ny = Math.min(last.top, r.top);
        const nx2 = Math.max(last.left + last.width, r.left + r.width);
        const ny2 = Math.max(last.top + last.height, r.top + r.height);
        last.left = nx;
        last.top = ny;
        last.width = nx2 - nx;
        last.height = ny2 - ny;
        continue;
      }
    }
    merged.push({ ...r });
  }
  return merged;
}

/**
 * Renders a non-invasive, pointer-events-none highlight overlay layer inside the rendered
 * Markdown container without mutating MDXEditor/Lexical text nodes.
 */
export function applyMarkdownHighlights(root: HTMLElement | null | undefined, annotations: ReadingAnnotationDTO[]): void {
  if (!root) return;
  clearMarkdownHighlights(root);
  if (!annotations || annotations.length === 0) return;

  const candidates = annotations.filter((a) => Boolean(a.quote && a.quote.trim()));
  if (candidates.length === 0) return;

  const { nodes, fullText } = collectEligibleTextNodes(root);
  if (nodes.length === 0 || !fullText) return;

  const containerRect = root.getBoundingClientRect();
  if (containerRect.width <= 0 || containerRect.height <= 0) return;

  const layer = document.createElement("div");
  layer.className = LAYER_CLASS;
  layer.setAttribute("aria-hidden", "true");
  const frag = document.createDocumentFragment();
  let count = 0;

  for (const ann of candidates) {
    const matched = findQuoteOccurrenceRange(fullText, ann.quote ?? "", ann.anchor?.prefix, ann.anchor?.suffix);
    if (!matched) continue;
    const rects = getPixelRectsForRange(nodes, matched.start, matched.end, containerRect);
    if (rects.length === 0) continue;
    const color: HighlightColor =
      ann.color === "amber" || ann.color === "sky" || ann.color === "rose" ? ann.color : "sage";
    const pal = HIGHLIGHT_PALETTE[color];
    for (const r of rects) {
      const el = document.createElement("div");
      el.className = `${RECT_CLASS} pn-md-hl-${color}`;
      el.setAttribute(ANN_ID_ATTR, ann.id);
      el.setAttribute("data-pn-hl", "true");
      el.style.left = `${r.left.toFixed(1)}px`;
      el.style.top = `${(r.top + 1).toFixed(1)}px`;
      el.style.width = `${r.width.toFixed(1)}px`;
      el.style.height = `${Math.max(8, r.height - 2).toFixed(1)}px`;
      el.style.setProperty("--pn-hl-accent", pal.accent);
      frag.appendChild(el);
      count += 1;
    }
  }

  if (count > 0) {
    layer.appendChild(frag);
    root.appendChild(layer);
  }
}

export function findMarkdownAnnotationAtPoint(root: HTMLElement | null | undefined, clientX: number, clientY: number): string | null {
  if (!root) return null;
  const rects = root.querySelectorAll<HTMLElement>(`.${RECT_CLASS}[${ANN_ID_ATTR}]`);
  for (let i = rects.length - 1; i >= 0; i--) {
    const b = rects[i].getBoundingClientRect();
    if (clientX >= b.left - 2 && clientX <= b.right + 2 && clientY >= b.top - 2 && clientY <= b.bottom + 2) {
      return rects[i].getAttribute(ANN_ID_ATTR);
    }
  }
  return null;
}

export function isSelectionInsideSkippableMarkdownNode(node: Node | null): boolean {
  const el = node && node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node?.parentElement;
  if (!el) return true;
  return Boolean(el.closest(SKIP_SELECTOR));
}

export function pulseMarkdownAnnotation(root: HTMLElement | null | undefined, annotationId: string): boolean {
  if (!root) return false;
  const rects = Array.from(
    root.querySelectorAll<HTMLElement>(`.${RECT_CLASS}[${ANN_ID_ATTR}="${CSS.escape(annotationId)}"]`),
  );
  if (rects.length === 0) return false;
  rects[0].scrollIntoView({ behavior: "smooth", block: "center" });
  rects.forEach((m) => {
    m.classList.remove(PULSE_CLASS);
    void m.offsetWidth;
    m.classList.add(PULSE_CLASS);
    window.setTimeout(() => {
      m.classList.remove(PULSE_CLASS);
    }, 1900);
  });
  return true;
}
