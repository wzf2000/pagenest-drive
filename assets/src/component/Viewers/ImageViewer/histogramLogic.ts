export const HISTOGRAM_MAX_SIDE = 320;
export const HISTOGRAM_BINS = 256;
export const HISTOGRAM_CLIP_LOW = 1;
export const HISTOGRAM_CLIP_HIGH = 254;

export type HistogramChannel = "luma" | "r" | "g" | "b";

export interface HistogramData {
  r: Uint32Array;
  g: Uint32Array;
  b: Uint32Array;
  luma: Uint32Array;
  totalPixels: number;
  maxCount: number;
  shadowClipCount: number;
  highlightClipCount: number;
  shadowClipRatio: number;
  highlightClipRatio: number;
  meanLuminance: number;
}

export interface SampleDimensions {
  width: number;
  height: number;
}

const SUPPORTED_RASTER_EXTS = new Set([
  "jpg",
  "jpeg",
  "png",
  "webp",
  "gif",
  "bmp",
  "avif",
  "heic",
  "heif",
  "tif",
  "tiff",
]);

/**
 * Reports whether the given file name represents a raster image suitable for offscreen
 * Canvas RGB + luminance histogram sampling. Vector formats (SVG) and non-images are skipped.
 */
export function isHistogramSupportedFileName(name: string | undefined | null): boolean {
  if (!name || typeof name !== "string") {
    return false;
  }
  const clean = name.trim().toLowerCase();
  const dot = clean.lastIndexOf(".");
  if (dot <= 0 || dot === clean.length - 1) {
    return false;
  }
  return SUPPORTED_RASTER_EXTS.has(clean.slice(dot + 1));
}

/**
 * Scales source image dimensions so the longest edge does not exceed maxSide, preserving
 * aspect ratio for sub-millisecond offscreen histogram sampling.
 */
export function computeScaledSampleSize(
  srcWidth: number,
  srcHeight: number,
  maxSide: number = HISTOGRAM_MAX_SIDE,
): SampleDimensions {
  if (!Number.isFinite(srcWidth) || !Number.isFinite(srcHeight) || srcWidth <= 0 || srcHeight <= 0) {
    return { width: 0, height: 0 };
  }
  const safeMax = Number.isFinite(maxSide) && maxSide >= 1 ? Math.floor(maxSide) : HISTOGRAM_MAX_SIDE;
  const longest = Math.max(srcWidth, srcHeight);
  if (longest <= safeMax) {
    return {
      width: Math.max(1, Math.round(srcWidth)),
      height: Math.max(1, Math.round(srcHeight)),
    };
  }
  const scale = safeMax / longest;
  return {
    width: Math.max(1, Math.round(srcWidth * scale)),
    height: Math.max(1, Math.round(srcHeight * scale)),
  };
}

/**
 * Computes 256-bin R, G, B, and Rec.709 luminance histograms from RGBA pixel bytes.
 * Fully transparent pixels (alpha === 0) are ignored so cutouts do not skew black clipping.
 */
export function computeHistogramFromRgba(
  data: Uint8ClampedArray | Uint8Array | number[],
  options?: { lowThreshold?: number; highThreshold?: number },
): HistogramData {
  const r = new Uint32Array(HISTOGRAM_BINS);
  const g = new Uint32Array(HISTOGRAM_BINS);
  const b = new Uint32Array(HISTOGRAM_BINS);
  const luma = new Uint32Array(HISTOGRAM_BINS);

  const lowThreshold = options?.lowThreshold ?? HISTOGRAM_CLIP_LOW;
  const highThreshold = options?.highThreshold ?? HISTOGRAM_CLIP_HIGH;

  let totalPixels = 0;
  let shadowClipCount = 0;
  let highlightClipCount = 0;
  let lumaSum = 0;

  const len = data.length - (data.length % 4);
  for (let i = 0; i < len; i += 4) {
    const a = data[i + 3];
    if (a === 0) {
      continue;
    }
    const rv = Math.min(255, Math.max(0, data[i] | 0));
    const gv = Math.min(255, Math.max(0, data[i + 1] | 0));
    const bv = Math.min(255, Math.max(0, data[i + 2] | 0));
    const lv = Math.min(255, Math.max(0, Math.round(0.2126 * rv + 0.7152 * gv + 0.0722 * bv)));

    r[rv] += 1;
    g[gv] += 1;
    b[bv] += 1;
    luma[lv] += 1;

    lumaSum += lv;
    if (lv <= lowThreshold) {
      shadowClipCount += 1;
    } else if (lv >= highThreshold) {
      highlightClipCount += 1;
    }
    totalPixels += 1;
  }

  let maxCount = 0;
  for (let i = 0; i < HISTOGRAM_BINS; i++) {
    if (r[i] > maxCount) maxCount = r[i];
    if (g[i] > maxCount) maxCount = g[i];
    if (b[i] > maxCount) maxCount = b[i];
    if (luma[i] > maxCount) maxCount = luma[i];
  }

  return {
    r,
    g,
    b,
    luma,
    totalPixels,
    maxCount,
    shadowClipCount,
    highlightClipCount,
    shadowClipRatio: totalPixels > 0 ? shadowClipCount / totalPixels : 0,
    highlightClipRatio: totalPixels > 0 ? highlightClipCount / totalPixels : 0,
    meanLuminance: totalPixels > 0 ? lumaSum / totalPixels : 0,
  };
}

/**
 * Formats a normalized clip ratio (0..1) into a compact tabular percentage string.
 */
export function formatClipPercent(ratio: number): string {
  if (!Number.isFinite(ratio) || ratio <= 0) {
    return "0%";
  }
  const pct = Math.min(100, ratio * 100);
  if (pct < 0.1) {
    return "<0.1%";
  }
  return `${pct.toFixed(pct >= 10 ? 0 : 1)}%`;
}

/**
 * Computes normalized vertical heights [0..1] for a channel's 256 bins using a gentle
 * sqrt curve toggle or linear scaling so subtle midtone distributions stay legible.
 */
export function normalizeHistogramBins(bins: Uint32Array, maxCount: number): Float32Array {
  const out = new Float32Array(bins.length);
  if (!Number.isFinite(maxCount) || maxCount <= 0) {
    return out;
  }
  for (let i = 0; i < bins.length; i++) {
    out[i] = Math.min(1, bins[i] / maxCount);
  }
  return out;
}
