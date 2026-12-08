// Unit tests for Split Inspector width bounds, keyboard navigation, Quick Look guards,
// share/version summaries, and bookshelf layout projection.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

const loadTsModule = (url, deps = {}) => {
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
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
};

const paletteLogic = loadTsModule(new URL("./Search/commandPaletteLogic.ts", import.meta.url));
const nav = loadTsModule(new URL("./inspectorNavigation.ts", import.meta.url), {
  "./Search/commandPaletteLogic.ts": paletteLogic,
});

const {
  INSPECTOR_MIN_WIDTH,
  INSPECTOR_DEFAULT_WIDTH,
  clampInspectorWidth,
  detectQuickLookKind,
  filterBookshelfFiles,
  getOrderedExplorerFiles,
  stepSelectionIndex,
  resolveExplorerNavigationStep,
  resolveQuickLookShortcut,
  summarizeShareAndVersions,
  toBackendView,
  resolveEffectiveLayout,
} = nav;

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("clampInspectorWidth enforces min, max, and viewport percentage", () => {
  assert.equal(clampInspectorWidth(NaN, 1440), INSPECTOR_DEFAULT_WIDTH);
  assert.equal(clampInspectorWidth(120, 1440), INSPECTOR_MIN_WIDTH);
  assert.equal(clampInspectorWidth(400, 1440), 400);
  assert.equal(clampInspectorWidth(700, 1440), 540);
  assert.equal(clampInspectorWidth(480, 900), 405);
});

run("getOrderedExplorerFiles mirrors visual folder-first order in grid and bookshelf", () => {
  const sample = [
    { id: "1", name: "notes.md", path: "cloudreve://my/notes.md", type: 0 },
    { id: "2", name: "Books", path: "cloudreve://my/Books", type: 1 },
    { id: "3", name: "guide.pdf", path: "cloudreve://my/guide.pdf", type: 0 },
  ];

  assert.deepEqual(
    getOrderedExplorerFiles(sample, "grid", false).map((f) => f.id),
    ["2", "1", "3"],
  );
  assert.deepEqual(
    getOrderedExplorerFiles(sample, "bookshelf", false).map((f) => f.id),
    ["2", "1", "3"],
  );
  assert.deepEqual(
    getOrderedExplorerFiles(sample, "list", false).map((f) => f.id),
    ["1", "2", "3"],
  );
  assert.deepEqual(
    getOrderedExplorerFiles(sample, "grid", true).map((f) => f.id),
    ["1", "2", "3"],
  );
});

run("stepSelectionIndex advances and clamps selection cleanly", () => {
  const files = [
    { id: "a", name: "a.md", path: "cloudreve://my/a.md", type: 0 },
    { id: "b", name: "b.pdf", path: "cloudreve://my/b.pdf", type: 0 },
    { id: "c", name: "c.epub", path: "cloudreve://my/c.epub", type: 0 },
  ];

  assert.equal(stepSelectionIndex([], {}, 1), null);
  assert.equal(stepSelectionIndex(files, {}, 1).file.id, "a");
  assert.equal(stepSelectionIndex(files, {}, -1).file.id, "c");

  const selA = { [files[0].path]: files[0] };
  assert.equal(stepSelectionIndex(files, selA, 1).file.id, "b");
  assert.equal(stepSelectionIndex(files, selA, -1).file.id, "a");

  const selC = { [files[2].path]: files[2] };
  assert.equal(stepSelectionIndex(files, selC, 1).file.id, "c");
  assert.equal(stepSelectionIndex(files, selC, -1).file.id, "b");

  // Multi-select respects anchorPath
  const multi = { [files[0].path]: files[0], [files[1].path]: files[1] };
  assert.equal(stepSelectionIndex(files, multi, 1, files[1].path).file.id, "c");
});

run("resolveExplorerNavigationStep supports ArrowUp/ArrowDown/j/k while avoiding editable and overlay targets", () => {
  const base = {
    enabled: true,
    hasBlockingOverlay: false,
    contextMenuOpen: false,
    activeElement: { tagName: "BODY" },
  };

  assert.equal(resolveExplorerNavigationStep({ key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false }, base), 1);
  assert.equal(resolveExplorerNavigationStep({ key: "j", metaKey: false, ctrlKey: false, altKey: false }, base), 1);
  assert.equal(resolveExplorerNavigationStep({ key: "ArrowUp", metaKey: false, ctrlKey: false, altKey: false }, base), -1);
  assert.equal(resolveExplorerNavigationStep({ key: "K", metaKey: false, ctrlKey: false, altKey: false }, base), -1);

  assert.equal(
    resolveExplorerNavigationStep({ key: "j", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "INPUT" } }, base),
    null,
  );
  assert.equal(
    resolveExplorerNavigationStep({ key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false }, { ...base, hasBlockingOverlay: true }),
    null,
  );
  assert.equal(
    resolveExplorerNavigationStep({ key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false }, { ...base, contextMenuOpen: true }),
    null,
  );
  assert.equal(
    resolveExplorerNavigationStep({ key: "ArrowDown", metaKey: true, ctrlKey: false, altKey: false }, base),
    null,
  );
  assert.equal(
    resolveExplorerNavigationStep(
      { key: "ArrowDown", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "LI", getAttribute: (k) => (k === "role" ? "menuitem" : null) } },
      base,
    ),
    null,
  );
});

run("resolveQuickLookShortcut toggles Space/Esc safely without hijacking buttons or inputs", () => {
  const explorerItem = {
    tagName: "BUTTON",
    getAttribute: (k) => (k === "data-pagenest-explorer-item" ? "true" : null),
  };
  const topbarButton = {
    tagName: "BUTTON",
    getAttribute: () => null,
  };

  assert.equal(
    resolveQuickLookShortcut(
      { key: " ", metaKey: false, ctrlKey: false, altKey: false, target: explorerItem },
      { enabled: true, hasBlockingOverlay: false, quickLookOpen: false, hasTargetFile: true, activeElement: explorerItem },
    ),
    "open",
  );

  // Outside button must keep native Space behavior
  assert.equal(
    resolveQuickLookShortcut(
      { key: " ", metaKey: false, ctrlKey: false, altKey: false, target: topbarButton },
      { enabled: true, hasBlockingOverlay: false, quickLookOpen: false, hasTargetFile: true, activeElement: topbarButton },
    ),
    null,
  );

  // Input or blocking overlay blocks Space
  assert.equal(
    resolveQuickLookShortcut(
      { key: " ", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "INPUT" } },
      { enabled: true, hasBlockingOverlay: false, quickLookOpen: false, hasTargetFile: true },
    ),
    null,
  );
  assert.equal(
    resolveQuickLookShortcut(
      { key: " ", metaKey: false, ctrlKey: false, altKey: false, target: explorerItem },
      { enabled: true, hasBlockingOverlay: true, quickLookOpen: false, hasTargetFile: true },
    ),
    null,
  );

  // Open Quick Look dismisses on Space or Escape
  assert.equal(
    resolveQuickLookShortcut(
      { key: " ", metaKey: false, ctrlKey: false, altKey: false, target: { tagName: "DIV" } },
      { enabled: true, hasBlockingOverlay: false, quickLookOpen: true, hasTargetFile: true, activeElement: { tagName: "BODY" } },
    ),
    "close",
  );
  assert.equal(
    resolveQuickLookShortcut(
      { key: "Escape", metaKey: false, ctrlKey: false, altKey: false },
      { enabled: true, hasBlockingOverlay: false, quickLookOpen: true, hasTargetFile: true },
    ),
    "close",
  );
});

run("summarizeShareAndVersions aggregates active/expired shares, direct links, and versions", () => {
  const now = Date.parse("2026-12-09T00:00:00Z");
  const file = {
    id: "f1",
    name: "handbook.md",
    path: "cloudreve://my/handbook.md",
    type: 0,
    size: 2048,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-08T00:00:00Z",
    primary_entity: "v2",
    extended_info: {
      storage_used: 4096,
      shares: [
        {
          id: "s1",
          url: "https://example.com/s/active",
          visited: 12,
          downloaded: 4,
          is_private: true,
          remain_downloads: 3,
          expires: "2026-12-20T00:00:00Z",
        },
        {
          id: "s2",
          url: "https://example.com/s/old",
          visited: 5,
          downloaded: 1,
          expired: true,
        },
      ],
      direct_links: [
        { id: "d1", url: "https://example.com/f/d1/handbook.md", downloaded: 9, created_at: "2026-12-05T00:00:00Z" },
      ],
      entities: [
        { id: "t1", type: 1, size: 120, created_at: "2026-12-08T00:00:00Z" },
        { id: "v1", type: 0, size: 1024, created_at: "2026-12-01T00:00:00Z", created_by: { nickname: "Alice" } },
        { id: "v2", type: 0, size: 2048, created_at: "2026-12-08T00:00:00Z", created_by: { nickname: "Alice" } },
      ],
    },
  };

  const summary = summarizeShareAndVersions(file, now);
  assert.equal(summary.totalShares, 2);
  assert.equal(summary.activeShares, 1);
  assert.equal(summary.expiredShares, 1);
  assert.equal(summary.hasPrivateShare, true);
  assert.equal(summary.totalShareViews, 17);
  assert.equal(summary.totalShareDownloads, 5);
  assert.equal(summary.primaryShareUrl, "https://example.com/s/active");
  assert.equal(summary.directLinksCount, 1);
  assert.equal(summary.totalDirectLinkDownloads, 9);
  assert.equal(summary.versionCount, 2);
  assert.equal(summary.totalVersionBytes, 3072);
  assert.equal(summary.recentVersions[0].id, "v2");
  assert.equal(summary.recentVersions[0].isCurrent, true);
});

run("bookshelf classification, backend view mapping, and quick look type detection", () => {
  assert.equal(detectQuickLookKind({ name: "readme.md", type: 0 }), "markdown");
  assert.equal(detectQuickLookKind({ name: "manual.PDF", type: 0 }), "pdf");
  assert.equal(detectQuickLookKind({ name: "novel.epub", type: 0 }), "epub");
  assert.equal(detectQuickLookKind({ name: "photo.webp", type: 0 }), "image");
  assert.equal(detectQuickLookKind({ name: "clip.mp4", type: 0 }), "video");
  assert.equal(detectQuickLookKind({ name: "track.flac", type: 0 }), "audio");
  assert.equal(detectQuickLookKind({ name: "config.yaml", type: 0 }), "code");
  assert.equal(detectQuickLookKind({ name: "Docs", type: 1 }), "folder");

  const items = [
    { name: "notes.md", type: 0 },
    { name: "book.epub", type: 0 },
    { name: "paper.pdf", type: 0 },
    { name: "cover.png", type: 0 },
    { name: "Archive", type: 1 },
  ];
  assert.equal(filterBookshelfFiles(items, "documents").length, 3);
  assert.equal(filterBookshelfFiles(items, "books").length, 2);
  assert.equal(filterBookshelfFiles(items, "notes").length, 1);
  assert.equal(filterBookshelfFiles(items, "folders").length, 1);

  assert.equal(toBackendView("bookshelf"), "grid");
  assert.equal(toBackendView("list"), "list");
  assert.equal(resolveEffectiveLayout({ cloudView: "grid", globalLayout: "bookshelf" }), "bookshelf");
  assert.equal(resolveEffectiveLayout({ cloudView: "list", localView: "bookshelf" }), "bookshelf");
  assert.equal(resolveEffectiveLayout({ cloudView: "gallery", globalLayout: "bookshelf" }), "gallery");
});

console.log(
  JSON.stringify({
    scope: "Inspector navigation, Quick Look guards, share/version summary, and Bookshelf layout unit tests",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
