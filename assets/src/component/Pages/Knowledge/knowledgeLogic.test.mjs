import assert from "node:assert/strict";
import test from "node:test";
import {
  buildAnnotationExportPayload,
  buildSaveToDriveFolderUri,
  deriveHomeFolderPath,
  formatReadingKindLabel,
  getAnnotationAccentColor,
  getFolderGroupColor,
  isFileStarred,
  parseKnowledgeTab,
  patchMetadataWithStar,
  resolveStarShortcut,
  resolveStarToggleIntent,
} from "./knowledgeLogic.ts";

test("isFileStarred and metadata patch toggle cleanly", () => {
  assert.equal(isFileStarred(null), false);
  assert.equal(isFileStarred({ id: "f1", metadata: {} }), false);
  assert.equal(isFileStarred({ id: "f1", metadata: { "ext:starred": "1" } }), true);
  assert.equal(isFileStarred({ id: "f1", metadata: { "ext:starred": "0" } }), false);

  const added = patchMetadataWithStar({ "tag:work": "1" }, true);
  assert.equal(added["ext:starred"], "1");
  assert.equal(added["tag:work"], "1");

  const removed = patchMetadataWithStar(added, false);
  assert.equal("ext:starred" in removed, false);
  assert.equal(removed["tag:work"], "1");
});

test("resolveStarToggleIntent unstars only when all valid selections are starred", () => {
  assert.equal(resolveStarToggleIntent([]), "star");
  assert.equal(resolveStarToggleIntent([{ id: "1", metadata: { "ext:starred": "1" } }]), "unstar");
  assert.equal(
    resolveStarToggleIntent([
      { id: "1", metadata: { "ext:starred": "1" } },
      { id: "2", metadata: {} },
    ]),
    "star",
  );
});

test("resolveStarShortcut guards editable focus, modifiers, overlays, and selection", () => {
  const base = {
    enabled: true,
    hasBlockingOverlay: false,
    contextMenuOpen: false,
    activeElement: { tagName: "DIV" },
    hasSelection: true,
  };
  assert.equal(resolveStarShortcut({ key: "s" }, base), "toggle_star");
  assert.equal(resolveStarShortcut({ key: "S" }, base), "toggle_star");
  assert.equal(resolveStarShortcut({ key: "s", metaKey: true }, base), null);
  assert.equal(resolveStarShortcut({ key: "s", ctrlKey: true }, base), null);
  assert.equal(resolveStarShortcut({ key: "s", altKey: true }, base), null);
  assert.equal(resolveStarShortcut({ key: "s", repeat: true }, base), null);
  assert.equal(resolveStarShortcut({ key: "x" }, base), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, hasSelection: false }), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, hasBlockingOverlay: true }), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, contextMenuOpen: true }), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, activeElement: { tagName: "INPUT" } }), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, activeElement: { tagName: "TEXTAREA" } }), null);
  assert.equal(resolveStarShortcut({ key: "s" }, { ...base, activeElement: { isContentEditable: true } }), null);
});

test("tab parser, filters, colors, and drive navigation helpers", () => {
  assert.equal(parseKnowledgeTab("annotations"), "annotations");
  assert.equal(parseKnowledgeTab("GRAPH"), "graph");
  assert.equal(parseKnowledgeTab("unknown"), "overview");

  assert.deepEqual(
    buildAnnotationExportPayload({ q: "  raft  ", type: "highlight", color: "amber", kind: "" }),
    { q: "raft", type: "highlight", color: "amber" },
  );

  assert.equal(formatReadingKindLabel("markdown"), "MD");
  assert.equal(formatReadingKindLabel("video"), "VIDEO");
  assert.ok(getAnnotationAccentColor("amber", "light").startsWith("#"));
  assert.ok(getFolderGroupColor("Projects", 0, "dark").startsWith("#"));
  assert.equal(
    deriveHomeFolderPath("cloudreve://my/Books/Systems", undefined),
    `/home?path=${encodeURIComponent("cloudreve://my/Books/Systems")}`,
  );
  assert.equal(
    deriveHomeFolderPath(undefined, "/Books/Clean Arch.pdf"),
    `/home?path=${encodeURIComponent("cloudreve://my/Books")}`,
  );
  assert.equal(buildSaveToDriveFolderUri("/Reading Notes/"), "cloudreve://my/Reading%20Notes");
  assert.equal(buildSaveToDriveFolderUri("/"), "cloudreve://my");
});
