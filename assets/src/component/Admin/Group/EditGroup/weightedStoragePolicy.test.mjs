// Mock-free shape tests only: no service, browser, filesystem fixtures or cloud.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import vm from "node:vm";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const file = new URL("./weightedStoragePolicy.ts", import.meta.url);
const compiled = ts.transpileModule(readFileSync(file, "utf8"), {
  fileName: file.pathname,
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;
const exported = {};
vm.runInNewContext(compiled, { exports: exported });
const validate = exported.validateWeightedStoragePolicies;
const entry = (policy_id, weight = 1) => ({ policy_id, weight });
const tests = [
  ["empty pool retains legacy", [], undefined],
  ["one positive policy", [entry(1)], undefined],
  ["zero disables one of multiple policies", [entry(1, 0), entry(2, 5)], undefined],
  ["all disabled is rejected", [entry(1, 0), entry(2, 0)], "positive"],
  ["duplicate identifiers rejected even for disabled rows", [entry(1, 0), entry(1, 1)], "policy"],
  ["zero policy identifier rejected", [entry(0)], "policy"],
  ["negative policy identifier rejected", [entry(-1)], "policy"],
  ["fractional policy identifier rejected", [entry(1.5)], "policy"],
  ["unsafe identifier rejected", [entry(Number.MAX_SAFE_INTEGER + 1)], "policy"],
  ["negative weight rejected", [entry(1, -1)], "weight"],
  ["fractional weight rejected", [entry(1, 1.5)], "weight"],
  ["empty numeric input remains invalid", [entry(1, NaN)], "weight"],
  ["infinite weight rejected", [entry(1, Infinity)], "weight"],
  ["maximum weight accepted", [entry(1, 1_000_000)], undefined],
  ["above maximum rejected", [entry(1, 1_000_001)], "weight"],
  ["maximum pool accepted", Array.from({ length: 32 }, (_, index) => entry(index + 1)), undefined],
  ["oversized pool rejected", Array.from({ length: 33 }, (_, index) => entry(index + 1)), "size"],
];
for (const [name, pool, expected] of tests) {
  assert.equal(validate(pool), expected, name);
}
console.log(JSON.stringify({ scope: "weighted pool frontend shape validation; not browser or server authorization", passed: tests.length, failed: 0 }));
