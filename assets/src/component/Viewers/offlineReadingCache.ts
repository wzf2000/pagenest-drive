import type { FileResponse } from "../../api/explorer.ts";
import type { ReadingDocumentKind } from "./readingProgress.ts";

export const OFFLINE_CACHE_NAME = "pagenest-offline-reading-v1";
export const OFFLINE_MANIFEST_KEY = "pagenest_offline_reading_manifest_v1";
export const OFFLINE_IDB_NAME = "pagenest_offline_reading_db_v1";
export const OFFLINE_IDB_STORE = "docs";
export const OFFLINE_MANIFEST_EVENT = "pagenest:offline-manifest-updated";

export const OFFLINE_READING_EXTS = new Set(["md", "markdown", "mdx", "pdf", "epub"]);

export interface OfflineCachedDocMeta {
  fileId: string;
  name: string;
  path: string;
  kind: ReadingDocumentKind;
  size: number;
  contentType: string;
  savedAt: number;
}

export interface OfflinePackSummary {
  count: number;
  totalBytes: number;
  quotaBytes: number | null;
  usagePercent: number;
  byKind: {
    markdown: number;
    pdf: number;
    epub: number;
  };
}

export interface OfflineBatchProgress {
  done: number;
  total: number;
  saved: number;
  skipped: number;
  failed: number;
  currentName: string;
}

function getFileExtensionLower(name?: string): string {
  if (!name) return "";
  const base = name.split("/").pop() ?? name;
  const idx = base.lastIndexOf(".");
  if (idx <= 0 || idx === base.length - 1) return "";
  return base.slice(idx + 1).toLowerCase();
}

/**
 * Resolves whether a file entry is eligible for the Offline Reading Pack
 * (strictly Markdown, PDF, or EPUB regular files; folders return null).
 */
export function resolveOfflineReadingKind(
  fileName?: string,
  fileType?: number,
): ReadingDocumentKind | null {
  if (fileType === 1) {
    return null;
  }
  const ext = getFileExtensionLower(fileName);
  if (!OFFLINE_READING_EXTS.has(ext)) {
    return null;
  }
  if (ext === "pdf") return "pdf";
  if (ext === "epub") return "epub";
  return "markdown";
}

/**
 * Strictly guards Zero-Knowledge Vault paths so plaintext vault content is NEVER cached.
 */
export function isVaultPath(pathOrUri?: string): boolean {
  if (!pathOrUri) return false;
  const raw = String(pathOrUri).trim().toLowerCase();
  if (!raw) return false;
  if (raw === "/vault" || raw.startsWith("/vault/")) return true;
  if (raw.startsWith("cloudreve://vault")) return true;
  try {
    const decoded = decodeURIComponent(raw);
    if (decoded === "/vault" || decoded.startsWith("/vault/")) return true;
    if (decoded.startsWith("cloudreve://vault")) return true;
    const match = decoded.match(/^cloudreve:\/\/[^/]+(\/.*)?$/);
    if (match?.[1] && (match[1] === "/vault" || match[1].startsWith("/vault/"))) {
      return true;
    }
  } catch {
    // Keep raw check above if URI decoding fails.
  }
  return false;
}

export function buildOfflineCacheRequestKey(fileId: string): string {
  return `/__pagenest_offline__/doc/${encodeURIComponent(fileId)}`;
}

function emitOfflineManifestUpdated(): void {
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function") {
    window.dispatchEvent(new CustomEvent(OFFLINE_MANIFEST_EVENT));
  }
}

export function readOfflineManifest(storage?: Pick<Storage, "getItem">): Record<string, OfflineCachedDocMeta> {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    const raw = store?.getItem(OFFLINE_MANIFEST_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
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
    } else {
      store.setItem(OFFLINE_MANIFEST_KEY, JSON.stringify(manifest));
    }
    if (!storage) {
      emitOfflineManifestUpdated();
    }
  } catch {
    // Ignore storage quota issues safely.
  }
}

export function computeOfflinePackSummary(
  items: OfflineCachedDocMeta[],
  quotaBytes?: number | null,
): OfflinePackSummary {
  const byKind = { markdown: 0, pdf: 0, epub: 0 };
  let totalBytes = 0;
  for (const item of items) {
    totalBytes += Math.max(0, Number.isFinite(item.size) ? item.size : 0);
    if (item.kind === "pdf") byKind.pdf += 1;
    else if (item.kind === "epub") byKind.epub += 1;
    else byKind.markdown += 1;
  }
  const safeQuota =
    typeof quotaBytes === "number" && Number.isFinite(quotaBytes) && quotaBytes > 0
      ? quotaBytes
      : null;
  const usagePercent =
    safeQuota && totalBytes > 0 ? Math.min(100, Math.max(0.1, (totalBytes / safeQuota) * 100)) : 0;
  return {
    count: items.length,
    totalBytes,
    quotaBytes: safeQuota,
    usagePercent: Number(usagePercent.toFixed(1)),
    byKind,
  };
}

export function formatOfflineBytes(bytes: number): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  if (safe < 1024) return `${Math.round(safe)} B`;
  if (safe < 1024 * 1024) return `${(safe / 1024).toFixed(1)} KB`;
  if (safe < 1024 * 1024 * 1024) return `${(safe / (1024 * 1024)).toFixed(1)} MB`;
  return `${(safe / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

// ---------- IndexedDB Manifest Mirror (with graceful localStorage fallback) ----------

function isIndexedDBAvailable(): boolean {
  return typeof window !== "undefined" && typeof window.indexedDB !== "undefined";
}

function openOfflineIndexDB(): Promise<IDBDatabase | null> {
  if (!isIndexedDBAvailable()) {
    return Promise.resolve(null);
  }
  return new Promise((resolve) => {
    try {
      const req = window.indexedDB.open(OFFLINE_IDB_NAME, 1);
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(OFFLINE_IDB_STORE)) {
          db.createObjectStore(OFFLINE_IDB_STORE, { keyPath: "fileId" });
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

async function putIDBRecord(meta: OfflineCachedDocMeta): Promise<void> {
  const db = await openOfflineIndexDB();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(OFFLINE_IDB_STORE, "readwrite");
      tx.objectStore(OFFLINE_IDB_STORE).put(meta);
      tx.oncomplete = () => {
        db.close();
        resolve();
      };
      tx.onerror = () => {
        db.close();
        resolve();
      };
    } catch {
      db.close();
      resolve();
    }
  });
}

async function deleteIDBRecord(fileId: string): Promise<void> {
  const db = await openOfflineIndexDB();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(OFFLINE_IDB_STORE, "readwrite");
      tx.objectStore(OFFLINE_IDB_STORE).delete(fileId);
      tx.oncomplete = () => {
        db.close();
        resolve();
      };
      tx.onerror = () => {
        db.close();
        resolve();
      };
    } catch {
      db.close();
      resolve();
    }
  });
}

async function clearIDBStore(): Promise<void> {
  const db = await openOfflineIndexDB();
  if (!db) return;
  await new Promise<void>((resolve) => {
    try {
      const tx = db.transaction(OFFLINE_IDB_STORE, "readwrite");
      tx.objectStore(OFFLINE_IDB_STORE).clear();
      tx.oncomplete = () => {
        db.close();
        resolve();
      };
      tx.onerror = () => {
        db.close();
        resolve();
      };
    } catch {
      db.close();
      resolve();
    }
  });
}

export async function hydrateOfflineManifestFromIDB(): Promise<Record<string, OfflineCachedDocMeta>> {
  const local = readOfflineManifest();
  const db = await openOfflineIndexDB();
  if (!db) return local;
  const fromIDB = await new Promise<OfflineCachedDocMeta[]>((resolve) => {
    try {
      const tx = db.transaction(OFFLINE_IDB_STORE, "readonly");
      const req = tx.objectStore(OFFLINE_IDB_STORE).getAll();
      req.onsuccess = () => {
        db.close();
        resolve(Array.isArray(req.result) ? req.result : []);
      };
      req.onerror = () => {
        db.close();
        resolve([]);
      };
    } catch {
      db.close();
      resolve([]);
    }
  });
  if (fromIDB.length === 0) {
    // Seed IDB from localStorage mirror if upgrading an existing user.
    const existing = Object.values(local);
    for (const item of existing) {
      if (!isVaultPath(item.path)) {
        await putIDBRecord(item);
      }
    }
    return local;
  }
  const merged: Record<string, OfflineCachedDocMeta> = { ...local };
  for (const item of fromIDB) {
    if (!item?.fileId || isVaultPath(item.path)) continue;
    const prev = merged[item.fileId];
    if (!prev || (item.savedAt ?? 0) >= (prev.savedAt ?? 0)) {
      merged[item.fileId] = item;
    }
  }
  writeOfflineManifest(merged);
  return merged;
}

export async function estimateOfflineStorageQuota(): Promise<{ usageBytes: number; quotaBytes: number | null }> {
  try {
    if (typeof navigator !== "undefined" && navigator.storage && typeof navigator.storage.estimate === "function") {
      const est = await navigator.storage.estimate();
      return {
        usageBytes: typeof est.usage === "number" ? est.usage : 0,
        quotaBytes: typeof est.quota === "number" && est.quota > 0 ? est.quota : null,
      };
    }
  } catch {
    // Ignore unsupported quota API errors.
  }
  return { usageBytes: 0, quotaBytes: null };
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
  return Object.values(readOfflineManifest())
    .filter((item) => item && !isVaultPath(item.path))
    .sort((a, b) => b.savedAt - a.savedAt);
}

export async function saveDocumentBlobForOffline(
  file: Pick<FileResponse, "id" | "name" | "path">,
  kind: ReadingDocumentKind,
  blob: Blob,
): Promise<OfflineCachedDocMeta> {
  if (isVaultPath(file.path)) {
    throw new Error("Zero-knowledge vault files cannot be saved to offline cache");
  }
  if (!isOfflineCacheSupported()) {
    throw new Error("Cache API unavailable in this browser context");
  }
  const cache = await window.caches.open(OFFLINE_CACHE_NAME);
  const key = buildOfflineCacheRequestKey(file.id);
  const contentType =
    blob.type ||
    (kind === "pdf"
      ? "application/pdf"
      : kind === "epub"
        ? "application/epub+zip"
        : "text/markdown; charset=utf-8");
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
  void putIDBRecord(meta);
  return meta;
}

export async function saveDocumentFromUrlForOffline(
  file: Pick<FileResponse, "id" | "name" | "path">,
  kind: ReadingDocumentKind,
  url: string,
): Promise<OfflineCachedDocMeta> {
  if (isVaultPath(file.path)) {
    throw new Error("Zero-knowledge vault files cannot be saved to offline cache");
  }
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
  void deleteIDBRecord(fileId);
  if (isOfflineCacheSupported()) {
    try {
      const cache = await window.caches.open(OFFLINE_CACHE_NAME);
      await cache.delete(buildOfflineCacheRequestKey(fileId));
    } catch {
      // Ignore cleanup errors.
    }
  }
}

export async function clearAllOfflineDocuments(): Promise<void> {
  writeOfflineManifest({});
  await clearIDBStore();
  if (isOfflineCacheSupported()) {
    try {
      await window.caches.delete(OFFLINE_CACHE_NAME);
    } catch {
      // Ignore cleanup errors.
    }
  }
}

export async function batchCacheDocumentsForOffline<
  T extends Pick<FileResponse, "id" | "name" | "path" | "type">,
>(
  files: T[],
  fetchUrl: (file: T) => Promise<string>,
  onProgress?: (progress: OfflineBatchProgress) => void,
  saveFn: (file: T, kind: ReadingDocumentKind, url: string) => Promise<OfflineCachedDocMeta> = saveDocumentFromUrlForOffline,
): Promise<OfflineBatchProgress> {
  const eligible = files.filter((f) => {
    const kind = resolveOfflineReadingKind(f.name, f.type);
    return kind !== null && !isVaultPath(f.path);
  });
  const state: OfflineBatchProgress = {
    done: 0,
    total: eligible.length,
    saved: 0,
    skipped: files.length - eligible.length,
    failed: 0,
    currentName: "",
  };
  onProgress?.({ ...state });

  for (const file of eligible) {
    const kind = resolveOfflineReadingKind(file.name, file.type);
    state.currentName = file.name;
    onProgress?.({ ...state });
    if (!kind || isVaultPath(file.path)) {
      state.skipped += 1;
      state.done += 1;
      continue;
    }
    try {
      const url = await fetchUrl(file);
      if (!url) {
        state.failed += 1;
      } else {
        await saveFn(file, kind, url);
        state.saved += 1;
      }
    } catch {
      state.failed += 1;
    } finally {
      state.done += 1;
      onProgress?.({ ...state });
    }
  }
  state.currentName = "";
  onProgress?.({ ...state });
  return state;
}
