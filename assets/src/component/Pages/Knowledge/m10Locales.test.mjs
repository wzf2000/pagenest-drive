import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];

const EXPECTED_KNOWLEDGE_KEYS = [
  "subtitle",
  "backToDrive",
  "refresh",
  "closePanel",
  "kpiReading",
  "kpiAnnotations",
  "kpiStarred",
  "kpiLinks",
  "tabOverview",
  "tabAnnotations",
  "tabGraph",
  "continueReadingTitle",
  "continueEmpty",
  "starredSectionTitle",
  "starredEmpty",
  "starAction",
  "unstarAction",
  "starredAdded",
  "starredRemoved",
  "openDocument",
  "locateFolder",
  "cmdOpenStarred",
  "cmdOpenAnnotations",
  "cmdOpenGraph",
  "annotationsSearchPlaceholder",
  "copyMarkdown",
  "downloadMarkdown",
  "saveToDrive",
  "saveToDriveTitle",
  "saveToDriveDesc",
  "targetFolderLabel",
  "saving",
  "saveBtn",
  "savedToDrive",
  "saveToDriveFailed",
  "copiedExport",
  "downloadedExport",
  "exportFailed",
  "filterAll",
  "filterAllFormats",
  "loadingAnnotations",
  "annotationsEmptyTitle",
  "annotationsEmptyDesc",
  "graphSearchPlaceholder",
  "hideOrphans",
  "graphStatsLabel",
  "resetView",
  "graphTruncated",
  "graphLoading",
  "graphEmptyTitle",
  "graphEmptyDesc",
  "graphHint",
  "graphWordCount",
  "inboundLinks",
  "outboundLinks",
  "noInboundLinks",
  "noOutboundLinks",
];

const EXPECTED_GUIDE_KEYS = [
  "scStarToggle",
  "scStarToggleDesc",
  "pbKnowledgeTitle",
  "pbKnowledgeSummary",
  "pbKnowledgeS1",
  "pbKnowledgeS2",
  "pbKnowledgeS3",
  "pbKnowledgeExTitle",
  "actionOpenKnowledge",
];

test("all 4 locales have complete and matching M10 knowledge hub and guide keys", () => {
  let knowledgeKeysRef = null;

  for (const loc of LOCALES) {
    const appJson = JSON.parse(
      readFileSync(new URL(`../../../../public/locales/${loc}/application.json`, import.meta.url), "utf8"),
    );

    assert.equal(typeof appJson.navbar?.knowledgeHub, "string", `${loc} missing navbar.knowledgeHub`);
    assert.ok(appJson.navbar.knowledgeHub.trim().length > 0, `${loc} navbar.knowledgeHub empty`);

    assert.ok(appJson.knowledge && typeof appJson.knowledge === "object", `${loc} missing knowledge section`);
    for (const k of EXPECTED_KNOWLEDGE_KEYS) {
      assert.equal(typeof appJson.knowledge[k], "string", `${loc} missing knowledge.${k}`);
      assert.ok(appJson.knowledge[k].trim().length > 0, `${loc} knowledge.${k} empty`);
    }

    const keysSorted = Object.keys(appJson.knowledge).sort();
    if (!knowledgeKeysRef) {
      knowledgeKeysRef = keysSorted;
    } else {
      assert.deepEqual(keysSorted, knowledgeKeysRef, `${loc} knowledge keys mismatch en-US`);
    }

    for (const gk of EXPECTED_GUIDE_KEYS) {
      assert.equal(typeof appJson.guide?.[gk], "string", `${loc} missing guide.${gk}`);
      assert.ok(appJson.guide[gk].trim().length > 0, `${loc} guide.${gk} empty`);
    }
  }
});
