import type { FileResponse } from "../../../api/explorer.ts";
import type { MediaTimelineMonthDTO } from "../../../api/extMedia.ts";

const IMAGE_EXTS = new Set([
  "bmp", "iff", "png", "gif", "jpg", "jpeg", "psd", "svg", "webp", "heif", "heic", "tiff", "tif", "avif",
  "3fr", "ari", "arw", "bay", "braw", "crw", "cr2", "cr3", "cap", "dcs", "dcr", "dng", "drf", "eip", "erf",
  "fff", "gpr", "iiq", "k25", "kdc", "mdc", "mef", "mos", "mrw", "nef", "nrw", "obm", "orf", "pef", "ptx",
  "pxn", "r3d", "raf", "raw", "rwl", "rw2", "rwz", "sr2", "srf", "srw", "x3f",
]);

export interface PhotoTimelineBucket {
  ym: string;
  year: number;
  month: number;
  count: number;
  anchorPath: string;
  anchorFileId: string;
  anchorFileName: string;
  inLoadedView: boolean;
}

export function isImageFileName(name: string): boolean {
  const idx = name.lastIndexOf(".");
  if (idx <= 0 || idx === name.length - 1) {
    return false;
  }
  return IMAGE_EXTS.has(name.slice(idx + 1).toLowerCase());
}

export function resolvePhotoTimestampMs(file: Pick<FileResponse, "metadata" | "updated_at" | "created_at">): number {
  const rawTaken = file.metadata?.["exif:taken_at"];
  if (typeof rawTaken === "string" && rawTaken.trim()) {
    const normalized = rawTaken.trim().replace(/^(\d{4}):(\d{2}):(\d{2})/, "$1-$2-$3");
    const ms = Date.parse(normalized);
    if (Number.isFinite(ms)) {
      return ms;
    }
  }
  const updatedMs = Date.parse(file.updated_at);
  if (Number.isFinite(updatedMs)) {
    return updatedMs;
  }
  const createdMs = Date.parse(file.created_at);
  return Number.isFinite(createdMs) ? createdMs : 0;
}

function formatYearMonth(ms: number): { ym: string; year: number; month: number } {
  const d = new Date(ms);
  const year = d.getUTCFullYear();
  const month = d.getUTCMonth() + 1;
  return {
    ym: `${year}-${String(month).padStart(2, "0")}`,
    year,
    month,
  };
}

/**
 * Builds monthly timeline scrubber buckets from currently loaded files in visual order,
 * optionally enriched with total folder counts from `/api/ext/v1/media/timeline`.
 */
export function buildPhotoTimelineBuckets(
  files: FileResponse[] | undefined,
  serverMonths?: MediaTimelineMonthDTO[],
): PhotoTimelineBucket[] {
  const bucketsByYm = new Map<string, PhotoTimelineBucket>();
  const orderedYms: string[] = [];

  if (files && files.length > 0) {
    for (const file of files) {
      if (file.type !== 0 || !isImageFileName(file.name)) {
        continue;
      }
      const ms = resolvePhotoTimestampMs(file);
      if (!ms) {
        continue;
      }
      const { ym, year, month } = formatYearMonth(ms);
      const existing = bucketsByYm.get(ym);
      if (!existing) {
        bucketsByYm.set(ym, {
          ym,
          year,
          month,
          count: 1,
          anchorPath: file.path,
          anchorFileId: file.id,
          anchorFileName: file.name,
          inLoadedView: true,
        });
        orderedYms.push(ym);
      } else {
        existing.count += 1;
      }
    }
  }

  if (serverMonths && serverMonths.length > 0) {
    for (const sm of serverMonths) {
      const existing = bucketsByYm.get(sm.ym);
      if (existing) {
        if (sm.count > existing.count) {
          existing.count = sm.count;
        }
      } else {
        bucketsByYm.set(sm.ym, {
          ym: sm.ym,
          year: sm.year,
          month: sm.month,
          count: sm.count,
          anchorPath: sm.anchor_file_uri,
          anchorFileId: sm.anchor_file_id,
          anchorFileName: sm.anchor_file_name,
          inLoadedView: false,
        });
        orderedYms.push(sm.ym);
      }
    }
  }

  return orderedYms.map((ym) => bucketsByYm.get(ym)!);
}

/**
 * Maps a normalized vertical pointer ratio [0, 1] along the scrubber rail to a bucket index.
 */
export function resolveScrubberIndexFromRatio(ratio: number, totalBuckets: number): number {
  if (totalBuckets <= 1) {
    return 0;
  }
  const clamped = Math.max(0, Math.min(1, Number.isFinite(ratio) ? ratio : 0));
  return Math.min(totalBuckets - 1, Math.floor(clamped * totalBuckets));
}
