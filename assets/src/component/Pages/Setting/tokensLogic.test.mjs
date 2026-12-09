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
  DEFAULT_PAT_SCOPES,
  PAT_EXPIRY_PRESETS,
  normalizePatPathPrefix,
  validateCreatePatForm,
  groupPatScopes,
  computePatStatus,
  buildCliLoginCommand,
} = loadTsModule("assets/src/component/Pages/Setting/tokensLogic.ts");

test("normalizePatPathPrefix cleans slashes, backslashes, and dot traversal", () => {
  assert.equal(normalizePatPathPrefix(""), "/");
  assert.equal(normalizePatPathPrefix("/"), "/");
  assert.equal(normalizePatPathPrefix("projects/docs"), "/projects/docs");
  assert.equal(normalizePatPathPrefix("//projects///docs//"), "/projects/docs");
  assert.equal(normalizePatPathPrefix("\\projects\\docs\\sub\\"), "/projects/docs/sub");
  assert.equal(normalizePatPathPrefix("/projects/doc/../docs"), "/projects/docs");
  assert.equal(normalizePatPathPrefix("/../../secret"), "/secret");
});

test("validateCreatePatForm validates name, scopes, and path prefix", () => {
  assert.equal(
    validateCreatePatForm({ name: "", scopes: ["files:read"], pathPrefix: "/" }),
    "setting.patNameRequired",
  );
  assert.equal(
    validateCreatePatForm({ name: "a".repeat(129), scopes: ["files:read"], pathPrefix: "/" }),
    "setting.patNameTooLong",
  );
  assert.equal(
    validateCreatePatForm({ name: "CI", scopes: [], pathPrefix: "/" }),
    "setting.patScopeRequired",
  );
  assert.equal(
    validateCreatePatForm({ name: "CI", scopes: ["files:read"], pathPrefix: "/bad\u0000path" }),
    "setting.patPathInvalid",
  );
  assert.equal(
    validateCreatePatForm({ name: "CI", scopes: ["files:read"], pathPrefix: "/projects/docs" }),
    null,
  );
});

test("groupPatScopes preserves canonical groups and includes all 9 scopes", () => {
  const grouped = groupPatScopes(DEFAULT_PAT_SCOPES);
  assert.deepEqual(
    grouped.map((g) => g.group),
    ["files", "shares", "spaces", "search", "requests"],
  );
  const totalCount = grouped.reduce((acc, g) => acc + g.items.length, 0);
  assert.equal(totalCount, 9);
  assert.deepEqual(
    PAT_EXPIRY_PRESETS.map((p) => p.days),
    [7, 30, 90, 365, 0],
  );
});

test("computePatStatus classifies active, revoked, and expired states", () => {
  const now = Date.UTC(2026, 11, 9, 12, 0, 0);
  assert.equal(computePatStatus({ revoked_at: null, expires_at: null }, now), "active");
  assert.equal(computePatStatus({ revoked_at: null, expires_at: "2026-12-10T00:00:00Z" }, now), "active");
  assert.equal(computePatStatus({ revoked_at: null, expires_at: "2026-12-09T11:59:59Z" }, now), "expired");
  assert.equal(computePatStatus({ revoked_at: "2026-12-09T10:00:00Z", expires_at: "2026-12-10T00:00:00Z" }, now), "revoked");
});

test("buildCliLoginCommand formats origin and token cleanly", () => {
  assert.equal(
    buildCliLoginCommand("https://pan.example.com/", "pn_pat_a1b2c3d4_secret123"),
    "pagenest-cli login --url https://pan.example.com --token pn_pat_a1b2c3d4_secret123",
  );
  assert.equal(
    buildCliLoginCommand("", "pn_pat_a1b2c3d4_secret123"),
    "pagenest-cli login --url https://pan.example.com --token pn_pat_a1b2c3d4_secret123",
  );
});
