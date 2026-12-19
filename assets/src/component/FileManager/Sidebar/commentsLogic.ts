export interface CommentLike {
  id: string;
  resolved?: boolean;
  timestamp_sec?: number;
  replies?: CommentLike[];
}

export function formatTimestampSec(sec?: number | null): string {
  if (sec == null || !Number.isFinite(sec) || sec < 0) {
    return "";
  }
  const total = Math.floor(sec);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (hours > 0) {
    return `${hours}:${pad(minutes)}:${pad(seconds)}`;
  }
  return `${pad(minutes)}:${pad(seconds)}`;
}

export function parseTimestampInput(raw?: string | null): number | null {
  const s = (raw ?? "").trim();
  if (!s) {
    return null;
  }
  if (/^\d+(\.\d+)?$/.test(s)) {
    const val = Number(s);
    return Number.isFinite(val) && val >= 0 && val <= 864000 ? Math.round(val * 100) / 100 : null;
  }
  const parts = s.split(":");
  if (parts.length < 2 || parts.length > 3) {
    return null;
  }
  const nums = parts.map((p) => (/^\d+$/.test(p) ? Number(p) : NaN));
  if (nums.some((n) => !Number.isFinite(n) || n < 0)) {
    return null;
  }
  let total = 0;
  if (nums.length === 2) {
    if (nums[1] >= 60) return null;
    total = nums[0] * 60 + nums[1];
  } else {
    if (nums[1] >= 60 || nums[2] >= 60) return null;
    total = nums[0] * 3600 + nums[1] * 60 + nums[2];
  }
  return total <= 864000 ? total : null;
}

export function filterCommentThreads<T extends CommentLike>(threads: T[], includeResolved: boolean): T[] {
  if (includeResolved) {
    return threads;
  }
  return threads.filter((t) => !t.resolved);
}

export function countUnresolvedThreads(threads: CommentLike[]): number {
  return threads.reduce((acc, item) => acc + (item.resolved ? 0 : 1), 0);
}

export function isVideoFilename(name?: string | null): boolean {
  const s = (name ?? "").trim().toLowerCase();
  const idx = s.lastIndexOf(".");
  if (idx < 0 || idx === s.length - 1) return false;
  const ext = s.slice(idx + 1);
  return new Set(["mp4", "webm", "mov", "mkv", "m4v", "avi", "ogv", "flv", "wmv", "ts"]).has(ext);
}

export function authorInitials(name?: string | null): string {
  const trimmed = (name ?? "").trim();
  if (!trimmed) return "?";
  const chars = Array.from(trimmed);
  return chars[0].toUpperCase();
}
