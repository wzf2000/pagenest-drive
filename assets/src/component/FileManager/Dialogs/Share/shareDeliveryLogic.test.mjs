import assert from "node:assert/strict";
import fs from "node:fs";
import Module from "node:module";
import path from "node:path";
import test from "node:test";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(tsPath, cache = new Map()) {
  const resolved = path.resolve(tsPath);
  if (cache.has(resolved)) {
    return cache.get(resolved).exports;
  }
  const source = fs.readFileSync(resolved, "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
      esModuleInterop: true,
    },
  });
  const mod = new Module(resolved);
  mod.filename = resolved;
  mod.paths = Module._nodeModulePaths(path.dirname(resolved));
  cache.set(resolved, mod);
  mod._compile(outputText, resolved);
  return mod.exports;
}

const {
  normalizeDeliveryMode,
  isImageFilename,
  isReadingDocumentFilename,
  renderWatermarkTemplatePreview,
  buildTiledWatermarkSvgDataUri,
  extractShareIdFromCrUri,
  extractShareIdFromUriString,
  findLoadedShareInfoForUri,
} = loadTsModule("assets/src/component/FileManager/Dialogs/Share/shareDeliveryLogic.ts");

test("normalizeDeliveryMode falls back cleanly to default", () => {
  assert.equal(normalizeDeliveryMode("gallery"), "gallery");
  assert.equal(normalizeDeliveryMode("READING"), "reading");
  assert.equal(normalizeDeliveryMode("unknown"), "default");
  assert.equal(normalizeDeliveryMode(undefined), "default");
});

test("renderWatermarkTemplatePreview substitutes viewer, ip, date, and share_id safely", () => {
  const out = renderWatermarkTemplatePreview("{viewer} ({email}) · {ip} · {share_id} · {date}", {
    viewer: "Alice",
    email: "alice@example.test",
    ip: "198.51.100.7",
    shareId: "AbCd",
    date: "2026-12-09",
  });
  assert.equal(out, "Alice (alice@example.test) · 198.51.100.7 · AbCd · 2026-12-09");

  const def = renderWatermarkTemplatePreview("", {
    viewer: "Guest",
    ip: "203.0.113.5",
    date: "2026-12-09",
  });
  assert.equal(def, "Guest · 203.0.113.5 · 2026-12-09");
});

test("buildTiledWatermarkSvgDataUri XML-escapes unsafe characters", () => {
  const uri = buildTiledWatermarkSvgDataUri(`<script>alert("x")</script> & Alice`, false);
  assert.ok(uri.startsWith('url("data:image/svg+xml;utf8,'));
  assert.equal(uri.includes("<script>"), false);
  assert.ok(decodeURIComponent(uri).includes("&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt; &amp; Alice"));
});

test("extractShareIdFromUriString and findLoadedShareInfoForUri locate share metadata regardless of password/countViews key", () => {
  assert.equal(extractShareIdFromUriString("cloudreve://pass123:XyZ9@share/docs/readme.md"), "XyZ9");
  assert.equal(extractShareIdFromUriString("cloudreve://XyZ9@share"), "XyZ9");
  assert.equal(extractShareIdFromUriString("cloudreve://my/notes"), null);

  const map = {
    "XyZ9/pass123/true": { id: "XyZ9", delivery: { delivery_mode: "reading", watermark_enabled: true } },
    "Other//false": { id: "Other" },
  };
  const found = findLoadedShareInfoForUri(map, "cloudreve://XyZ9@share/article.md");
  assert.equal(found?.delivery?.delivery_mode, "reading");
  assert.equal(findLoadedShareInfoForUri(map, "cloudreve://my/article.md"), undefined);
});

test("filename classification detects gallery images and reading docs", () => {
  assert.equal(isImageFilename("Hero.WEBP"), true);
  assert.equal(isImageFilename("notes.md"), false);
  assert.equal(isReadingDocumentFilename("spec.PDF"), true);
  assert.equal(isReadingDocumentFilename("guide.md"), true);
});
