import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const sourceUrl = new URL("./photoExifFilter.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(sourceUrl, "utf8"), {
  fileName: sourceUrl.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

const mod = {};
new Function("exports", compiled)(mod);

const {
  extractStructuredExif,
  buildGalleryExifFacets,
  filterGalleryFilesByExif,
  classifyFocalRange,
} = mod;

test("extractStructuredExif deduplicates make/model and formats exposure specs", () => {
  const info = extractStructuredExif({
    name: "dawn.jpg",
    metadata: {
      "exif:camera_make": "Sony",
      "exif:camera_model": "Sony ILCE-7M4",
      "exif:lens_model": "FE 35mm F1.4 GM",
      "exif:focal_length": "35",
      "exif:f": "1.8",
      "exif:exposure_time": "1/250",
      "exif:iso": "400",
      "exif:exposure_bias": "-0.3",
      "exif:taken_at": "2026:05:14 06:12:00",
      "exif:x": "7008",
      "exif:y": "4672",
    },
  });
  assert.equal(info.cameraLabel, "Sony ILCE-7M4");
  assert.equal(info.lensLabel, "FE 35mm F1.4 GM");
  assert.equal(info.focalLengthDisplay, "35mm");
  assert.equal(info.focalBucket, "24-50mm");
  assert.equal(info.apertureDisplay, "ƒ/1.8");
  assert.equal(info.exposureDisplay, "1/250s");
  assert.equal(info.isoDisplay, "ISO 400");
  assert.equal(info.exposureBiasDisplay, "-0.3 EV");
  assert.equal(info.takenYear, "2026");
  assert.equal(info.resolutionDisplay, "7008 × 4672");
  assert.equal(info.megapixelsDisplay, "32.7 MP");
  assert.equal(info.hasAnyExif, true);
});

test("buildGalleryExifFacets hides toolbar when no EXIF exists and groups facets when present", () => {
  const plain = [
    { id: "1", type: 0, name: "a.png", metadata: {} },
    { id: "2", type: 1, name: "Folder", metadata: {} },
  ];
  assert.equal(buildGalleryExifFacets(plain).hasExif, false);

  const photos = [
    {
      id: "1",
      type: 0,
      name: "wide.jpg",
      metadata: {
        "exif:camera_make": "Fujifilm",
        "exif:camera_model": "X-T5",
        "exif:focal_length": "16",
        "exif:taken_at": "2025:10:01 12:00:00",
      },
    },
    {
      id: "2",
      type: 0,
      name: "tele.jpg",
      metadata: {
        "exif:camera_make": "Sony",
        "exif:camera_model": "A7IV",
        "exif:focal_length": "135",
        "exif:taken_at": "2026:03:02 18:00:00",
      },
    },
  ];
  const facets = buildGalleryExifFacets(photos);
  assert.equal(facets.hasExif, true);
  assert.equal(facets.totalImages, 2);
  assert.deepEqual(facets.years.map((y) => y.value), ["2026", "2025"]);
  assert.deepEqual(facets.focalRanges.map((f) => f.value), ["<24mm", ">100mm"]);
  assert.equal(filterGalleryFilesByExif(photos, { camera: "Sony A7IV", year: "", focalRange: "" }).length, 1);
  assert.equal(filterGalleryFilesByExif(photos, { camera: "", year: "2025", focalRange: "<24mm" })[0].id, "1");
  assert.equal(classifyFocalRange(50), "50-100mm");
});
