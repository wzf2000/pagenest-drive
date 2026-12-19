import type { ReadingAnnotationDTO } from "../../api/extReading.ts";
import {
  extractQuoteContext,
  HIGHLIGHT_PALETTE,
  normalizeClientRects,
  sanitizeHighlightRects,
  type AnnotationRect,
  type HighlightColor,
  type RectLike,
} from "./highlightLogic.ts";

export interface PdfSelectionSnapshot {
  page: number;
  quote: string;
  rects: AnnotationRect[];
  prefix: string;
  suffix: string;
  viewportRect: RectLike;
}

const STYLE_ID = "pagenest-highlight-styles";
const LAYER_CLASS = "pn-hl-layer";
const RECT_CLASS = "pn-hl-rect";
const PULSE_CLASS = "pn-hl-pulse";

export function isSameOriginIframe(iframe: HTMLIFrameElement | null): boolean {
  if (!iframe) return false;
  try {
    const win = iframe.contentWindow;
    if (!win) return false;
    return win.location.origin === window.location.origin;
  } catch {
    return false;
  }
}

export function ensurePdfHighlightStyles(doc: Document): void {
  if (doc.getElementById(STYLE_ID)) {
    return;
  }
  const style = doc.createElement("style");
  style.id = STYLE_ID;
  style.textContent = `
    .${LAYER_CLASS} {
      position: absolute;
      inset: 0;
      pointer-events: none;
      z-index: 2;
      overflow: hidden;
    }
    .${RECT_CLASS} {
      position: absolute;
      border-radius: 2px;
      box-sizing: border-box;
      pointer-events: none;
      transition: opacity 150ms ease, box-shadow 150ms ease;
    }
    :root.is-light .${RECT_CLASS} {
      mix-blend-mode: multiply;
    }
    :root.is-dark .${RECT_CLASS} {
      mix-blend-mode: screen;
    }
    :root.is-light .${RECT_CLASS}.pn-hl-sage { background: ${HIGHLIGHT_PALETTE.sage.lightFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.sage.lightBorder}; }
    :root.is-light .${RECT_CLASS}.pn-hl-amber { background: ${HIGHLIGHT_PALETTE.amber.lightFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.amber.lightBorder}; }
    :root.is-light .${RECT_CLASS}.pn-hl-sky { background: ${HIGHLIGHT_PALETTE.sky.lightFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.sky.lightBorder}; }
    :root.is-light .${RECT_CLASS}.pn-hl-rose { background: ${HIGHLIGHT_PALETTE.rose.lightFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.rose.lightBorder}; }
    :root.is-dark .${RECT_CLASS}.pn-hl-sage { background: ${HIGHLIGHT_PALETTE.sage.darkFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.sage.darkBorder}; }
    :root.is-dark .${RECT_CLASS}.pn-hl-amber { background: ${HIGHLIGHT_PALETTE.amber.darkFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.amber.darkBorder}; }
    :root.is-dark .${RECT_CLASS}.pn-hl-sky { background: ${HIGHLIGHT_PALETTE.sky.darkFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.sky.darkBorder}; }
    :root.is-dark .${RECT_CLASS}.pn-hl-rose { background: ${HIGHLIGHT_PALETTE.rose.darkFill}; border-bottom: 1.5px solid ${HIGHLIGHT_PALETTE.rose.darkBorder}; }
    @keyframes pn-hl-pulse {
      0% { box-shadow: 0 0 0 0 rgba(53, 88, 72, 0.55); opacity: 1; }
      50% { box-shadow: 0 0 0 4px rgba(53, 88, 72, 0.25); opacity: 1; }
      100% { box-shadow: 0 0 0 0 rgba(53, 88, 72, 0); opacity: 1; }
    }
    .${RECT_CLASS}.${PULSE_CLASS} {
      animation: pn-hl-pulse 600ms ease-in-out 3;
      outline: 2px solid currentColor;
      z-index: 4;
    }
  `;
  (doc.head || doc.documentElement).appendChild(style);
}

export function renderPdfPageHighlights(doc: Document, annotations: ReadingAnnotationDTO[]): void {
  ensurePdfHighlightStyles(doc);
  const byPage = new Map<number, ReadingAnnotationDTO[]>();
  for (const ann of annotations) {
    const pageNum = ann.anchor?.page;
    const rects = sanitizeHighlightRects(ann.anchor?.rects);
    if (!pageNum || pageNum < 1 || rects.length === 0) {
      continue;
    }
    const list = byPage.get(pageNum);
    if (list) {
      list.push(ann);
    } else {
      byPage.set(pageNum, [ann]);
    }
  }

  const pageEls = doc.querySelectorAll<HTMLElement>(".page[data-page-number]");
  pageEls.forEach((pageEl) => {
    const pageNum = Number(pageEl.getAttribute("data-page-number"));
    const pageAnns = byPage.get(pageNum) ?? [];
    let layer = pageEl.querySelector<HTMLElement>(`:scope > .${LAYER_CLASS}`);

    if (pageAnns.length === 0) {
      if (layer) {
        layer.remove();
      }
      return;
    }

    if (!layer) {
      layer = doc.createElement("div");
      layer.className = LAYER_CLASS;
      layer.setAttribute("aria-hidden", "true");
      pageEl.appendChild(layer);
    }

    layer.textContent = "";
    const frag = doc.createDocumentFragment();
    for (const ann of pageAnns) {
      const rects = sanitizeHighlightRects(ann.anchor?.rects);
      const color: HighlightColor =
        ann.color === "amber" || ann.color === "sky" || ann.color === "rose" ? ann.color : "sage";
      for (const r of rects) {
        const el = doc.createElement("div");
        el.className = `${RECT_CLASS} pn-hl-${color}`;
        el.setAttribute("data-pn-ann-id", ann.id);
        el.style.left = `${(r.x * 100).toFixed(4)}%`;
        el.style.top = `${(r.y * 100).toFixed(4)}%`;
        el.style.width = `${(r.w * 100).toFixed(4)}%`;
        el.style.height = `${(r.h * 100).toFixed(4)}%`;
        frag.appendChild(el);
      }
    }
    layer.appendChild(frag);
  });
}

export function capturePdfSelection(iframe: HTMLIFrameElement): PdfSelectionSnapshot | null {
  if (!isSameOriginIframe(iframe)) {
    return null;
  }
  const win = iframe.contentWindow;
  const doc = iframe.contentDocument;
  if (!win || !doc) return null;

  const sel = win.getSelection?.();
  if (!sel || sel.isCollapsed || sel.rangeCount === 0) {
    return null;
  }
  const quote = sel.toString().replace(/\s+/g, " ").trim();
  if (!quote) {
    return null;
  }
  const range = sel.getRangeAt(0);
  const startEl =
    range.startContainer.nodeType === Node.ELEMENT_NODE
      ? (range.startContainer as Element)
      : range.startContainer.parentElement;
  const pageEl = startEl?.closest?.(".page[data-page-number]") as HTMLElement | null;
  if (!pageEl) {
    return null;
  }
  const pageNum = Number(pageEl.getAttribute("data-page-number"));
  if (!Number.isFinite(pageNum) || pageNum < 1) {
    return null;
  }

  const pageRect = pageEl.getBoundingClientRect();
  const rects = normalizeClientRects(range.getClientRects(), pageRect);
  if (rects.length === 0) {
    return null;
  }

  let prefix = "";
  let suffix = "";
  const textLayer = pageEl.querySelector(".textLayer");
  const fullText = (textLayer?.textContent ?? "").replace(/\s+/g, " ");
  const pos = fullText.indexOf(quote);
  if (pos >= 0) {
    const ctx = extractQuoteContext(fullText, pos, pos + quote.length);
    prefix = ctx.prefix;
    suffix = ctx.suffix;
  }

  const iframeRect = iframe.getBoundingClientRect();
  const rangeRect = range.getBoundingClientRect();
  const viewportRect: RectLike = {
    left: iframeRect.left + rangeRect.left,
    top: iframeRect.top + rangeRect.top,
    width: rangeRect.width,
    height: rangeRect.height,
  };

  return { page: pageNum, quote, rects, prefix, suffix, viewportRect };
}

export function findAnnotationAtPdfPoint(doc: Document, clientX: number, clientY: number): string | null {
  const rects = doc.querySelectorAll<HTMLElement>(`.${RECT_CLASS}[data-pn-ann-id]`);
  for (let i = rects.length - 1; i >= 0; i--) {
    const el = rects[i];
    const b = el.getBoundingClientRect();
    if (clientX >= b.left - 2 && clientX <= b.right + 2 && clientY >= b.top - 2 && clientY <= b.bottom + 2) {
      return el.getAttribute("data-pn-ann-id");
    }
  }
  return null;
}

export function pulsePdfAnnotation(doc: Document, annotationId: string): boolean {
  const matches = Array.from(
    doc.querySelectorAll<HTMLElement>(`.${RECT_CLASS}[data-pn-ann-id="${CSS.escape(annotationId)}"]`),
  );
  if (matches.length === 0) {
    return false;
  }
  matches[0].scrollIntoView({ behavior: "smooth", block: "center" });
  matches.forEach((el) => {
    el.classList.remove(PULSE_CLASS);
    void el.offsetWidth;
    el.classList.add(PULSE_CLASS);
    window.setTimeout(() => {
      el.classList.remove(PULSE_CLASS);
    }, 1900);
  });
  return true;
}

export function cleanupPdfHighlightArtifacts(doc: Document | null | undefined): void {
  if (!doc) return;
  doc.querySelectorAll(`.${LAYER_CLASS}`).forEach((el) => el.remove());
  doc.getElementById(STYLE_ID)?.remove();
}
