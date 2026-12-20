import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import ts from "typescript";

function loadTsModule(relPath) {
  const fullPath = path.resolve(process.cwd(), relPath);
  const source = fs.readFileSync(fullPath, "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
    },
  });
  const mod = { exports: {} };
  vm.runInNewContext(outputText, {
    module: mod,
    exports: mod.exports,
    Number,
    Math,
    Array,
    decodeURIComponent,
  });
  return mod.exports;
}

const opt = loadTsModule("assets/src/component/FileManager/Dialogs/imageOptimizerLogic.ts");

test("canBatchOptimizeTargets validates image extensions, ownership, trash, share, and /vault", () => {
  const validPng = { id: "1", name: "hero.PNG", path: "cloudreve://my/Photos/hero.PNG", type: 0, owned: true };
  const validWebp = { id: "2", name: "banner.webp", path: "cloudreve://my/Photos/banner.webp", type: 0, owned: true };
  assert.equal(opt.canBatchOptimizeTargets([validPng, validWebp], "cloudreve://my/Photos"), true);

  assert.equal(opt.canBatchOptimizeTargets([], "cloudreve://my/Photos"), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, name: "notes.md" }]), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, type: 1 }]), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, owned: false }]), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, path: "cloudreve://share/abc/hero.png" }]), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, path: "cloudreve://my/vault/secret.png" }]), false);
  assert.equal(opt.canBatchOptimizeTargets([{ ...validPng, metadata: { "sys:restore_uri": "cloudreve://my/hero.png" } }]), false);
  assert.equal(opt.canBatchOptimizeTargets([validPng], "cloudreve://trash"), false);
});

const plain = (v) => JSON.parse(JSON.stringify(v));

test("computeScaledDimensions preserves aspect ratio and never upscales", () => {
  assert.deepEqual(plain(opt.computeScaledDimensions(4000, 2000, 1920)), { width: 1920, height: 960, resized: true });
  assert.deepEqual(plain(opt.computeScaledDimensions(1000, 2000, 1280)), { width: 640, height: 1280, resized: true });
  assert.deepEqual(plain(opt.computeScaledDimensions(800, 600, 1920)), { width: 800, height: 600, resized: false });
  assert.deepEqual(plain(opt.computeScaledDimensions(3000, 2000, 0)), { width: 3000, height: 2000, resized: false });
});

test("buildOptimizedOutputPath and savings calculations handle subfolder vs overwrite safely", () => {
  const sub = opt.buildOptimizedOutputPath("cloudreve://my/Photos/trip%201/cover.PNG", "image/webp", "subfolder");
  assert.deepEqual(plain(sub), {
    virtualDir: "/Photos/trip 1/optimized",
    virtualPath: "/Photos/trip 1/optimized/cover.webp",
    targetName: "cover.webp",
    isSameFormat: false,
  });

  const ow = opt.buildOptimizedOutputPath("cloudreve://my/Photos/shot.jpeg", "image/jpeg", "overwrite");
  assert.deepEqual(plain(ow), {
    virtualDir: "/Photos",
    virtualPath: "/Photos/shot.jpeg",
    targetName: "shot.jpeg",
    isSameFormat: true,
  });

  // Format mismatch falls back to subfolder safely
  const fallback = opt.buildOptimizedOutputPath("cloudreve://my/shot.png", "image/webp", "overwrite");
  assert.equal(fallback.virtualPath, "/optimized/shot.webp");

  assert.equal(opt.canOverwriteInPlace([{ name: "a.jpg" }, { name: "b.jpeg" }], "image/jpeg"), true);
  assert.equal(opt.canOverwriteInPlace([{ name: "a.jpg" }, { name: "b.png" }], "image/jpeg"), false);
  assert.equal(opt.computeSavingsPercent(1000, 350), 65);
  assert.equal(opt.computeSavingsPercent(1000, 1100), -10);
  assert.equal(opt.clampQuality(0.1), 0.5);
  assert.equal(opt.clampQuality(1.5), 0.98);
});
