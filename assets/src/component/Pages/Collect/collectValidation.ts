export interface CollectFileCandidate {
  name: string;
  size: number;
}

export interface CollectValidationInfo {
  accepting_uploads: boolean;
  max_file_size?: number;
  allowed_exts?: string[];
}

export type CollectValidationResult =
  | { ok: true }
  | {
      ok: false;
      reason: "not_accepting" | "invalid_name" | "too_large" | "ext_not_allowed" | "limit_reached";
      ext?: string;
    };

export function normalizeExtToken(raw: string): string {
  const trimmed = raw.trim().toLowerCase().replace(/^\*+/, "");
  if (!trimmed) return "";
  return trimmed.startsWith(".") ? trimmed : `.${trimmed}`;
}

export function parseAllowedExtsInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[\s,;，；]+/)) {
    const ext = normalizeExtToken(part);
    if (!ext || ext === ".") continue;
    if (!seen.has(ext)) {
      seen.add(ext);
      out.push(ext);
    }
  }
  return out;
}

export function parseSizeMBInput(mbStr: string): number {
  const trimmed = mbStr.trim();
  if (!trimmed) return 0;
  const val = Number(trimmed);
  if (!Number.isFinite(val) || val <= 0) return 0;
  return Math.round(val * 1024 * 1024);
}

export function computeRemainingUploads(
  maxFiles: number | undefined,
  submittedCount: number | undefined,
  queuedOrActiveCount = 0,
): number | null {
  if (!maxFiles || maxFiles <= 0) return null;
  const used = (submittedCount ?? 0) + Math.max(0, queuedOrActiveCount);
  return Math.max(0, maxFiles - used);
}

export function extractNormalizedExtension(filename: string): string {
  const base = filename.split(/[\\/]/).pop() ?? filename;
  const idx = base.lastIndexOf(".");
  if (idx <= 0 || idx === base.length - 1) return "";
  return base.slice(idx).toLowerCase();
}

export function validateQueuedCollectFile(
  file: CollectFileCandidate,
  info: CollectValidationInfo,
  remainingSlots?: number | null,
): CollectValidationResult {
  if (!info.accepting_uploads) {
    return { ok: false, reason: "not_accepting" };
  }
  if (!file.name || file.name.trim() === "" || file.name.includes("/") || file.name.includes("\\") || file.name === "." || file.name === "..") {
    return { ok: false, reason: "invalid_name" };
  }
  if (remainingSlots !== undefined && remainingSlots !== null && remainingSlots <= 0) {
    return { ok: false, reason: "limit_reached" };
  }
  if (info.max_file_size && info.max_file_size > 0 && file.size > info.max_file_size) {
    return { ok: false, reason: "too_large" };
  }
  if (info.allowed_exts && info.allowed_exts.length > 0) {
    const ext = extractNormalizedExtension(file.name);
    const normalizedAllowed = info.allowed_exts.map(normalizeExtToken).filter(Boolean);
    if (!ext || !normalizedAllowed.includes(ext)) {
      return { ok: false, reason: "ext_not_allowed", ext: ext || "(none)" };
    }
  }
  return { ok: true };
}

export function buildCollectUrl(tokenOrUrl: string, origin?: string): string {
  const val = tokenOrUrl.trim();
  if (!val) return "";
  if (/^https?:\/\//i.test(val)) return val;
  const path = val.startsWith("/") ? val : `/collect/${encodeURIComponent(val)}`;
  const resolvedOrigin = origin ?? (typeof window !== "undefined" ? window.location.origin : "");
  return resolvedOrigin ? `${resolvedOrigin.replace(/\/+$/, "")}${path}` : path;
}

export function normalizeFolderURIInput(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed || trimmed === "/") return "cloudreve://my";
  if (trimmed.startsWith("cloudreve://")) return trimmed;
  const normalized = trimmed.replace(/^\/+/, "");
  return normalized ? `cloudreve://my/${normalized}` : "cloudreve://my";
}

