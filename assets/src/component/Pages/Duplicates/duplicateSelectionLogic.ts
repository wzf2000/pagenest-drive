import type { DuplicateFileGroup, DuplicateFileItem } from "../../../api/extSearch.ts";

function toTimestamp(iso: string): number {
  const parsed = Date.parse(iso);
  return Number.isFinite(parsed) ? parsed : 0;
}

/**
 * Picks which copy in a duplicate group to KEEP when applying "Keep Newest":
 * newest updated_at wins; ties break toward newest created_at, then lexicographically smallest ID.
 */
export function pickNewestKeepFile(files: DuplicateFileItem[]): DuplicateFileItem | undefined {
  if (files.length === 0) return undefined;
  return [...files].sort((a, b) => {
    const updDiff = toTimestamp(b.updated_at) - toTimestamp(a.updated_at);
    if (updDiff !== 0) return updDiff;
    const crtDiff = toTimestamp(b.created_at) - toTimestamp(a.created_at);
    if (crtDiff !== 0) return crtDiff;
    return a.id.localeCompare(b.id);
  })[0];
}

/**
 * Picks which copy in a duplicate group to KEEP when applying "Keep Oldest":
 * earliest created_at wins; ties break toward earliest updated_at, then lexicographically smallest ID.
 */
export function pickOldestKeepFile(files: DuplicateFileItem[]): DuplicateFileItem | undefined {
  if (files.length === 0) return undefined;
  return [...files].sort((a, b) => {
    const crtDiff = toTimestamp(a.created_at) - toTimestamp(b.created_at);
    if (crtDiff !== 0) return crtDiff;
    const updDiff = toTimestamp(a.updated_at) - toTimestamp(b.updated_at);
    if (updDiff !== 0) return updDiff;
    return a.id.localeCompare(b.id);
  })[0];
}

export function selectKeepNewest(groups: DuplicateFileGroup[]): Set<string> {
  const selected = new Set<string>();
  for (const group of groups) {
    if (group.files.length <= 1) continue;
    const keeper = pickNewestKeepFile(group.files);
    for (const item of group.files) {
      if (!keeper || item.id !== keeper.id) {
        selected.add(item.id);
      }
    }
  }
  return selected;
}

export function selectKeepOldest(groups: DuplicateFileGroup[]): Set<string> {
  const selected = new Set<string>();
  for (const group of groups) {
    if (group.files.length <= 1) continue;
    const keeper = pickOldestKeepFile(group.files);
    for (const item of group.files) {
      if (!keeper || item.id !== keeper.id) {
        selected.add(item.id);
      }
    }
  }
  return selected;
}

export function toggleDuplicateSelection(current: Set<string>, fileId: string): Set<string> {
  const next = new Set(current);
  if (next.has(fileId)) {
    next.delete(fileId);
  } else {
    next.add(fileId);
  }
  return next;
}

export function selectAllExceptInGroup(
  current: Set<string>,
  group: DuplicateFileGroup,
  keepFileId: string,
): Set<string> {
  const next = new Set(current);
  for (const item of group.files) {
    if (item.id === keepFileId) {
      next.delete(item.id);
    } else {
      next.add(item.id);
    }
  }
  return next;
}

export interface DuplicateSelectionStats {
  selectedCount: number;
  selectedBytes: number;
  allCopiesSelectedHashes: string[];
}

export function computeDuplicateSelectionStats(
  groups: DuplicateFileGroup[],
  selectedIds: Set<string>,
): DuplicateSelectionStats {
  let selectedCount = 0;
  let selectedBytes = 0;
  const allCopiesSelectedHashes: string[] = [];

  for (const group of groups) {
    let inGroup = 0;
    for (const item of group.files) {
      if (selectedIds.has(item.id)) {
        selectedCount++;
        selectedBytes += item.size;
        inGroup++;
      }
    }
    if (group.files.length > 0 && inGroup >= group.files.length) {
      allCopiesSelectedHashes.push(group.content_sha256);
    }
  }

  return {
    selectedCount,
    selectedBytes,
    allCopiesSelectedHashes,
  };
}
