import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];

const EXPECTED_FILE_MANAGER_KEYS = [
  "filingRules",
  "filingRulesShort",
  "batchRename",
  "copyMarkdownRef",
  "copyMarkdownRefShort",
  "copyDirectLinkRef",
  "copyDirectLinkShort",
  "copyWikilinkShort",
  "directLinkUnavailable",
  "backlinksTitle",
  "loadingBacklinks",
  "noBacklinks",
  "compareDiff",
  "compareVersions",
  "versionDiffTitle",
  "diffBaseVersion",
  "diffTargetVersion",
  "diffSwapVersions",
  "diffModeSplit",
  "diffModeUnified",
  "diffCollapseUnchanged",
  "diffLoading",
  "diffTooLarge",
  "diffBinaryUnsupported",
  "diffNoChanges",
  "diffCollapsedLines",
];

const EXPECTED_MODALS_KEYS = [
  "close",
  "batchRenameTitle",
  "batchRenameReadyCount",
  "batchRenameIssueCount",
  "batchRenameFind",
  "batchRenameReplace",
  "batchRenamePrefix",
  "batchRenameSuffix",
  "batchRenameStartNum",
  "batchRenameTokensHint",
  "batchRenameRegex",
  "batchRenameCaseSensitive",
  "batchRenamePreserveExt",
  "batchRenameRegexError",
  "batchRenameSuccess",
  "batchRenamePartial",
  "batchRenameOriginal",
  "batchRenamePreview",
  "batchRenameStatus",
  "batchRenameStatusReady",
  "batchRenameStatusConflict",
  "batchRenameStatusInvalid",
  "batchRenameStatusUnchanged",
  "batchRenameApply",
  "filingRulesTitle",
  "filingRulesScopeHint",
  "filingRulesActiveList",
  "filingRulesEmpty",
  "filingRuleDeleted",
  "filingRuleSaved",
  "filingRuleValidationHint",
  "filingRuleEditHeading",
  "filingRuleCreateHeading",
  "filingRuleName",
  "filingRuleExtensions",
  "filingRulePriority",
  "filingRuleNamePattern",
  "filingRuleTargetTemplate",
  "filingRulePresets",
  "filingRuleEnabled",
  "filingRuleSamples",
  "filingRulePreviewBtn",
  "filingRuleNoMatch",
  "filingRuleCancelEdit",
  "filingRuleUpdateBtn",
  "filingRuleCreateBtn",
];

const EXPECTED_MARKDOWN_KEYS = [
  "discardUnsavedAndNavigate",
  "openTargetFailed",
  "imageArchived",
  "imageArchiveFailed",
  "linkTargetNotFound",
  "wikilinkNotFound",
  "uploadingImage",
  "chooseMatchedNote",
];

function loadLocaleJson(locale) {
  const filePath = path.resolve(process.cwd(), "assets/public/locales", locale, "application.json");
  const raw = fs.readFileSync(filePath, "utf8");
  return JSON.parse(raw);
}

test("Milestone 6 i18n keys exist and match across all four locales", () => {
  const loaded = Object.fromEntries(LOCALES.map((loc) => [loc, loadLocaleJson(loc)]));

  for (const loc of LOCALES) {
    const doc = loaded[loc];
    assert.ok(doc.fileManager && typeof doc.fileManager === "object", `${loc}: missing fileManager`);
    assert.ok(doc.modals && typeof doc.modals === "object", `${loc}: missing modals`);
    assert.ok(doc.markdown && typeof doc.markdown === "object", `${loc}: missing markdown`);

    for (const k of EXPECTED_FILE_MANAGER_KEYS) {
      assert.equal(typeof doc.fileManager[k], "string", `${loc}: fileManager.${k} must be string`);
      assert.ok(doc.fileManager[k].trim().length > 0, `${loc}: fileManager.${k} must be non-empty`);
    }
    for (const k of EXPECTED_MODALS_KEYS) {
      assert.equal(typeof doc.modals[k], "string", `${loc}: modals.${k} must be string`);
      assert.ok(doc.modals[k].trim().length > 0, `${loc}: modals.${k} must be non-empty`);
    }
    for (const k of EXPECTED_MARKDOWN_KEYS) {
      assert.equal(typeof doc.markdown[k], "string", `${loc}: markdown.${k} must be string`);
      assert.ok(doc.markdown[k].trim().length > 0, `${loc}: markdown.${k} must be non-empty`);
    }
  }

  const baseReadingKeys = Object.keys(loaded["en-US"].reading ?? {}).sort();
  const baseMarkdownKeys = Object.keys(loaded["en-US"].markdown ?? {}).sort();
  for (const loc of LOCALES.slice(1)) {
    assert.deepEqual(
      Object.keys(loaded[loc].reading ?? {}).sort(),
      baseReadingKeys,
      `${loc}: reading section keyset mismatch`,
    );
    assert.deepEqual(
      Object.keys(loaded[loc].markdown ?? {}).sort(),
      baseMarkdownKeys,
      `${loc}: markdown section keyset mismatch`,
    );
  }
});
