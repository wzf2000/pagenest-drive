export interface ReviewDeliveryFlagsLike {
  allow_review_comments?: boolean;
  allow_picks?: boolean;
}

export interface PickSummaryItemLike {
  file_id: string;
  file_name: string;
  pick_count: number;
  voters: Array<{
    guest_name: string;
    note?: string;
    updated_at: string;
  }>;
}

export const SHARE_GUEST_TOKEN_KEY = "pagenest_share_guest_token_v1";
export const SHARE_GUEST_NAME_KEY = "pagenest_share_guest_name_v1";

export function hasAnyReviewFeature(delivery?: ReviewDeliveryFlagsLike | null): boolean {
  return Boolean(delivery?.allow_review_comments || delivery?.allow_picks);
}

export function getOrCreateGuestToken(storage?: Pick<Storage, "getItem" | "setItem">): string {
  const fallback = () => `gt_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 12)}`;
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    if (!store) return fallback();
    const existing = store.getItem(SHARE_GUEST_TOKEN_KEY);
    if (existing && existing.length >= 8) {
      return existing;
    }
    const created =
      typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
        ? crypto.randomUUID().replace(/-/g, "")
        : fallback();
    store.setItem(SHARE_GUEST_TOKEN_KEY, created);
    return created;
  } catch {
    return fallback();
  }
}

export function readSavedGuestName(storage?: Pick<Storage, "getItem">): string {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    return store?.getItem(SHARE_GUEST_NAME_KEY)?.trim() ?? "";
  } catch {
    return "";
  }
}

export function saveGuestName(name: string, storage?: Pick<Storage, "setItem">): void {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    store?.setItem(SHARE_GUEST_NAME_KEY, name.trim().slice(0, 64));
  } catch {
    // Ignore storage quota errors.
  }
}

export function filterPickedFiles<T extends { id: string }>(
  files: T[],
  pickedIds: Set<string>,
  onlyPicked: boolean,
): T[] {
  if (!onlyPicked) {
    return files;
  }
  return files.filter((f) => pickedIds.has(f.id));
}

export function buildPickFilenameList(items: PickSummaryItemLike[]): string {
  return items
    .map((item) => item.file_name.trim())
    .filter(Boolean)
    .join("\n");
}

function escapeCsvCell(raw: string): string {
  const safe = /^[=+\-@\t\r]/.test(raw) ? `'${raw}` : raw;
  if (/[",\n\r]/.test(safe)) {
    return `"${safe.replace(/"/g, '""')}"`;
  }
  return safe;
}

export function buildPickSummaryCsv(items: PickSummaryItemLike[]): string {
  const rows: string[] = ["file_name,picks,guest_name,note,updated_at"];
  for (const item of items) {
    for (const v of item.voters) {
      rows.push(
        [
          escapeCsvCell(item.file_name),
          String(item.pick_count),
          escapeCsvCell(v.guest_name),
          escapeCsvCell(v.note ?? ""),
          escapeCsvCell(v.updated_at),
        ].join(","),
      );
    }
  }
  return "\uFEFF" + rows.join("\n");
}
