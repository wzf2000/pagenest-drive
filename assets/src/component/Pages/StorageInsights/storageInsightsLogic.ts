export type StorageCategoryKey =
  | "documents"
  | "photos"
  | "video"
  | "audio"
  | "archives"
  | "other";

export interface CategoryBucketLike {
  key: StorageCategoryKey | string;
  bytes: number;
  count: number;
  share?: number;
}

export interface DonutSegment {
  key: string;
  bytes: number;
  count: number;
  fraction: number;
  percent: number;
  color: string;
  startAngle: number;
  endAngle: number;
  strokeDasharray: string;
  strokeDashoffset: number;
}

export const CATEGORY_COLORS_LIGHT: Record<StorageCategoryKey, string> = {
  documents: "#355848", // forest green (brand primary)
  photos: "#7A6348",    // warm walnut
  video: "#34627A",     // muted slate blue
  audio: "#B3741A",     // amber ochre
  archives: "#5F6F65",  // sage slate
  other: "#A6A092",     // warm stone
};

export const CATEGORY_COLORS_DARK: Record<StorageCategoryKey, string> = {
  documents: "#7CB096",
  photos: "#C4A77D",
  video: "#73A9C6",
  audio: "#E0A44B",
  archives: "#8FA89B",
  other: "#767E78",
};

export function getCategoryColor(key: string, mode: "light" | "dark"): string {
  const palette = mode === "dark" ? CATEGORY_COLORS_DARK : CATEGORY_COLORS_LIGHT;
  return palette[key as StorageCategoryKey] ?? palette.other;
}

/**
 * Computes normalized SVG circle-stroke donut segments (total sweep = 360deg / circumference)
 * for non-zero storage category buckets while staying resilient to empty states.
 */
export function computeDonutSegments(
  categories: CategoryBucketLike[],
  radius: number,
  mode: "light" | "dark" = "light",
): DonutSegment[] {
  const circumference = 2 * Math.PI * radius;
  const positive = categories.filter((c) => Number.isFinite(c.bytes) && c.bytes > 0);
  const totalBytes = positive.reduce((acc, c) => acc + c.bytes, 0);
  if (totalBytes <= 0 || positive.length === 0) {
    return [];
  }

  let runningFraction = 0;
  const segments: DonutSegment[] = [];
  for (let i = 0; i < positive.length; i++) {
    const item = positive[i];
    const fraction = item.bytes / totalBytes;
    const isLast = i === positive.length - 1;
    const arcLen = isLast
      ? Math.max(0, circumference * (1 - runningFraction))
      : circumference * fraction;
    const startAngle = runningFraction * 360;
    const endAngle = isLast ? 360 : (runningFraction + fraction) * 360;
    const gap = positive.length > 1 ? Math.min(2, arcLen * 0.15) : 0;
    const visibleLen = Math.max(0.5, arcLen - gap);

    segments.push({
      key: item.key,
      bytes: item.bytes,
      count: item.count,
      fraction,
      percent: Math.round(fraction * 1000) / 10,
      color: getCategoryColor(item.key, mode),
      startAngle,
      endAngle,
      strokeDasharray: `${visibleLen.toFixed(2)} ${Math.max(0, circumference - visibleLen).toFixed(2)}`,
      strokeDashoffset: -runningFraction * circumference,
    });
    runningFraction += fraction;
  }

  return segments;
}

export function formatSharePercent(fraction: number): string {
  if (!Number.isFinite(fraction) || fraction <= 0) {
    return "0%";
  }
  const pct = fraction * 100;
  if (pct < 0.1) {
    return "<0.1%";
  }
  if (pct >= 10) {
    return `${Math.round(pct)}%`;
  }
  return `${pct.toFixed(1)}%`;
}

export function computeQuotaRatio(usedBytes: number, quotaBytes: number): number {
  if (!Number.isFinite(quotaBytes) || quotaBytes <= 0) {
    return 0;
  }
  if (!Number.isFinite(usedBytes) || usedBytes <= 0) {
    return 0;
  }
  return Math.min(100, Math.round((usedBytes / quotaBytes) * 1000) / 10);
}

export function buildHomeLocationUrl(parentUri: string, openFileId?: string): string {
  const params = new URLSearchParams();
  params.set("path", parentUri || "cloudreve://my");
  if (openFileId) {
    params.set("open", openFileId);
  }
  return `/home?${params.toString()}`;
}

export function formatShortVirtualParent(vPath: string): string {
  if (!vPath || vPath === "/") return "/";
  const trimmed = vPath.replace(/\/+$/, "");
  const idx = trimmed.lastIndexOf("/");
  if (idx <= 0) return "/";
  return trimmed.slice(0, idx);
}
