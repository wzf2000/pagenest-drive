import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadTsExports(relPath) {
  const fullPath = path.resolve(relPath);
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  const fn = new Function("exports", "require", "module", transpiled);
  fn(mod.exports, () => ({}), mod);
  return mod.exports;
}

const logic = loadTsExports("assets/src/component/Pages/Vault/vaultLogic.ts");
const {
  classifyVaultPreviewKind,
  resolvePreviewMimeType,
  extractFileExtension,
  validateVaultItemName,
  sortDecryptedVaultItems,
  formatAutoLockCountdown,
  filterValidMoveTargets,
  parseSafeMarkdownBlocks,
} = logic;

test("vaultLogic classifies preview kinds and resolves MIME types accurately", () => {
  assert.equal(classifyVaultPreviewKind("scan.pdf", ""), "pdf");
  assert.equal(classifyVaultPreviewKind("doc", "application/pdf"), "pdf");
  assert.equal(classifyVaultPreviewKind("passport.PNG", ""), "image");
  assert.equal(classifyVaultPreviewKind("diary.md", "text/plain"), "markdown");
  assert.equal(classifyVaultPreviewKind("keys.json", ""), "text");
  assert.equal(classifyVaultPreviewKind("clip.mp4", ""), "video");
  assert.equal(classifyVaultPreviewKind("voice.mp3", ""), "audio");
  assert.equal(classifyVaultPreviewKind("archive.zip", "application/zip"), "unsupported");

  assert.equal(resolvePreviewMimeType("scan.pdf", "application/octet-stream"), "application/pdf");
  assert.equal(resolvePreviewMimeType("photo.jpg", ""), "image/jpeg");
  assert.equal(resolvePreviewMimeType("blob.bin", ""), "application/octet-stream");
  assert.equal(extractFileExtension("folder/report.v2.MD"), "md");
  assert.equal(extractFileExtension(".gitignore"), "");
});

test("vaultLogic validates names, sorts folders before files, and filters move targets", () => {
  assert.equal(validateVaultItemName("  secrets.txt  "), "secrets.txt");
  assert.equal(validateVaultItemName(""), null);
  assert.equal(validateVaultItemName(".."), null);
  assert.equal(validateVaultItemName("a/b"), null);
  assert.equal(validateVaultItemName("a\\b"), null);

  const items = [
    { id: "f2", is_folder: false, name: "zeta.txt", created_at: 2 },
    { id: "d1", is_folder: true, name: "Archive", created_at: 1 },
    { id: "f1", is_folder: false, name: "alpha.pdf", created_at: 3 },
    { id: "d2", is_folder: true, name: "Notes", created_at: 4 },
  ];
  const sorted = sortDecryptedVaultItems(items);
  assert.deepEqual(
    sorted.map((x) => x.id),
    ["d1", "d2", "f1", "f2"],
  );

  assert.equal(formatAutoLockCountdown(905_000), "15:05");
  assert.equal(formatAutoLockCountdown(-100), "00:00");

  const targets = filterValidMoveTargets(sorted, "d1", "d2");
  assert.deepEqual(targets, []);
  const targetsForFile = filterValidMoveTargets(sorted, "f1", "");
  assert.deepEqual(
    targetsForFile.map((x) => x.id),
    ["d1", "d2"],
  );
});

test("parseSafeMarkdownBlocks parses headings, code blocks, quotes, and lists cleanly", () => {
  const blocks = parseSafeMarkdownBlocks(
    "# Secret Plan\n\n> Confidential\n\n- Item A\n- Item B\n\n```ts\nconst x = 1;\n```\n\n---\n\nDone.",
  );
  assert.deepEqual(
    blocks.map((b) => b.kind),
    ["heading", "quote", "list", "code", "hr", "paragraph"],
  );
  assert.equal(blocks[0].level, 1);
  assert.equal(blocks[0].text, "Secret Plan");
  assert.equal(blocks[3].lang, "ts");
});
