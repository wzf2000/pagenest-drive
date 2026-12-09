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

  const origLoad = Module._load;
  Module._load = function patchedLoad(request, parent, isMain) {
    if (request.startsWith(".") && (request.endsWith(".ts") || request.endsWith(".tsx"))) {
      const target = path.resolve(path.dirname(parent.filename), request);
      return loadTsModule(target, cache);
    }
    return origLoad.apply(this, arguments);
  };
  try {
    mod._compile(outputText, resolved);
  } finally {
    Module._load = origLoad;
  }
  return mod.exports;
}

const {
  createDefaultSmartViewFormState,
  smartViewDTOToFormState,
  serializeSmartViewForm,
  normalizeTagInput,
} = loadTsModule("assets/src/component/Pages/SmartViews/smartViewLogic.ts");

test("serializeSmartViewForm serializes MB thresholds, extensions, tags, and metadata", () => {
  const form = {
    ...createDefaultSmartViewFormState(),
    name: "Design Docs",
    icon: "markdown",
    color: "#2F5D62",
    pinned: true,
    keyword: "architecture",
    fullText: true,
    extensionsText: ".md, .pdf md",
    category: "document",
    minSizeMB: "5",
    maxSizeMB: "20",
    modifiedDays: "14",
    tagsText: "tag:design, roadmap",
    metadataRows: [
      { key: "sys:source", value: "import" },
      { key: "  ", value: "ignored" },
    ],
    sortBy: "size",
    sortDirection: "desc",
  };

  const res = serializeSmartViewForm(form, true);
  assert.equal(res.valid, true);
  assert.deepEqual(res.payload, {
    name: "Design Docs",
    icon: "markdown",
    color: "#2F5D62",
    pinned: true,
    query: {
      keyword: "architecture",
      full_text: true,
      extensions: ["md", "pdf"],
      category: "document",
      min_size: 5 * 1024 * 1024,
      max_size: 20 * 1024 * 1024,
      modified_days: 14,
      tags: ["design", "roadmap"],
      metadata: { "sys:source": "import" },
      sort_by: "size",
      sort_direction: "desc",
    },
  });
});

test("serializeSmartViewForm validates bounds and round-trips DTO back to form state", () => {
  const emptyName = serializeSmartViewForm(createDefaultSmartViewFormState(), true);
  assert.equal(emptyName.valid, false);
  assert.equal(emptyName.error, "name_required");

  const invertedRange = serializeSmartViewForm(
    {
      ...createDefaultSmartViewFormState(),
      name: "Bad",
      minSizeMB: "50",
      maxSizeMB: "10",
    },
    true,
  );
  assert.equal(invertedRange.valid, false);
  assert.equal(invertedRange.error, "min_exceeds_max");

  assert.deepEqual(normalizeTagInput("tag:alpha; beta\nalpha"), ["alpha", "beta"]);

  const roundTrip = smartViewDTOToFormState({
    id: "sv1",
    name: "Large Videos",
    icon: "database",
    color: "#8C5A2B",
    pinned: false,
    sort_order: 0,
    is_preset: false,
    query: {
      extensions: ["mp4", "mkv"],
      min_size: 50 * 1024 * 1024,
      tags: ["archive"],
      sort_by: "size",
      sort_direction: "desc",
    },
  });
  assert.equal(roundTrip.minSizeMB, "50");
  assert.equal(roundTrip.extensionsText, "mp4, mkv");
  assert.equal(roundTrip.tagsText, "archive");
  assert.equal(roundTrip.pinned, false);
});
