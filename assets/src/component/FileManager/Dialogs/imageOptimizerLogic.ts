export type OptimizeTargetFormat = "image/webp" | "image/jpeg" | "image/png";
export type OptimizeOutputMode = "subfolder" | "overwrite";

export interface OptimizableFileLike {
  id: string;
  name: string;
  path: string;
  type: number; // FileType.file === 0
  owned?: boolean;
  size?: number;
  metadata?: Record<string, string | undefined>;
}

export interface OptimizedOutputTarget {
  virtualDir: string;
  virtualPath: string;
  targetName: string;
  isSameFormat: boolean;
}

export const SUPPORTED_RASTER_EXTENSIONS = ["png", "jpg", "jpeg", "webp", "bmp"] as const;
export const MAX_DIMENSION_PRESETS = [0, 2560, 1920, 1280] as const;

export function getLowerExtension(name: string): string {
  const clean = (name || "").trim();
  const dot = clean.lastIndexOf(".");
  if (dot <= 0 || dot === clean.length - 1) return "";
  return clean.slice(dot + 1).toLowerCase();
}

export function isOptimizableImageName(name: string): boolean {
  const ext = getLowerExtension(name);
  return (SUPPORTED_RASTER_EXTENSIONS as readonly string[]).includes(ext);
}

export function extensionToMime(name: string): OptimizeTargetFormat | "image/bmp" | null {
  switch (getLowerExtension(name)) {
    case "png":
      return "image/png";
    case "jpg":
    case "jpeg":
      return "image/jpeg";
    case "webp":
      return "image/webp";
    case "bmp":
      return "image/bmp";
    default:
      return null;
  }
}

export function resolveOutputMimeAndExt(format: OptimizeTargetFormat): {
  mime: OptimizeTargetFormat;
  ext: string;
  label: string;
} {
  switch (format) {
    case "image/jpeg":
      return { mime: "image/jpeg", ext: "jpg", label: "JPEG" };
    case "image/png":
      return { mime: "image/png", ext: "png", label: "PNG" };
    case "image/webp":
    default:
      return { mime: "image/webp", ext: "webp", label: "WebP" };
  }
}

function isProtectedOrTrashPath(rawPath: string, metadata?: Record<string, string | undefined>): boolean {
  if (metadata && metadata["sys:restore_uri"]) {
    return true;
  }
  const lower = (rawPath || "").toLowerCase();
  if (!lower.startsWith("cloudreve://my")) {
    return true;
  }
  const rel = lower.slice("cloudreve://my".length).replace(/^\/+/, "");
  return rel === "vault" || rel.startsWith("vault/");
}

/**
 * Checks whether selected targets can open the browser-side Batch Image Optimizer.
 * Disallowed for non-images, folders, trash items, shared read-only views, and /vault.
 */
export function canBatchOptimizeTargets(
  targets: OptimizableFileLike[],
  currentPath?: string,
): boolean {
  if (!Array.isArray(targets) || targets.length === 0) {
    return false;
  }
  if (currentPath && isProtectedOrTrashPath(currentPath)) {
    return false;
  }
  for (const item of targets) {
    if (!item || item.type !== 0) return false;
    if (!item.owned) return false;
    if (!isOptimizableImageName(item.name)) return false;
    if (isProtectedOrTrashPath(item.path, item.metadata)) return false;
  }
  return true;
}

export function computeScaledDimensions(
  width: number,
  height: number,
  maxDimension: number,
): { width: number; height: number; resized: boolean } {
  const safeW = Math.max(1, Math.round(width));
  const safeH = Math.max(1, Math.round(height));
  if (!Number.isFinite(maxDimension) || maxDimension <= 0) {
    return { width: safeW, height: safeH, resized: false };
  }
  const maxSide = Math.max(safeW, safeH);
  if (maxSide <= maxDimension) {
    return { width: safeW, height: safeH, resized: false };
  }
  const scale = maxDimension / maxSide;
  return {
    width: Math.max(1, Math.round(safeW * scale)),
    height: Math.max(1, Math.round(safeH * scale)),
    resized: true,
  };
}

export function canOverwriteInPlace(
  targets: OptimizableFileLike[],
  targetFormat: OptimizeTargetFormat,
): boolean {
  if (!Array.isArray(targets) || targets.length === 0) {
    return false;
  }
  return targets.every((item) => extensionToMime(item.name) === targetFormat);
}

/**
 * Extracts a normalized virtual path (e.g. "/Photos/2026/a.png") from a `cloudreve://my/...` URI.
 */
export function myUriToVirtualPath(rawUri: string): string {
  const prefix = "cloudreve://my";
  if (!rawUri || !rawUri.toLowerCase().startsWith(prefix)) {
    return "/";
  }
  const rest = rawUri.slice(prefix.length).replace(/^\/+/, "");
  if (!rest) return "/";
  const decoded = rest
    .split("/")
    .filter(Boolean)
    .map((seg) => {
      try {
        return decodeURIComponent(seg);
      } catch {
        return seg;
      }
    });
  return "/" + decoded.join("/");
}

export function buildOptimizedOutputPath(
  fileUri: string,
  targetFormat: OptimizeTargetFormat,
  mode: OptimizeOutputMode,
): OptimizedOutputTarget {
  const fullVPath = myUriToVirtualPath(fileUri);
  const lastSlash = fullVPath.lastIndexOf("/");
  const parentDir = lastSlash <= 0 ? "/" : fullVPath.slice(0, lastSlash);
  const origName = lastSlash < 0 ? fullVPath : fullVPath.slice(lastSlash + 1);
  const dot = origName.lastIndexOf(".");
  const stem = dot > 0 ? origName.slice(0, dot) : origName;
  const { mime, ext } = resolveOutputMimeAndExt(targetFormat);
  const isSameFormat = extensionToMime(origName) === mime;

  if (mode === "overwrite" && isSameFormat) {
    return {
      virtualDir: parentDir,
      virtualPath: fullVPath,
      targetName: origName,
      isSameFormat: true,
    };
  }

  const targetName = `${stem}.${ext}`;
  const virtualDir = parentDir === "/" ? "/optimized" : `${parentDir}/optimized`;
  return {
    virtualDir,
    virtualPath: `${virtualDir}/${targetName}`,
    targetName,
    isSameFormat,
  };
}

export function computeSavingsPercent(originalBytes: number, optimizedBytes: number): number {
  if (!Number.isFinite(originalBytes) || originalBytes <= 0) {
    return 0;
  }
  if (!Number.isFinite(optimizedBytes) || optimizedBytes < 0) {
    return 0;
  }
  return Math.round(((originalBytes - optimizedBytes) / originalBytes) * 1000) / 10;
}

export function clampQuality(raw: number): number {
  if (!Number.isFinite(raw)) return 0.82;
  return Math.min(0.98, Math.max(0.5, Math.round(raw * 100) / 100));
}
