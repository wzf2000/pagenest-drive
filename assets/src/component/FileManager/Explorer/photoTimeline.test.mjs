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

test("buildPhotoTimelineBuckets groups images by YYYY-MM preferring exif:taken_at", () => {
  const { buildPhotoTimelineBuckets, resolveScrubberIndexFromRatio, isImageFileName } = loadTsExports(
    "assets/src/component/FileManager/Explorer/photoTimeline.ts",
  );

  assert.equal(isImageFileName("IMG_001.HEIC"), true);
  assert.equal(isImageFileName("notes.md"), false);

  const files = [
    {
      id: "d1",
      type: 1,
      name: "Trips",
      path: "cloudreve://my/Trips",
      updated_at: "2026-10-01T00:00:00Z",
      created_at: "2026-10-01T00:00:00Z",
    },
    {
      id: "p1",
      type: 0,
      name: "a.jpg",
      path: "cloudreve://my/a.jpg",
      updated_at: "2026-11-01T00:00:00Z",
      created_at: "2026-11-01T00:00:00Z",
      metadata: { "exif:taken_at": "2026-08-14T10:00:00Z" },
    },
    {
      id: "p2",
      type: 0,
      name: "b.png",
      path: "cloudreve://my/b.png",
      updated_at: "2026-11-05T00:00:00Z",
      created_at: "2026-11-05T00:00:00Z",
      metadata: { "exif:taken_at": "2026:08:19 12:30:00" },
    },
    {
      id: "p3",
      type: 0,
      name: "c.webp",
      path: "cloudreve://my/c.webp",
      updated_at: "2026-05-03T08:00:00Z",
      created_at: "2026-05-03T08:00:00Z",
    },
    {
      id: "doc1",
      type: 0,
      name: "readme.md",
      path: "cloudreve://my/readme.md",
      updated_at: "2026-12-01T00:00:00Z",
      created_at: "2026-12-01T00:00:00Z",
    },
  ];

  const buckets = buildPhotoTimelineBuckets(files, [
    {
      ym: "2026-08",
      year: 2026,
      month: 8,
      count: 5,
      anchor_file_id: "p1",
      anchor_file_name: "a.jpg",
      anchor_file_uri: "cloudreve://my/a.jpg",
      anchor_virtual_path: "/a.jpg",
      anchor_parent_uri: "cloudreve://my",
      anchor_taken_at: "2026-08-14T10:00:00Z",
    },
    {
      ym: "2025-12",
      year: 2025,
      month: 12,
      count: 3,
      anchor_file_id: "p_old",
      anchor_file_name: "old.jpg",
      anchor_file_uri: "cloudreve://my/old.jpg",
      anchor_virtual_path: "/old.jpg",
      anchor_parent_uri: "cloudreve://my",
      anchor_taken_at: "2025-12-20T00:00:00Z",
    },
  ]);

  assert.equal(buckets.length, 3);
  assert.equal(buckets[0].ym, "2026-08");
  assert.equal(buckets[0].count, 5);
  assert.equal(buckets[0].anchorPath, "cloudreve://my/a.jpg");
  assert.equal(buckets[0].inLoadedView, true);

  assert.equal(buckets[1].ym, "2026-05");
  assert.equal(buckets[1].count, 1);

  assert.equal(buckets[2].ym, "2025-12");
  assert.equal(buckets[2].inLoadedView, false);

  assert.equal(resolveScrubberIndexFromRatio(-0.5, 4), 0);
  assert.equal(resolveScrubberIndexFromRatio(0.5, 4), 2);
  assert.equal(resolveScrubberIndexFromRatio(1.2, 4), 3);
});
