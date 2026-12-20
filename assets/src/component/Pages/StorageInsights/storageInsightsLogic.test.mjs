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
    URLSearchParams,
    Number,
    Math,
  });
  return mod.exports;
}

const logic = loadTsModule("assets/src/component/Pages/StorageInsights/storageInsightsLogic.ts");

const plain = (v) => JSON.parse(JSON.stringify(v));

test("computeDonutSegments returns empty for zero totals and spans 360deg for active buckets", () => {
  assert.deepEqual(plain(logic.computeDonutSegments([], 72, "light")), []);
  assert.deepEqual(
    plain(
      logic.computeDonutSegments(
        [
          { key: "documents", bytes: 0, count: 0 },
          { key: "photos", bytes: 0, count: 0 },
        ],
        72,
        "dark",
      ),
    ),
    [],
  );

  const segments = logic.computeDonutSegments(
    [
      { key: "documents", bytes: 500, count: 4 },
      { key: "photos", bytes: 300, count: 2 },
      { key: "video", bytes: 200, count: 1 },
      { key: "audio", bytes: 0, count: 0 },
    ],
    72,
    "light",
  );
  assert.equal(segments.length, 3);
  assert.equal(segments[0].startAngle, 0);
  assert.equal(segments[2].endAngle, 360);
  const totalFrac = segments.reduce((sum, s) => sum + s.fraction, 0);
  assert.ok(Math.abs(totalFrac - 1) < 1e-6);
  assert.equal(segments[0].color, "#355848");
});

test("formatSharePercent, computeQuotaRatio, and URL builders handle edge cases", () => {
  assert.equal(logic.formatSharePercent(0), "0%");
  assert.equal(logic.formatSharePercent(0.0004), "<0.1%");
  assert.equal(logic.formatSharePercent(0.056), "5.6%");
  assert.equal(logic.formatSharePercent(0.423), "42%");

  assert.equal(logic.computeQuotaRatio(100, 0), 0);
  assert.equal(logic.computeQuotaRatio(250, 1000), 25);
  assert.equal(logic.computeQuotaRatio(1500, 1000), 100);

  assert.equal(
    logic.buildHomeLocationUrl("cloudreve://my/Docs"),
    "/home?path=cloudreve%3A%2F%2Fmy%2FDocs",
  );
  assert.equal(
    logic.buildHomeLocationUrl("cloudreve://my/Docs", "abc123"),
    "/home?path=cloudreve%3A%2F%2Fmy%2FDocs&open=abc123",
  );

  assert.equal(logic.formatShortVirtualParent("/report.pdf"), "/");
  assert.equal(logic.formatShortVirtualParent("/Docs/Specs/report.pdf"), "/Docs/Specs");
});
