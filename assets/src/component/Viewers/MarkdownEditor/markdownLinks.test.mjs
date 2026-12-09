import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(relUrl, deps = {}) {
  const url = new URL(relUrl, import.meta.url);
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
  }).outputText;
  const mod = { exports: {} };
  const customRequire = (specifier) => {
    if (specifier in deps) {
      return deps[specifier];
    }
    throw new Error(`Unexpected require: ${specifier}`);
  };
  new Function("exports", "require", "module", compiled)(mod.exports, customRequire, mod);
  return mod.exports;
}

const paletteLogic = loadTsModule("../../FileManager/Search/commandPaletteLogic.ts");
const clipboardPaste = loadTsModule("../../Uploader/clipboardPaste.ts", {
  "../FileManager/Search/commandPaletteLogic.ts": paletteLogic,
});
const markdownLinks = loadTsModule("./markdownLinks.ts", {
  "../../Uploader/clipboardPaste.ts": clipboardPaste,
});

const {
  buildPastedImageFileName,
  buildImageMarkdownSyntax,
  formatMarkdownReference,
  formatWikilinkReference,
  transformWikilinksForDisplay,
  parseMarkdownAnchorHref,
  resolveRelativeAssetUri,
  extractClipboardImageFiles,
} = markdownLinks;

test("buildPastedImageFileName & Markdown reference formatting", () => {
  const fixedNow = new Date(2026, 11, 9, 14, 5, 9);
  const genericName = buildPastedImageFileName("image.png", "image/png", fixedNow, "ab12cd");
  assert.equal(genericName, "paste-20261209-140509-ab12cd.png");

  const customName = buildPastedImageFileName("System Diagram.webp", "image/webp", fixedNow, "9f8e7d");
  assert.equal(customName, "System-Diagram-9f8e7d.webp");

  assert.equal(
    buildImageMarkdownSyntax(customName, "attachments/System-Diagram-9f8e7d.webp"),
    "![System-Diagram-9f8e7d](attachments/System-Diagram-9f8e7d.webp)",
  );

  assert.equal(
    formatMarkdownReference("hero.png", "https://pan.example.com/f/abc/hero.png"),
    "![hero](https://pan.example.com/f/abc/hero.png)",
  );
  assert.equal(
    formatMarkdownReference("Architecture.md", "https://pan.example.com/f/xyz/Architecture.md"),
    "[Architecture.md](https://pan.example.com/f/xyz/Architecture.md)",
  );
  assert.equal(formatMarkdownReference("Architecture.md", "", true), "[[Architecture]]");
  assert.equal(formatWikilinkReference("Architecture.md"), "[[Architecture]]");
});

test("extractClipboardImageFiles handles mixed macOS/browser clipboard items", () => {
  const pngFile = { name: "image.png", type: "image/png", size: 120 };
  const files = extractClipboardImageFiles({
    items: [
      { kind: "string", type: "text/plain", getAsFile: () => null },
      { kind: "file", type: "image/png", getAsFile: () => pngFile },
    ],
  });
  assert.equal(files.length, 1);
  assert.equal(files[0].name, "image.png");
});

test("transformWikilinksForDisplay converts wikilinks while ignoring code blocks and inline code", () => {
  const md = [
    "# Notes",
    "See [[Architecture]] and [[Projects/Design Doc#Overview|Design Overview]].",
    "Inline `[[Literal Code]]` must stay untouched.",
    "```markdown",
    "[[Fenced Code]]",
    "```",
  ].join("\n");

  const out = transformWikilinksForDisplay(md);
  assert.match(out, /\[Architecture\]\(#pagenest-wikilink:Architecture\)/);
  assert.match(out, /\[Design Overview\]\(#pagenest-wikilink:Projects%2FDesign%20Doc%23Overview\)/);
  assert.ok(out.includes("`[[Literal Code]]`"));
  assert.ok(out.includes("[[Fenced Code]]"));
});

test("parseMarkdownAnchorHref resolves wikilinks and relative .md links safely", () => {
  const docUri = "cloudreve://my/Notes/Projects/Index.md";

  assert.deepEqual(
    parseMarkdownAnchorHref("#pagenest-wikilink:Architecture%23Section", docUri),
    { kind: "wikilink", target: "Architecture", heading: "Section" },
  );

  assert.deepEqual(parseMarkdownAnchorHref("./Spec.md#goals", docUri), {
    kind: "relative_doc",
    targetUri: "cloudreve://my/Notes/Projects/Spec.md",
    heading: "goals",
  });

  assert.deepEqual(parseMarkdownAnchorHref("../Daily/2026-12-09.md", docUri), {
    kind: "relative_doc",
    targetUri: "cloudreve://my/Notes/Daily/2026-12-09.md",
    heading: undefined,
  });

  assert.deepEqual(parseMarkdownAnchorHref("../../../../Outside.md", docUri), {
    kind: "relative_doc",
    targetUri: "cloudreve://my/Outside.md",
    heading: undefined,
  });

  assert.deepEqual(parseMarkdownAnchorHref("https://example.com/docs.md", docUri), {
    kind: "external",
  });

  assert.equal(
    resolveRelativeAssetUri("attachments/diagram.png", docUri),
    "cloudreve://my/Notes/Projects/attachments/diagram.png",
  );
  assert.equal(resolveRelativeAssetUri("https://cdn.example.com/a.png", docUri), null);
});
