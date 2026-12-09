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

const scrubLogic = loadTsModule(new URL("./scrubLogic.ts", import.meta.url));

test("summarizeScrubMetrics computes totals and safe repair availability", () => {
  const summary = scrubLogic.summarizeScrubMetrics({
    missing_physical_count: 2,
    orphan_file_count: 3,
    orphan_bytes: 1536,
    refcount_drift_count: 1,
    repaired_count: 0,
  });
  assert.equal(summary.totalIssues, 6);
  assert.equal(summary.hasIssues, true);
  assert.equal(summary.canRepairSafely, true);
  assert.equal(scrubLogic.formatStorageBytes(summary.orphanBytes), "1.5 KiB");

  const clean = scrubLogic.summarizeScrubMetrics({
    missing_physical_count: 0,
    orphan_file_count: 0,
    orphan_bytes: 0,
    refcount_drift_count: 0,
    repaired_count: 4,
  });
  assert.equal(clean.hasIssues, false);
  assert.equal(clean.canRepairSafely, false);
});

test("normalizeRepairOptions enforces mutual exclusion between quarantine and delete", () => {
  let opts = { fix_refcounts: true, quarantine_orphans: true, delete_orphans: false };
  opts = scrubLogic.normalizeRepairOptions(opts, "delete_orphans", true);
  assert.deepEqual(opts, { fix_refcounts: true, quarantine_orphans: false, delete_orphans: true });

  opts = scrubLogic.normalizeRepairOptions(opts, "quarantine_orphans", true);
  assert.deepEqual(opts, { fix_refcounts: true, quarantine_orphans: true, delete_orphans: false });

  assert.equal(scrubLogic.hasSelectedRepairAction({ fix_refcounts: false, quarantine_orphans: false, delete_orphans: false }), false);
});
