import assert from "node:assert/strict";
import fs from "node:fs";
import Module from "node:module";
import path from "node:path";
import test from "node:test";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(tsPath) {
  const resolved = path.resolve(tsPath);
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
  mod._compile(outputText, resolved);
  return mod.exports;
}

const {
  parseSnippetSegments,
  normalizeExtensionInput,
  buildFullTextQueryParams,
} = loadTsModule("assets/src/component/FileManager/Search/fullTextHighlight.ts");

test("parseSnippetSegments safely decodes entities and highlights mark tokens without injecting HTML", () => {
  const segments = parseSnippetSegments(
    "before &lt;script&gt;alert(1)&lt;/script&gt; <mark>obsidian</mark> and <mark>note &amp; doc</mark> <img src=x onerror=alert(1)>",
  );
  assert.deepEqual(segments, [
    { text: "before <script>alert(1)</script> ", highlighted: false },
    { text: "obsidian", highlighted: true },
    { text: " and ", highlighted: false },
    { text: "note & doc", highlighted: true },
    { text: " ", highlighted: false },
  ]);
});

test("parseSnippetSegments falls back cleanly when snippet is empty", () => {
  assert.deepEqual(parseSnippetSegments("", "plain preview"), [
    { text: "plain preview", highlighted: false },
  ]);
  assert.deepEqual(parseSnippetSegments("", ""), []);
});

test("normalizeExtensionInput and buildFullTextQueryParams normalize filters cleanly", () => {
  assert.deepEqual(normalizeExtensionInput(".MD, pdf; TXT md"), ["md", "pdf", "txt"]);
  assert.deepEqual(
    buildFullTextQueryParams({
      q: "  quarterly plan ",
      extText: ".md, .pdf",
      minSizeMB: "2",
      maxSizeMB: "10",
      days: "30",
      page: 2,
      pageSize: 25,
    }),
    {
      q: "quarterly plan",
      ext: "md,pdf",
      min_size: 2 * 1024 * 1024,
      max_size: 10 * 1024 * 1024,
      days: 30,
      page: 2,
      page_size: 25,
    },
  );
});
