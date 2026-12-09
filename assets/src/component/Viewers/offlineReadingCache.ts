import type { FileResponse } from "../../api/explorer.ts";
import type { ReadingDocumentKind } from "./readingProgress.ts";

export const OFFLINE_CACHE_NAME = "pagenest-offline-reading-v1";
export const OFFLINE_MANIFEST_KEY = "pagenest_offline_reading_manifest_v1";

export interface OfflineCachedDocMeta {
  fileId: string;
  name: string;
  path: string;
  kind: ReadingDocumentKind;
  size: number;
  contentType: string;
  savedAt: number;
}

export function buildOfflineCacheRequestKey(fileId: string): string {
  return `/__pagenest_offline__/doc/${encodeURIComponent(fileId)}`;
}

export function readOfflineManifest(storage?: Pick<Storage, "getItem">): Record<string, OfflineCachedDocMeta> {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    const raw = store?.getItem(OFFLINE_MANIFEST_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

export function writeOfflineManifest(
  manifest: Record<string, OfflineCachedDocMeta>,
  storage?: Pick<Storage, "setItem" | "removeItem">,
): void {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    if (!store) return;
    if (Object.keys(manifest).length === 0) {
      store.removeItem(OFFLINE_MANIFEST_KEY);
      return;
    }
    store.setItem(OFFLINE_MANIFEST_KEY, JSON.stringify(manifest));
  } catch {
    // Ignore storage quota issues safely.
  }
}

export function isOfflineCacheSupported(): boolean {
  return typeof window !== "undefined" && "caches" in window;
}

export function isDocumentCachedOffline(fileId?: string): boolean {
  if (!fileId) return false;
  const manifest = readOfflineManifest();
  return Boolean(manifest[fileId]);
}

export function listOfflineDocuments(): OfflineCachedDocMeta[] {
  return Object.values(readOfflineManifest()).sort((a, b) => b.savedAt - a.savedAt);
}

export async function saveDocumentBlobForOffline(
  file: Pick<FileResponse, "id" | "name" | "path">,
  kind: ReadingDocumentKind,
  blob: Blob,
): Promise<OfflineCachedDocMeta> {
  if (!isOfflineCacheSupported()) {
    throw new Error("Cache API unavailable in this browser context");
  }
  const cache = await window.caches.open(OFFLINE_CACHE_NAME);
  const key = buildOfflineCacheRequestKey(file.id);
  const contentType = blob.type || (kind === "pdf" ? "application/pdf" : kind === "epub" ? "application/epub+zip" : "text/markdown; charset=utf-8");
  const resp = new Response(blob, {
    headers: {
      "Content-Type": contentType,
      "X-PageNest-Offline": "1",
    },
  });
  await cache.put(key, resp);

  const meta: OfflineCachedDocMeta = {
    fileId: file.id,
    name: file.name,
    path: file.path,
    kind,
    size: blob.size,
    contentType,
    savedAt: Date.now(),
  };
  const manifest = readOfflineManifest();
  manifest[file.id] = meta;
  writeOfflineManifest(manifest);
  return meta;
}

export async function saveDocumentFromUrlForOffline(
  file: Pick<FileResponse, "id" | "name" | "path">,
  kind: ReadingDocumentKind,
  url: string,
): Promise<OfflineCachedDocMeta> {
  const res = await fetch(url);
  if (!res.ok) {
    throw new Error(`Failed to fetch document for offline cache (${res.status})`);
  }
  const blob = await res.blob();
  return saveDocumentBlobForOffline(file, kind, blob);
}

export async function loadOfflineDocumentBlob(fileId?: string): Promise<Blob | null> {
  if (!fileId || !isOfflineCacheSupported()) {
    return null;
  }
  try {
    const cache = await window.caches.open(OFFLINE_CACHE_NAME);
    const match = await cache.match(buildOfflineCacheRequestKey(fileId));
    if (!match) {
      return null;
    }
    return await match.blob();
  } catch {
    return null;
  }
}

export async function loadOfflineDocumentText(fileId?: string): Promise<string | null> {
  const blob = await loadOfflineDocumentBlob(fileId);
  if (!blob) return null;
  return await blob.text();
}

export async function removeOfflineDocument(fileId?: string): Promise<void> {
  if (!fileId) return;
  const manifest = readOfflineManifest();
  delete manifest[fileId];
  writeOfflineManifest(manifest);
  if (isOfflineCacheSupported()) {
    try {
      const cache = await window.caches.open(OFFLINE_CACHE_NAME);
      await cache.delete(buildOfflineCacheRequestKey(fileId));
    } catch {
      // Ignore cleanup errors.
    }
  }
}
