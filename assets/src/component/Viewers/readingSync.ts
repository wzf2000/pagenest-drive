import type { FileResponse } from "../../api/explorer.ts";
import { store } from "../../redux/store.ts";
import {
  sendCreateReadingAnnotation,
  sendGetReadingProgress,
  sendUpsertReadingProgress,
  type CreateReadingAnnotationPayload,
  type SyncedReadingProgressDTO,
  type UpsertReadingProgressPayload,
} from "../../api/extReading.ts";
import SessionManager from "../../session";
import {
  enqueuePendingAnnotationItem,
  PENDING_PROGRESS_QUEUE_KEY,
  readPendingAnnotationQueue,
  readPendingProgressMap,
  removePendingAnnotationItem,
  upsertPendingProgressItem,
  writePendingProgressMap,
} from "./offlineQueue.ts";
import {
  normalizeReadingProgress,
  readReadingProgress,
  writeReadingProgress,
  type ProgressMediaKind,
  type ReadingProgressRecord,
} from "./readingProgress.ts";

export { PENDING_PROGRESS_QUEUE_KEY };

export interface MergeProgressResult {
  winner: ReadingProgressRecord | null;
  source: "local" | "remote" | "none";
  shouldPushLocal: boolean;
}

/**
 * Pure Last-Write-Wins (LWW) merger comparing local browser state and server canonical state.
 */
export function mergeReadingProgress(
  local: ReadingProgressRecord | null,
  remote: ReadingProgressRecord | null,
): MergeProgressResult {
  if (!local && !remote) {
    return { winner: null, source: "none", shouldPushLocal: false };
  }
  if (local && !remote) {
    return { winner: local, source: "local", shouldPushLocal: true };
  }
  if (!local && remote) {
    return { winner: remote, source: "remote", shouldPushLocal: false };
  }
  if ((remote!.updatedAt ?? 0) >= (local!.updatedAt ?? 0)) {
    return { winner: remote, source: "remote", shouldPushLocal: false };
  }
  return { winner: local, source: "local", shouldPushLocal: true };
}

export function dtoToReadingProgressRecord(dto?: SyncedReadingProgressDTO | null): ReadingProgressRecord | null {
  if (
    !dto ||
    (dto.kind !== "markdown" &&
      dto.kind !== "pdf" &&
      dto.kind !== "epub" &&
      dto.kind !== "video" &&
      dto.kind !== "audio")
  ) {
    return null;
  }
  return normalizeReadingProgress({
    kind: dto.kind,
    percent: dto.percent,
    updatedAt: dto.updatedAt,
    scrollRatio: dto.scrollRatio,
    headingText: dto.headingText,
    page: dto.page,
    totalPages: dto.totalPages,
    cfi: dto.cfi,
    chapterTitle: dto.chapterTitle,
    positionSec: dto.positionSec,
    durationSec: dto.durationSec,
  });
}

export function buildProgressPayload(
  file: Pick<FileResponse, "id" | "name" | "path">,
  record: ReadingProgressRecord,
): UpsertReadingProgressPayload {
  return {
    file_id: file.id,
    file_name: file.name,
    file_uri: file.path,
    kind: record.kind,
    percent: record.percent,
    scrollRatio: record.scrollRatio,
    headingText: record.headingText,
    page: record.page,
    totalPages: record.totalPages,
    cfi: record.cfi,
    chapterTitle: record.chapterTitle,
    positionSec: record.positionSec,
    durationSec: record.durationSec,
    updatedAt: record.updatedAt || Date.now(),
  };
}

export function enqueuePendingProgress(payload: UpsertReadingProgressPayload): void {
  upsertPendingProgressItem(payload);
}

export function enqueuePendingAnnotation(payload: CreateReadingAnnotationPayload) {
  return enqueuePendingAnnotationItem(payload);
}

export async function flushPendingProgressQueue(): Promise<number> {
  if (typeof navigator !== "undefined" && navigator.onLine === false) {
    return 0;
  }
  if (!SessionManager.currentLoginOrNull()) {
    return 0;
  }
  const queue = readPendingProgressMap();
  const entries = Object.values(queue);
  if (entries.length === 0) {
    return 0;
  }
  let flushed = 0;
  const remaining: Record<string, UpsertReadingProgressPayload> = { ...queue };
  for (const item of entries) {
    try {
      await store.dispatch(sendUpsertReadingProgress(item));
      delete remaining[item.file_id];
      flushed++;
    } catch {
      // Keep failed item queued for next online flush.
    }
  }
  writePendingProgressMap(remaining);
  return flushed;
}

export async function flushPendingAnnotationsQueue(): Promise<number> {
  if (typeof navigator !== "undefined" && navigator.onLine === false) {
    return 0;
  }
  if (!SessionManager.currentLoginOrNull()) {
    return 0;
  }
  const queue = readPendingAnnotationQueue();
  if (queue.length === 0) {
    return 0;
  }
  let flushed = 0;
  for (const item of queue) {
    try {
      await store.dispatch(sendCreateReadingAnnotation(item.payload));
      removePendingAnnotationItem(item.localId);
      flushed++;
    } catch {
      // Keep failed item queued for next online flush.
    }
  }
  return flushed;
}

export async function flushAllOfflineSyncQueues(): Promise<{ progress: number; annotations: number }> {
  const [progress, annotations] = await Promise.all([
    flushPendingProgressQueue(),
    flushPendingAnnotationsQueue(),
  ]);
  return { progress, annotations };
}

const syncTimers = new Map<string, ReturnType<typeof setTimeout>>();

/**
 * Debounced cross-device progress push. Falls back to offline queue if network is down.
 */
export function scheduleReadingProgressSync(
  file: Pick<FileResponse, "id" | "name" | "path"> | undefined,
  record: ReadingProgressRecord | null,
  delayMs = 1500,
): void {
  if (!file?.id || !record) {
    return;
  }
  if (!SessionManager.currentLoginOrNull()) {
    return;
  }

  const payload = buildProgressPayload(file, record);
  const prevTimer = syncTimers.get(file.id);
  if (prevTimer) {
    clearTimeout(prevTimer);
  }
  syncTimers.set(
    file.id,
    setTimeout(async () => {
      syncTimers.delete(file.id);
      if (typeof navigator !== "undefined" && navigator.onLine === false) {
        enqueuePendingProgress(payload);
        return;
      }
      try {
        await store.dispatch(sendUpsertReadingProgress(payload));
      } catch {
        enqueuePendingProgress(payload);
      }
    }, delayMs),
  );
}

/**
 * Fetches server progress for a file, merges with local storage via LWW, and returns the winning record.
 */
export async function hydrateReadingProgress(
  file: Pick<FileResponse, "id" | "name" | "path"> | undefined,
  kind: ProgressMediaKind,
): Promise<ReadingProgressRecord | null> {
  if (!file?.id) {
    return null;
  }
  const local = readReadingProgress(SessionManager, file.id);
  if (!SessionManager.currentLoginOrNull()) {
    return local;
  }
  if (typeof navigator !== "undefined" && navigator.onLine === false) {
    return local;
  }

  try {
    const res = await store.dispatch(sendGetReadingProgress({ file_id: file.id }));
    const remoteDTO = res?.items?.[0];
    const remote = dtoToReadingProgressRecord(remoteDTO);
    const merged = mergeReadingProgress(local, remote);
    if (merged.source === "remote" && merged.winner) {
      writeReadingProgress(SessionManager, file.id, merged.winner);
    } else if (merged.shouldPushLocal && merged.winner && merged.winner.kind === kind) {
      scheduleReadingProgressSync(file, merged.winner, 250);
    }
    return merged.winner;
  } catch {
    return local;
  }
}

let onlineListenerRegistered = false;
export function ensureReadingSyncOnlineListener(): void {
  if (onlineListenerRegistered || typeof window === "undefined") {
    return;
  }
  onlineListenerRegistered = true;
  window.addEventListener("online", () => {
    void flushAllOfflineSyncQueues();
  });
}
