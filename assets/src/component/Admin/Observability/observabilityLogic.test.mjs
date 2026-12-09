import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(url, deps = {}) {
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      esModuleInterop: true,
    },
  }).outputText;
  const exported = {};
  const customRequire = (specifier) => {
    if (specifier in deps) {
      return deps[specifier];
    }
    throw new Error(`Unexpected require: ${specifier}`);
  };
  new Function("exports", "require", compiled)(exported, customRequire);
  return exported;
}

const obsLogic = loadTsModule(new URL("./observabilityLogic.ts", import.meta.url));

test("computePolicyDistribution sorts policies by usage and computes share percentages", () => {
  const dist = obsLogic.computePolicyDistribution([
    { policy_id: 1, policy_name: "Local", policy_type: "local", entity_count: 10, used_bytes: 250 },
    { policy_id: 2, policy_name: "S3 Archive", policy_type: "s3", entity_count: 30, used_bytes: 750 },
  ]);
  assert.equal(dist.totalBytes, 1000);
  assert.equal(dist.totalEntities, 40);
  assert.equal(dist.items[0].policy_name, "S3 Archive");
  assert.equal(dist.items[0].sharePercent, 75);
  assert.equal(dist.items[1].sharePercent, 25);
});

test("formatCacheStats computes hit rate and capacity utilization", () => {
  const stats = obsLogic.formatCacheStats({
    enabled: true,
    coherent: true,
    entries: 256,
    max_entries: 1024,
    hits: 900,
    misses: 100,
    bypassed: 5,
    evictions: 0,
    invalidations: 12,
    hit_ratio: 0.9,
  });
  assert.equal(stats.hitRatePercent, 90);
  assert.equal(stats.utilizationPercent, 25);
  assert.equal(obsLogic.formatCacheStats(null).hitRatePercent, 0);
});

test("buildPrometheusScrapeConfig formats valid YAML with bearer auth placeholder", () => {
  const snippet = obsLogic.buildPrometheusScrapeConfig("https://drive.example.com", "pnm_test_tok");
  assert.ok(snippet.includes("scheme: https"));
  assert.ok(snippet.includes("metrics_path: /metrics"));
  assert.ok(snippet.includes('credentials: "pnm_test_tok"'));
  assert.ok(snippet.includes("- targets: ['drive.example.com']"));
});
