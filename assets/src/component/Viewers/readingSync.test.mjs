import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadTsExports(relPath) {
  const fullPath = path.resolve(relPath);
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  const fn = new Function("exports", "require", "module", transpiled);
  fn(mod.exports, () => ({}), mod);
  return mod.exports;
}

test("mergeReadingProgress resolves LWW conflicts deterministically", () => {
  const src = fs.readFileSync(path.resolve("assets/src/component/Viewers/readingSync.ts"), "utf8");
  // Extract pure mergeReadingProgress + constants without external imports.
  const start = src.indexOf("export function mergeReadingProgress");
  const end = src.indexOf("export function dtoToReadingProgressRecord");
  const snippet = src.slice(start, end);
  const transpiled = ts.transpileModule(snippet, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2020 },
  }).outputText;
  const mod = { exports: {} };
  new Function("exports", "module", transpiled)(mod.exports, mod);
  const { mergeReadingProgress } = mod.exports;

  assert.deepEqual(mergeReadingProgress(null, null), { winner: null, source: "none", shouldPushLocal: false });

  const localOld = { kind: "pdf", percent: 25, page: 3, updatedAt: 1000 };
  const remoteNew = { kind: "pdf", percent: 75, page: 9, updatedAt: 2000 };
  const r1 = mergeReadingProgress(localOld, remoteNew);
  assert.equal(r1.source, "remote");
  assert.equal(r1.shouldPushLocal, false);
  assert.equal(r1.winner.page, 9);

  const localNew = { kind: "markdown", percent: 60, scrollRatio: 0.6, updatedAt: 5000 };
  const remoteOld = { kind: "markdown", percent: 20, scrollRatio: 0.2, updatedAt: 1000 };
  const r2 = mergeReadingProgress(localNew, remoteOld);
  assert.equal(r2.source, "local");
  assert.equal(r2.shouldPushLocal, true);
  assert.equal(r2.winner.percent, 60);

  const localVideo = { kind: "video", percent: 30, positionSec: 90, durationSec: 300, updatedAt: 2000 };
  const remoteVideo = { kind: "video", percent: 55, positionSec: 165, durationSec: 300, updatedAt: 4000 };
  const r3 = mergeReadingProgress(localVideo, remoteVideo);
  assert.equal(r3.source, "remote");
  assert.equal(r3.winner.positionSec, 165);
});

test("offlineReadingCache manifest round-trip and key encoding", () => {
  const { buildOfflineCacheRequestKey, readOfflineManifest, writeOfflineManifest } = loadTsExports(
    "assets/src/component/Viewers/offlineReadingCache.ts",
  );

  assert.equal(buildOfflineCacheRequestKey("file/123"), "/__pagenest_offline__/doc/file%2F123");

  const mem = new Map();
  const storage = {
    getItem: (k) => mem.get(k) ?? null,
    setItem: (k, v) => mem.set(k, v),
    removeItem: (k) => mem.delete(k),
  };

  assert.deepEqual(readOfflineManifest(storage), {});
  writeOfflineManifest(
    {
      doc1: {
        fileId: "doc1",
        name: "guide.pdf",
        path: "cloudreve://my/guide.pdf",
        kind: "pdf",
        size: 1024,
        contentType: "application/pdf",
        savedAt: 12345,
      },
    },
    storage,
  );
  const loaded = readOfflineManifest(storage);
  assert.equal(loaded.doc1.name, "guide.pdf");
  writeOfflineManifest({}, storage);
  assert.deepEqual(readOfflineManifest(storage), {});
});

test("mobileNavLogic resolves active tabs and visibility rules", () => {
  const { resolveMobileNavTab, shouldShowMobileBottomNav } = loadTsExports(
    "assets/src/component/Frame/NavBar/mobileNavLogic.ts",
  );

  assert.equal(resolveMobileNavTab("/home"), "files");
  assert.equal(resolveMobileNavTab("/smart-views"), "library");
  assert.equal(resolveMobileNavTab("/duplicates"), "library");
  assert.equal(resolveMobileNavTab("/spaces/abc"), "spaces");
  assert.equal(resolveMobileNavTab("/settings"), "more");

  assert.equal(shouldShowMobileBottomNav(true, false, true), true);
  assert.equal(shouldShowMobileBottomNav(false, false, true), false);
  assert.equal(shouldShowMobileBottomNav(true, true, true), false);
  assert.equal(shouldShowMobileBottomNav(true, false, false), false);
});

test("all 4 locales have matching Milestone 5A reading translation keys", () => {
  const locales = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
  const keySets = locales.map((loc) => {
    const data = JSON.parse(fs.readFileSync(path.resolve(`assets/public/locales/${loc}/application.json`), "utf8"));
    assert.ok(data.reading && typeof data.reading === "object", `${loc} missing reading section`);
    return Object.keys(data.reading).sort();
  });
  for (let i = 1; i < keySets.length; i++) {
    assert.deepEqual(keySets[i], keySets[0], `locale ${locales[i]} reading keys mismatch en-US`);
  }
  assert.ok(keySets[0].length >= 25);
});
