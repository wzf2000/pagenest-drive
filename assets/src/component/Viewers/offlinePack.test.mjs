import assert from "node:assert/strict";
import test from "node:test";
import {
  batchCacheDocumentsForOffline,
  buildOfflineCacheRequestKey,
  computeOfflinePackSummary,
  formatOfflineBytes,
  isVaultPath,
  readOfflineManifest,
  resolveOfflineReadingKind,
  writeOfflineManifest,
} from "./offlineReadingCache.ts";
import {
  countPendingSyncItems,
  enqueuePendingAnnotationItem,
  readPendingAnnotationQueue,
  readPendingProgressMap,
  removePendingAnnotationItem,
  upsertPendingProgressItem,
} from "./offlineQueue.ts";

function makeMemoryStorage() {
  const map = new Map();
  return {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => map.set(k, v),
    removeItem: (k) => map.delete(k),
  };
}

test("resolveOfflineReadingKind allows only MD/PDF/EPUB files and rejects folders/others", () => {
  assert.equal(resolveOfflineReadingKind("notes.md", 0), "markdown");
  assert.equal(resolveOfflineReadingKind("guide.MDX", 0), "markdown");
  assert.equal(resolveOfflineReadingKind("paper.pdf", 0), "pdf");
  assert.equal(resolveOfflineReadingKind("novel.epub", 0), "epub");
  assert.equal(resolveOfflineReadingKind("photo.jpg", 0), null);
  assert.equal(resolveOfflineReadingKind("archive.zip", 0), null);
  assert.equal(resolveOfflineReadingKind("docs.pdf", 1), null);
});

test("isVaultPath strictly blocks zero-knowledge vault paths", () => {
  assert.equal(isVaultPath("/vault"), true);
  assert.equal(isVaultPath("/vault/secret.pdf"), true);
  assert.equal(isVaultPath("cloudreve://my/vault/notes.md"), true);
  assert.equal(isVaultPath("cloudreve://vault/item1"), true);
  assert.equal(isVaultPath("cloudreve://my/%76ault/secret.md"), true);
  assert.equal(isVaultPath("cloudreve://my/Reading/paper.pdf"), false);
  assert.equal(isVaultPath("cloudreve://my/VaultNotes/public.md"), false);
});

test("computeOfflinePackSummary and formatOfflineBytes compute quota ratios cleanly", () => {
  const summary = computeOfflinePackSummary(
    [
      { fileId: "1", name: "a.md", path: "cloudreve://my/a.md", kind: "markdown", size: 2048, contentType: "text/markdown", savedAt: 10 },
      { fileId: "2", name: "b.pdf", path: "cloudreve://my/b.pdf", kind: "pdf", size: 1024 * 1024, contentType: "application/pdf", savedAt: 20 },
      { fileId: "3", name: "c.epub", path: "cloudreve://my/c.epub", kind: "epub", size: 512 * 1024, contentType: "application/epub+zip", savedAt: 30 },
    ],
    10 * 1024 * 1024,
  );
  assert.equal(summary.count, 3);
  assert.deepEqual(summary.byKind, { markdown: 1, pdf: 1, epub: 1 });
  assert.equal(summary.totalBytes, 2048 + 1024 * 1024 + 512 * 1024);
  assert.ok(summary.usagePercent > 14 && summary.usagePercent < 16);

  assert.equal(formatOfflineBytes(512), "512 B");
  assert.equal(formatOfflineBytes(2048), "2.0 KB");
  assert.equal(formatOfflineBytes(2.5 * 1024 * 1024), "2.5 MB");
});

test("offline manifest round-trip and batch caching skip vault/unsupported files and tolerate single failures", async () => {
  assert.equal(buildOfflineCacheRequestKey("a/b"), "/__pagenest_offline__/doc/a%2Fb");
  const storage = makeMemoryStorage();
  assert.deepEqual(readOfflineManifest(storage), {});
  writeOfflineManifest(
    { d1: { fileId: "d1", name: "x.md", path: "cloudreve://my/x.md", kind: "markdown", size: 10, contentType: "text/markdown", savedAt: 1 } },
    storage,
  );
  assert.equal(readOfflineManifest(storage).d1.name, "x.md");

  const savedIds = [];
  const res = await batchCacheDocumentsForOffline(
    [
      { id: "ok1", name: "book.epub", path: "cloudreve://my/book.epub", type: 0 },
      { id: "vault1", name: "secret.pdf", path: "cloudreve://my/vault/secret.pdf", type: 0 },
      { id: "img1", name: "pic.png", path: "cloudreve://my/pic.png", type: 0 },
      { id: "fail1", name: "broken.pdf", path: "cloudreve://my/broken.pdf", type: 0 },
      { id: "ok2", name: "note.md", path: "cloudreve://my/note.md", type: 0 },
    ],
    async (f) => {
      if (f.id === "fail1") throw new Error("network down");
      return `https://example.local/${f.id}`;
    },
    undefined,
    async (f, kind) => {
      savedIds.push(f.id);
      return { fileId: f.id, name: f.name, path: f.path, kind, size: 100, contentType: "application/octet-stream", savedAt: 2 };
    },
  );
  assert.deepEqual(savedIds, ["ok1", "ok2"]);
  assert.equal(res.total, 3);
  assert.equal(res.saved, 2);
  assert.equal(res.skipped, 2);
  assert.equal(res.failed, 1);
});

test("offline pending queue enforces LWW for reading progress and FIFO for annotations", () => {
  const storage = makeMemoryStorage();
  assert.equal(
    upsertPendingProgressItem({ file_id: "f1", kind: "pdf", percent: 40, page: 4, updatedAt: 2000 }, storage),
    true,
  );
  // Stale write must NOT overwrite newer record.
  assert.equal(
    upsertPendingProgressItem({ file_id: "f1", kind: "pdf", percent: 20, page: 2, updatedAt: 1000 }, storage),
    false,
  );
  assert.equal(readPendingProgressMap(storage).f1.page, 4);
  // Newer write replaces.
  assert.equal(
    upsertPendingProgressItem({ file_id: "f1", kind: "pdf", percent: 80, page: 8, updatedAt: 3000 }, storage),
    true,
  );
  assert.equal(readPendingProgressMap(storage).f1.page, 8);

  const a1 = enqueuePendingAnnotationItem(
    { file_id: "f1", kind: "markdown", type: "highlight", anchor: { scrollRatio: 0.3 }, quote: "quote 1" },
    storage,
    1000,
  );
  const a2 = enqueuePendingAnnotationItem(
    { file_id: "f1", kind: "pdf", type: "note", anchor: { page: 5 }, note: "note 2" },
    storage,
    2000,
  );
  assert.deepEqual(countPendingSyncItems(storage), { progress: 1, annotations: 2, total: 3 });
  assert.equal(readPendingAnnotationQueue(storage).length, 2);
  removePendingAnnotationItem(a1.localId, storage);
  assert.equal(readPendingAnnotationQueue(storage)[0].localId, a2.localId);
  assert.deepEqual(countPendingSyncItems(storage), { progress: 1, annotations: 1, total: 2 });
});
