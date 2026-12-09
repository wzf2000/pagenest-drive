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

test("clusterMapPoints aggregates nearby coordinates at low zoom and splits at high zoom", () => {
  const { clusterMapPoints, mapPointToFileResponse } = loadTsExports(
    "assets/src/component/Pages/MediaMap/geoClustering.ts",
  );

  assert.deepEqual(clusterMapPoints([], 5), []);

  const points = [
    {
      file_id: "f1",
      file_name: "kyoto_temple.jpg",
      file_uri: "cloudreve://my/Trips/kyoto_temple.jpg",
      virtual_path: "/Trips/kyoto_temple.jpg",
      parent_uri: "cloudreve://my/Trips",
      size: 1024,
      lat: 35.0116,
      lng: 135.7681,
      taken_at: "2026-08-14T10:00:00Z",
      updated_at: "2026-08-14T10:00:00Z",
      camera_model: "X-T5",
    },
    {
      file_id: "f2",
      file_name: "kyoto_river.jpg",
      file_uri: "cloudreve://my/Trips/kyoto_river.jpg",
      virtual_path: "/Trips/kyoto_river.jpg",
      parent_uri: "cloudreve://my/Trips",
      size: 2048,
      lat: 35.015,
      lng: 135.772,
      taken_at: "2026-08-14T11:00:00Z",
      updated_at: "2026-08-14T11:00:00Z",
    },
    {
      file_id: "f3",
      file_name: "paris.jpg",
      file_uri: "cloudreve://my/Trips/paris.jpg",
      virtual_path: "/Trips/paris.jpg",
      parent_uri: "cloudreve://my/Trips",
      size: 3072,
      lat: 48.8566,
      lng: 2.3522,
      taken_at: "2026-05-10T09:00:00Z",
      updated_at: "2026-05-10T09:00:00Z",
    },
  ];

  const lowZoom = clusterMapPoints(points, 3, 68);
  assert.equal(lowZoom.length, 2);
  const kyotoCluster = lowZoom.find((c) => c.count === 2);
  assert.ok(kyotoCluster);
  assert.ok(Math.abs(kyotoCluster.lat - 35.0133) < 0.001);

  const highZoom = clusterMapPoints(points, 17, 68);
  assert.equal(highZoom.length, 3);
  assert.ok(highZoom.every((c) => c.count === 1));

  const fileResp = mapPointToFileResponse(points[0]);
  assert.equal(fileResp.id, "f1");
  assert.equal(fileResp.path, "cloudreve://my/Trips/kyoto_temple.jpg");
  assert.equal(fileResp.metadata["exif:camera_model"], "X-T5");
});
