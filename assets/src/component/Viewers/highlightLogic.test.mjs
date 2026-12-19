import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadHighlightLogic() {
  const fullPath = path.resolve("assets/src/component/Viewers/highlightLogic.ts");
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;
  const mod = { exports: {} };
  new Function("exports", "module", transpiled)(mod.exports, mod);
  return mod.exports;
}

test("normalizeClientRects normalizes, clips, filters degenerate rects, and merges same-line spans", () => {
  const { normalizeClientRects } = loadHighlightLogic();
  const page = { left: 100, top: 200, width: 500, height: 1000 };
  const clientRects = [
    // Two adjacent spans on the same line -> merged into one smooth rect
    { left: 150, top: 300, width: 100, height: 20 },
    { left: 252, top: 301, width: 100, height: 20 },
    // Degenerate zero-width rect -> dropped
    { left: 200, top: 400, width: 0, height: 20 },
    // Second line slightly overflowing right edge -> clipped to 1.0
    { left: 450, top: 340, width: 200, height: 20 },
  ];

  const rects = normalizeClientRects(clientRects, page);
  assert.equal(rects.length, 2);
  assert.equal(rects[0].x, 0.1);
  assert.equal(rects[0].y, 0.1);
  assert.equal(rects[0].w, 0.404);
  assert.equal(rects[1].x, 0.7);
  assert.equal(rects[1].w, 0.3);
});

test("sanitizeHighlightRects enforces bounds, finite values, and max count", () => {
  const { sanitizeHighlightRects } = loadHighlightLogic();
  const raw = [
    { x: 0.1, y: 0.2, w: 0.5, h: 0.05 },
    { x: Number.NaN, y: 0.2, w: 0.2, h: 0.05 },
    { x: 0.2, y: 0.2, w: 0, h: 0.05 },
    { x: 0.85, y: 0.9, w: 0.5, h: 0.5 },
  ];
  const out = sanitizeHighlightRects(raw, 2);
  assert.equal(out.length, 2);
  assert.deepEqual(out[0], { x: 0.1, y: 0.2, w: 0.5, h: 0.05 });
  assert.deepEqual(out[1], { x: 0.85, y: 0.9, w: 0.15, h: 0.1 });
});

test("extractQuoteContext and findQuoteOccurrenceRange disambiguate repeated quotes", () => {
  const { extractQuoteContext, findQuoteOccurrenceRange } = loadHighlightLogic();
  const doc = "Alpha beta key phrase gamma delta. Later section says: epsilon key phrase zeta eta.";
  const secondIdx = doc.indexOf("key phrase", 20);
  const ctx = extractQuoteContext(doc, secondIdx, secondIdx + "key phrase".length, 20);
  assert.ok(ctx.prefix.includes("epsilon"));
  assert.ok(ctx.suffix.includes("zeta"));

  const matched = findQuoteOccurrenceRange(doc, "key phrase", ctx.prefix, ctx.suffix);
  assert.deepEqual(matched, { start: secondIdx, end: secondIdx + "key phrase".length });
});

test("clampFloatingToolbarPosition flips below when near top edge and stays in bounds", () => {
  const { clampFloatingToolbarPosition } = loadHighlightLogic();
  const topEdge = clampFloatingToolbarPosition({ left: 10, top: 12, width: 60, height: 18 }, 390, 844, 280, 44);
  assert.equal(topEdge.placement, "below");
  assert.ok(topEdge.left >= 10);
  assert.ok(topEdge.left + 280 <= 380);

  const mid = clampFloatingToolbarPosition({ left: 400, top: 300, width: 120, height: 22 }, 1280, 800, 280, 44);
  assert.equal(mid.placement, "above");
  assert.equal(mid.top, 248);
});
