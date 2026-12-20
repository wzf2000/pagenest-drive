import type { FileResponse } from "../../../api/explorer.ts";

export type FocalRangeBucket = "<24mm" | "24-50mm" | "50-100mm" | ">100mm";

export interface StructuredExifInfo {
  cameraMake?: string;
  cameraModel?: string;
  cameraLabel?: string;
  lensMake?: string;
  lensModel?: string;
  lensLabel?: string;
  focalLengthMm?: number;
  focalLengthDisplay?: string;
  focalBucket?: FocalRangeBucket;
  apertureRaw?: string;
  apertureDisplay?: string;
  exposureRaw?: string;
  exposureDisplay?: string;
  isoRaw?: string;
  isoDisplay?: string;
  exposureBiasRaw?: string;
  exposureBiasDisplay?: string;
  takenAtRaw?: string;
  takenYear?: string;
  width?: number;
  height?: number;
  megapixelsDisplay?: string;
  resolutionDisplay?: string;
  hasAnyExif: boolean;
}

export interface GalleryExifFacetOption {
  value: string;
  label: string;
  count: number;
}

export interface GalleryExifFacets {
  hasExif: boolean;
  totalImages: number;
  cameras: GalleryExifFacetOption[];
  years: GalleryExifFacetOption[];
  focalRanges: GalleryExifFacetOption[];
}

export interface GalleryExifFilter {
  camera: string;
  year: string;
  focalRange: string;
}

const IMAGE_EXTS = new Set([
  "bmp", "iff", "png", "gif", "jpg", "jpeg", "psd", "svg", "webp", "heif", "heic", "tiff", "tif", "avif",
  "3fr", "ari", "arw", "bay", "braw", "crw", "cr2", "cr3", "cap", "dcs", "dcr", "dng", "drf", "eip", "erf",
  "fff", "gpr", "iiq", "k25", "kdc", "mdc", "mef", "mos", "mrw", "nef", "nrw", "obm", "orf", "pef", "ptx",
  "pxn", "r3d", "raf", "raw", "rwl", "rw2", "rwz", "sr2", "srf", "srw", "x3f",
]);

const FOCAL_ORDER: FocalRangeBucket[] = ["<24mm", "24-50mm", "50-100mm", ">100mm"];

export const EMPTY_GALLERY_EXIF_FILTER: GalleryExifFilter = {
  camera: "",
  year: "",
  focalRange: "",
};

function isImageName(name: string): boolean {
  const dot = name.lastIndexOf(".");
  if (dot <= 0 || dot === name.length - 1) return false;
  return IMAGE_EXTS.has(name.slice(dot + 1).toLowerCase());
}

function combineMakeModel(make?: string, model?: string): string | undefined {
  const mk = (make ?? "").trim();
  const md = (model ?? "").trim();
  if (mk && md) {
    if (md.toLowerCase().startsWith(mk.toLowerCase())) {
      return md;
    }
    return `${mk} ${md}`;
  }
  return md || mk || undefined;
}

export function classifyFocalRange(mm: number | undefined): FocalRangeBucket | undefined {
  if (mm === undefined || !Number.isFinite(mm) || mm <= 0) {
    return undefined;
  }
  if (mm < 24) return "<24mm";
  if (mm < 50) return "24-50mm";
  if (mm <= 100) return "50-100mm";
  return ">100mm";
}

function extractTakenYear(raw: string | undefined): string | undefined {
  if (!raw) return undefined;
  const m = raw.trim().match(/^(\d{4})[:-]/);
  if (m) return m[1];
  const parsed = Date.parse(raw.trim());
  if (Number.isFinite(parsed)) {
    return String(new Date(parsed).getUTCFullYear());
  }
  return undefined;
}

export function parseFocalLengthMm(raw: string | undefined): number | undefined {
  if (!raw) return undefined;
  const cleaned = raw.trim().replace(/mm$/i, "").trim();
  if (cleaned.includes("/")) {
    const [numStr, denStr] = cleaned.split("/");
    const num = Number(numStr);
    const den = Number(denStr);
    if (Number.isFinite(num) && Number.isFinite(den) && den > 0) {
      return num / den;
    }
    return undefined;
  }
  const val = Number(cleaned);
  return Number.isFinite(val) && val > 0 ? val : undefined;
}

export function extractStructuredExif(file: Pick<FileResponse, "name" | "metadata">): StructuredExifInfo {
  const meta = file.metadata ?? {};
  const cameraMake = meta["exif:camera_make"]?.trim() || undefined;
  const cameraModel = meta["exif:camera_model"]?.trim() || undefined;
  const cameraLabel = combineMakeModel(cameraMake, cameraModel);

  const lensMake = meta["exif:lens_make"]?.trim() || undefined;
  const lensModel = meta["exif:lens_model"]?.trim() || undefined;
  const lensLabel = combineMakeModel(lensMake, lensModel);

  const focalRaw = meta["exif:focal_length"]?.trim() || undefined;
  const focalLengthMm = parseFocalLengthMm(focalRaw);
  const focalLengthDisplay =
    focalLengthMm !== undefined
      ? `${Number.isInteger(focalLengthMm) ? focalLengthMm : focalLengthMm.toFixed(1)}mm`
      : focalRaw
        ? `${focalRaw}mm`
        : undefined;
  const focalBucket = classifyFocalRange(focalLengthMm);

  const apertureRaw = meta["exif:f"]?.trim() || undefined;
  const fNum = apertureRaw ? Number(apertureRaw) : Number.NaN;
  const apertureDisplay = Number.isFinite(fNum) && fNum > 0 ? `ƒ/${fNum.toFixed(fNum % 1 === 0 ? 0 : 1)}` : undefined;

  const exposureRaw = meta["exif:exposure_time"]?.trim() || undefined;
  const exposureDisplay = exposureRaw ? (exposureRaw.endsWith("s") ? exposureRaw : `${exposureRaw}s`) : undefined;

  const isoRaw = meta["exif:iso"]?.trim() || undefined;
  const isoDisplay = isoRaw ? `ISO ${isoRaw}` : undefined;

  const exposureBiasRaw = meta["exif:exposure_bias"]?.trim() || undefined;
  const evNum = exposureBiasRaw ? Number(exposureBiasRaw) : Number.NaN;
  const exposureBiasDisplay = Number.isFinite(evNum) ? `${evNum > 0 ? "+" : ""}${evNum.toFixed(1)} EV` : undefined;

  const takenAtRaw = meta["exif:taken_at"]?.trim() || undefined;
  const takenYear = extractTakenYear(takenAtRaw);

  const wx = meta["exif:x"] ? Number.parseInt(meta["exif:x"], 10) : Number.NaN;
  const wy = meta["exif:y"] ? Number.parseInt(meta["exif:y"], 10) : Number.NaN;
  const hasDim = Number.isFinite(wx) && Number.isFinite(wy) && wx > 0 && wy > 0;
  const mp = hasDim ? (wx * wy) / 1_000_000 : 0;

  const hasAnyExif = Boolean(
    cameraLabel ||
      lensLabel ||
      focalLengthDisplay ||
      apertureDisplay ||
      exposureDisplay ||
      isoDisplay ||
      exposureBiasDisplay ||
      takenAtRaw ||
      hasDim,
  );

  return {
    cameraMake,
    cameraModel,
    cameraLabel,
    lensMake,
    lensModel,
    lensLabel,
    focalLengthMm,
    focalLengthDisplay,
    focalBucket,
    apertureRaw,
    apertureDisplay,
    exposureRaw,
    exposureDisplay,
    isoRaw,
    isoDisplay,
    exposureBiasRaw,
    exposureBiasDisplay,
    takenAtRaw,
    takenYear,
    width: hasDim ? wx : undefined,
    height: hasDim ? wy : undefined,
    megapixelsDisplay: hasDim && mp >= 0.1 ? `${mp.toFixed(1)} MP` : undefined,
    resolutionDisplay: hasDim ? `${wx} × ${wy}` : undefined,
    hasAnyExif,
  };
}

export function buildGalleryExifFacets(files: FileResponse[] | undefined): GalleryExifFacets {
  const cameras = new Map<string, number>();
  const years = new Map<string, number>();
  const focals = new Map<FocalRangeBucket, number>();
  let totalImages = 0;

  if (files) {
    for (const file of files) {
      if (file.type !== 0 || !isImageName(file.name)) {
        continue;
      }
      totalImages += 1;
      const exif = extractStructuredExif(file);
      if (exif.cameraLabel) {
        cameras.set(exif.cameraLabel, (cameras.get(exif.cameraLabel) ?? 0) + 1);
      }
      if (exif.takenYear) {
        years.set(exif.takenYear, (years.get(exif.takenYear) ?? 0) + 1);
      }
      if (exif.focalBucket) {
        focals.set(exif.focalBucket, (focals.get(exif.focalBucket) ?? 0) + 1);
      }
    }
  }

  const cameraList: GalleryExifFacetOption[] = Array.from(cameras.entries())
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([value, count]) => ({ value, label: value, count }));

  const yearList: GalleryExifFacetOption[] = Array.from(years.entries())
    .sort((a, b) => b[0].localeCompare(a[0]))
    .map(([value, count]) => ({ value, label: value, count }));

  const focalList: GalleryExifFacetOption[] = FOCAL_ORDER.filter((b) => focals.has(b)).map((bucket) => ({
    value: bucket,
    label: bucket,
    count: focals.get(bucket) ?? 0,
  }));

  const hasExif = cameraList.length > 0 || yearList.length > 0 || focalList.length > 0;
  return {
    hasExif,
    totalImages,
    cameras: cameraList,
    years: yearList,
    focalRanges: focalList,
  };
}

export function hasActiveGalleryExifFilter(filter: GalleryExifFilter): boolean {
  return Boolean(filter.camera || filter.year || filter.focalRange);
}

export function filterGalleryFilesByExif<T extends FileResponse>(files: T[], filter: GalleryExifFilter): T[] {
  if (!hasActiveGalleryExifFilter(filter)) {
    return files;
  }
  return files.filter((file) => {
    if (file.type !== 0 || !isImageName(file.name)) {
      return false;
    }
    const exif = extractStructuredExif(file);
    if (filter.camera && exif.cameraLabel !== filter.camera) {
      return false;
    }
    if (filter.year && exif.takenYear !== filter.year) {
      return false;
    }
    if (filter.focalRange && exif.focalBucket !== filter.focalRange) {
      return false;
    }
    return true;
  });
}
