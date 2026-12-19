import type { FileResponse } from "../../api/explorer.ts";

export type ReadingDocumentKind = "markdown" | "pdf" | "epub";
export type ProgressMediaKind = ReadingDocumentKind | "video" | "audio";

export interface ReadingProgressRecord {
  kind: ProgressMediaKind;
  percent: number;
  updatedAt: number;
  // Markdown
  scrollRatio?: number;
  headingText?: string;
  // PDF
  page?: number;
  totalPages?: number;
  // EPUB
  cfi?: string;
  chapterTitle?: string;
  // Video
  positionSec?: number;
  durationSec?: number;
}

export interface StorageReader {
  get: (key: string) => any;
}

export interface StorageWriter extends StorageReader {
  set: (key: string, value: any) => void;
}

export const READING_PROGRESS_PREFIX = "reading_progress_";
export const LEGACY_BOOK_LOCATION_PREFIX = "book_location_";

export const clampProgressPercent = (value: number): number => {
  if (!Number.isFinite(value)) {
    return 0;
  }
  return Math.max(0, Math.min(100, Math.round(value)));
};

export const clampScrollRatio = (value: number): number => {
  if (!Number.isFinite(value)) {
    return 0;
  }
  return Math.max(0, Math.min(1, Number(value.toFixed(4))));
};

export const normalizeReadingProgress = (raw: unknown): ReadingProgressRecord | null => {
  if (!raw || typeof raw !== "object") {
    return null;
  }
  const obj = raw as Record<string, unknown>;
  if (obj.kind !== "markdown" && obj.kind !== "pdf" && obj.kind !== "epub" && obj.kind !== "video" && obj.kind !== "audio") {
    return null;
  }

  const percent = clampProgressPercent(Number(obj.percent ?? 0));
  const updatedAt = Number.isFinite(Number(obj.updatedAt)) ? Number(obj.updatedAt) : 0;

  const record: ReadingProgressRecord = {
    kind: obj.kind,
    percent,
    updatedAt,
  };

  if (obj.kind === "markdown") {
    if (obj.scrollRatio !== undefined) {
      record.scrollRatio = clampScrollRatio(Number(obj.scrollRatio));
    }
    if (typeof obj.headingText === "string" && obj.headingText.trim()) {
      record.headingText = obj.headingText.trim();
    }
  } else if (obj.kind === "pdf") {
    const page = Number(obj.page);
    const totalPages = Number(obj.totalPages);
    if (Number.isInteger(page) && page >= 1) {
      record.page = page;
    }
    if (Number.isInteger(totalPages) && totalPages >= 1) {
      record.totalPages = totalPages;
    }
    if (record.page && record.totalPages) {
      record.percent = clampProgressPercent((record.page / record.totalPages) * 100);
    }
  } else if (obj.kind === "epub") {
    if (typeof obj.cfi === "string" && obj.cfi.trim()) {
      record.cfi = obj.cfi.trim();
    }
    if (typeof obj.chapterTitle === "string" && obj.chapterTitle.trim()) {
      record.chapterTitle = obj.chapterTitle.trim();
    }
  } else if (obj.kind === "video" || obj.kind === "audio") {
    const pos = Number(obj.positionSec);
    const dur = Number(obj.durationSec);
    if (Number.isFinite(pos) && pos >= 0) {
      record.positionSec = Number(pos.toFixed(1));
    }
    if (Number.isFinite(dur) && dur > 0) {
      record.durationSec = Number(dur.toFixed(1));
    }
    if (record.positionSec !== undefined && record.durationSec && record.durationSec > 0) {
      record.percent = clampProgressPercent((record.positionSec / record.durationSec) * 100);
    }
  }

  return record;
};

export const getReadingProgressKey = (fileId: string): string => `${READING_PROGRESS_PREFIX}${fileId}`;

export const getLegacyEpubLocationKey = (fileId: string): string => `${LEGACY_BOOK_LOCATION_PREFIX}_${fileId}`;

export const readReadingProgress = (storage: StorageReader, fileId?: string): ReadingProgressRecord | null => {
  if (!fileId) {
    return null;
  }
  const stored = storage.get(getReadingProgressKey(fileId));
  const normalized = normalizeReadingProgress(stored);
  if (normalized) {
    return normalized;
  }

  const legacyCfi = storage.get(getLegacyEpubLocationKey(fileId));
  if (typeof legacyCfi === "string" && legacyCfi.trim()) {
    return {
      kind: "epub",
      cfi: legacyCfi.trim(),
      percent: 0,
      updatedAt: 0,
    };
  }
  return null;
};

export const writeReadingProgress = (
  storage: StorageWriter,
  fileId: string,
  input: Omit<ReadingProgressRecord, "updatedAt"> & { updatedAt?: number },
): ReadingProgressRecord | null => {
  if (!fileId) {
    return null;
  }
  const normalized = normalizeReadingProgress({
    ...input,
    updatedAt: input.updatedAt ?? Date.now(),
  });
  if (!normalized) {
    return null;
  }
  storage.set(getReadingProgressKey(fileId), normalized);
  if (normalized.kind === "epub" && normalized.cfi) {
    storage.set(getLegacyEpubLocationKey(fileId), normalized.cfi);
  }
  return normalized;
};

export const formatReadingProgressBadge = (record: ReadingProgressRecord | null | undefined): string | null => {
  if (!record) {
    return null;
  }
  if (record.kind === "pdf" && record.page) {
    return record.totalPages ? `${record.page} / ${record.totalPages} (${record.percent}%)` : `P.${record.page}`;
  }
  if (record.kind === "epub") {
    if (record.chapterTitle && record.percent > 0) {
      return `${record.percent}% · ${record.chapterTitle}`;
    }
    if (record.percent > 0) {
      return `${record.percent}%`;
    }
    if (record.chapterTitle) {
      return record.chapterTitle;
    }
    return record.cfi ? "1%" : null;
  }
  if (record.kind === "markdown") {
    if (record.headingText && record.percent > 0) {
      return `${record.percent}% · ${record.headingText}`;
    }
    return record.percent > 0 ? `${record.percent}%` : null;
  }
  if ((record.kind === "video" || record.kind === "audio") && typeof record.positionSec === "number" && record.positionSec > 0) {
    const mins = Math.floor(record.positionSec / 60);
    const secs = Math.floor(record.positionSec % 60);
    const label = `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
    return record.percent > 0 ? `${label} (${record.percent}%)` : label;
  }
  return null;
};

export const getRecentReadingEntries = (
  files: FileResponse[] | undefined,
  storage: StorageReader,
  limit: number = 4,
): Array<{ file: FileResponse; progress: ReadingProgressRecord }> => {
  if (!files || files.length === 0) {
    return [];
  }
  const matches: Array<{ file: FileResponse; progress: ReadingProgressRecord }> = [];
  for (const file of files) {
    const progress = readReadingProgress(storage, file.id);
    if (progress && (progress.percent > 0 || progress.page || progress.cfi || (progress.positionSec ?? 0) > 0)) {
      matches.push({ file, progress });
    }
  }
  matches.sort((a, b) => b.progress.updatedAt - a.progress.updatedAt);
  return matches.slice(0, Math.max(0, limit));
};
