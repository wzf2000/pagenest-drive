import type { UpsertReadingProgressPayload, CreateReadingAnnotationPayload } from "../../api/extReading.ts";

export const PENDING_PROGRESS_QUEUE_KEY = "pagenest_pending_reading_progress_v1";
export const PENDING_ANNOTATIONS_QUEUE_KEY = "pagenest_pending_reading_annotations_v1";
export const OFFLINE_SYNC_QUEUE_EVENT = "pagenest:offline-sync-updated";

export interface PendingAnnotationCreateItem {
  localId: string;
  payload: CreateReadingAnnotationPayload;
  queuedAt: number;
}

export interface StorageLike {
  getItem: (key: string) => string | null;
  setItem: (key: string, value: string) => void;
  removeItem: (key: string) => void;
}

function defaultStorage(storage?: StorageLike): StorageLike | undefined {
  if (storage) return storage;
  if (typeof window !== "undefined" && window.localStorage) {
    return window.localStorage;
  }
  return undefined;
}

export function emitOfflineSyncQueueUpdated(): void {
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    window.dispatchEvent(new CustomEvent(OFFLINE_SYNC_QUEUE_EVENT));
  }
}

export function readPendingProgressMap(storage?: StorageLike): Record<string, UpsertReadingProgressPayload> {
  try {
    const raw = defaultStorage(storage)?.getItem(PENDING_PROGRESS_QUEUE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

export function writePendingProgressMap(
  queue: Record<string, UpsertReadingProgressPayload>,
  storage?: StorageLike,
): void {
  try {
    const store = defaultStorage(storage);
    if (!store) return;
    if (Object.keys(queue).length === 0) {
      store.removeItem(PENDING_PROGRESS_QUEUE_KEY);
    } else {
      store.setItem(PENDING_PROGRESS_QUEUE_KEY, JSON.stringify(queue));
    }
    if (!storage) {
      emitOfflineSyncQueueUpdated();
    }
  } catch {
    // Ignore storage quota errors safely.
  }
}

/**
 * Pure LWW upsert into the pending reading-progress queue.
 * Keeps whichever entry carries the newer updatedAt timestamp.
 */
export function upsertPendingProgressItem(
  payload: UpsertReadingProgressPayload,
  storage?: StorageLike,
): boolean {
  if (!payload?.file_id) return false;
  const queue = readPendingProgressMap(storage);
  const existing = queue[payload.file_id];
  if (!existing || (payload.updatedAt ?? 0) >= (existing.updatedAt ?? 0)) {
    queue[payload.file_id] = payload;
    writePendingProgressMap(queue, storage);
    return true;
  }
  return false;
}

export function readPendingAnnotationQueue(storage?: StorageLike): PendingAnnotationCreateItem[] {
  try {
    const raw = defaultStorage(storage)?.getItem(PENDING_ANNOTATIONS_QUEUE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

export function writePendingAnnotationQueue(
  items: PendingAnnotationCreateItem[],
  storage?: StorageLike,
): void {
  try {
    const store = defaultStorage(storage);
    if (!store) return;
    if (items.length === 0) {
      store.removeItem(PENDING_ANNOTATIONS_QUEUE_KEY);
    } else {
      store.setItem(PENDING_ANNOTATIONS_QUEUE_KEY, JSON.stringify(items));
    }
    if (!storage) {
      emitOfflineSyncQueueUpdated();
    }
  } catch {
    // Ignore storage quota errors safely.
  }
}

export function enqueuePendingAnnotationItem(
  payload: CreateReadingAnnotationPayload,
  storage?: StorageLike,
  now: number = Date.now(),
): PendingAnnotationCreateItem {
  const queue = readPendingAnnotationQueue(storage);
  const item: PendingAnnotationCreateItem = {
    localId: `pending_${now}_${Math.random().toString(36).slice(2, 8)}`,
    payload,
    queuedAt: now,
  };
  queue.push(item);
  writePendingAnnotationQueue(queue, storage);
  return item;
}

export function removePendingAnnotationItem(localId: string, storage?: StorageLike): void {
  const queue = readPendingAnnotationQueue(storage);
  const next = queue.filter((item) => item.localId !== localId);
  if (next.length !== queue.length) {
    writePendingAnnotationQueue(next, storage);
  }
}

export function countPendingSyncItems(storage?: StorageLike): {
  progress: number;
  annotations: number;
  total: number;
} {
  const progress = Object.keys(readPendingProgressMap(storage)).length;
  const annotations = readPendingAnnotationQueue(storage).length;
  return { progress, annotations, total: progress + annotations };
}
