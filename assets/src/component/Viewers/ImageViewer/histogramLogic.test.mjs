import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./histogramLogic.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const mod = {};
new Function("exports", compiled)(mod);

const {
  computeHistogramFromRgba,
  computeScaledSampleSize,
  isHistogramSupportedFileName,
  formatClipPercent,
  normalizeHistogramBins,
} = mod;

test("isHistogramSupportedFileName accepts raster images and excludes SVG and non-images", () => {
  assert.equal(isHistogramSupportedFileName("sunset.JPG"), true);
  assert.equal(isHistogramSupportedFileName("portrait.webp"), true);
  assert.equal(isHistogramSupportedFileName("sample.png"), true);
  assert.equal(isHistogramSupportedFileName("raw.avif"), true);
  assert.equal(isHistogramSupportedFileName("logo.svg"), false);
  assert.equal(isHistogramSupportedFileName("paper.pdf"), false);
  assert.equal(isHistogramSupportedFileName("noext"), false);
  assert.equal(isHistogramSupportedFileName(""), false);
});

test("computeScaledSampleSize caps longest edge at 320px preserving aspect ratio", () => {
  assert.deepEqual(computeScaledSampleSize(6000, 4000, 320), { width: 320, height: 213 });
  assert.deepEqual(computeScaledSampleSize(1200, 2400, 320), { width: 160, height: 320 });
  assert.deepEqual(computeScaledSampleSize(200, 100, 320), { width: 200, height: 100 });
  assert.deepEqual(computeScaledSampleSize(0, 100, 320), { width: 0, height: 0 });
  assert.deepEqual(computeScaledSampleSize(Number.NaN, 100, 320), { width: 0, height: 0 });
});

test("computeHistogramFromRgba computes RGB, Rec.709 luminance, clipping, and skips transparent pixels", () => {
  // 4 opaque pixels: pure black, pure white, pure red, mid gray; plus 1 transparent pixel
  const rgba = new Uint8ClampedArray([
    0, 0, 0, 255,
    255, 255, 255, 255,
    255, 0, 0, 255,
    128, 128, 128, 255,
    0, 0, 0, 0, // ignored
  ]);
  const hist = computeHistogramFromRgba(rgba);
  assert.equal(hist.totalPixels, 4);
  assert.equal(hist.r[0], 1);
  assert.equal(hist.r[128], 1);
  assert.equal(hist.r[255], 2);
  assert.equal(hist.g[0], 2);
  assert.equal(hist.g[255], 1);
  assert.equal(hist.b[0], 2);
  // Rec.709 luma of pure red (255,0,0) = round(0.2126 * 255) = 54
  assert.equal(hist.luma[54], 1);
  assert.equal(hist.luma[0], 1);
  assert.equal(hist.luma[255], 1);
  assert.equal(hist.luma[128], 1);
  assert.equal(hist.shadowClipCount, 1);
  assert.equal(hist.highlightClipCount, 1);
  assert.equal(hist.shadowClipRatio, 0.25);
  assert.equal(hist.highlightClipRatio, 0.25);
  assert.equal(hist.maxCount, 2);
  assert.ok(Math.abs(hist.meanLuminance - (0 + 255 + 54 + 128) / 4) < 0.01);
});

test("formatClipPercent and normalizeHistogramBins handle empty and edge ratios", () => {
  assert.equal(formatClipPercent(0), "0%");
  assert.equal(formatClipPercent(0.0005), "<0.1%");
  assert.equal(formatClipPercent(0.023), "2.3%");
  assert.equal(formatClipPercent(0.184), "18%");
  const norm = normalizeHistogramBins(new Uint32Array([0, 5, 10]), 10);
  assert.equal(norm[0], 0);
  assert.equal(norm[1], 0.5);
  assert.equal(norm[2], 1);
  const zeroNorm = normalizeHistogramBins(new Uint32Array([1, 2]), 0);
  assert.equal(zeroNorm[0], 0);
});
