import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const localesRoot = path.resolve(__dirname, "../../../../public/locales");
const LANGUAGES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];

function loadLocaleJson(lang, ns) {
  const filePath = path.join(localesRoot, lang, `${ns}.json`);
  return JSON.parse(fs.readFileSync(filePath, "utf8"));
}

function collectKeys(obj, prefix = "") {
  const out = [];
  for (const key of Object.keys(obj).sort()) {
    const full = prefix ? `${prefix}.${key}` : key;
    const val = obj[key];
    if (val && typeof val === "object" && !Array.isArray(val)) {
      out.push(...collectKeys(val, full));
    } else {
      out.push(full);
    }
  }
  return out;
}

const REQUIRED_APP_KEYS = [
  "navbar.photoMap",
  "fileManager.videoResumedAt",
  "fileManager.videoRestart",
  "fileManager.videoRestartedFromStart",
  "mediaTimeline.ariaLabel",
  "mediaTimeline.photosCount",
  "mediaMap.openMapEntry",
  "mediaMap.pageTitle",
  "mediaMap.pageSubtitle",
  "mediaMap.backToFiles",
  "mediaMap.gpsPhotosCount",
  "mediaMap.clusterCount",
  "mediaMap.scopeFolder",
  "mediaMap.scopeAll",
  "mediaMap.emptyTitle",
  "mediaMap.emptyHint",
  "mediaMap.clusterTitle",
  "mediaMap.zoomHere",
  "mediaMap.openFolder",
  "mediaMap.openOriginal",
  "aiAssistant.actionShort",
  "aiAssistant.actionSummarize",
  "aiAssistant.actionAsk",
  "aiAssistant.dialogTitle",
  "aiAssistant.tabSummary",
  "aiAssistant.tabTags",
  "aiAssistant.tabAsk",
  "aiAssistant.excerptTruncated",
  "aiAssistant.generateSummary",
  "aiAssistant.regenerate",
  "aiAssistant.generating",
  "aiAssistant.summaryEmpty",
  "aiAssistant.tagsHint",
  "aiAssistant.tagsEmpty",
  "aiAssistant.applyTags",
  "aiAssistant.tagsApplied",
  "aiAssistant.askEmpty",
  "aiAssistant.roleYou",
  "aiAssistant.roleAssistant",
  "aiAssistant.askPlaceholder",
  "aiAssistant.askSubmit",
  "aiAssistant.requestFailed",
];

const REQUIRED_DASHBOARD_KEYS = [
  "nav.intelligence",
  "intelligence.pageTitle",
  "intelligence.pageSubtitle",
  "intelligence.zeroNoiseNotice",
  "intelligence.aiSectionTitle",
  "intelligence.aiSectionDesc",
  "intelligence.ocrSectionTitle",
  "intelligence.ocrSectionDesc",
  "intelligence.statusEnabled",
  "intelligence.statusDisabled",
  "intelligence.aiEnableLabel",
  "intelligence.ocrEnableLabel",
  "intelligence.aiBaseUrl",
  "intelligence.aiModel",
  "intelligence.aiApiKey",
  "intelligence.ocrMode",
  "intelligence.ocrModeHttp",
  "intelligence.ocrModeCommand",
  "intelligence.ocrTimeoutSec",
  "intelligence.ocrMaxSizeMB",
  "intelligence.ocrEndpoint",
  "intelligence.ocrToken",
  "intelligence.ocrCommand",
  "intelligence.ocrCommandHint",
  "intelligence.timeoutSec",
  "intelligence.keyConfigured",
  "intelligence.clearSecret",
  "intelligence.willClearOnSave",
  "intelligence.keepExistingSecret",
  "intelligence.allowPrivateNetwork",
  "intelligence.allowPrivateNetworkDesc",
  "intelligence.testAI",
  "intelligence.testOCR",
  "intelligence.saved",
  "intelligence.testSuccess",
];

function lookup(obj, dotted) {
  let cur = obj;
  for (const part of dotted.split(".")) {
    if (!cur || typeof cur !== "object" || !(part in cur)) {
      return undefined;
    }
    cur = cur[part];
  }
  return cur;
}

test("Milestone 7 application.json locale keys exist and have parity across all 4 locales", () => {
  const baseline = loadLocaleJson("en-US", "application");
  for (const key of REQUIRED_APP_KEYS) {
    assert.ok(lookup(baseline, key), `en-US application.json missing ${key}`);
  }

  const baseAppSections = {
    mediaTimeline: collectKeys(baseline.mediaTimeline),
    mediaMap: collectKeys(baseline.mediaMap),
    aiAssistant: collectKeys(baseline.aiAssistant),
  };

  for (const lang of LANGUAGES) {
    const doc = loadLocaleJson(lang, "application");
    for (const key of REQUIRED_APP_KEYS) {
      const val = lookup(doc, key);
      assert.equal(typeof val, "string", `${lang} application.json missing ${key}`);
      assert.ok(val.trim().length > 0, `${lang} application.json empty ${key}`);
    }
    assert.deepEqual(collectKeys(doc.mediaTimeline), baseAppSections.mediaTimeline, `${lang} mediaTimeline parity`);
    assert.deepEqual(collectKeys(doc.mediaMap), baseAppSections.mediaMap, `${lang} mediaMap parity`);
    assert.deepEqual(collectKeys(doc.aiAssistant), baseAppSections.aiAssistant, `${lang} aiAssistant parity`);
  }
});

test("Milestone 7 dashboard.json intelligence keys exist and have parity across all 4 locales", () => {
  const baseline = loadLocaleJson("en-US", "dashboard");
  const baseIntelligenceKeys = collectKeys(baseline.intelligence);

  for (const lang of LANGUAGES) {
    const doc = loadLocaleJson(lang, "dashboard");
    for (const key of REQUIRED_DASHBOARD_KEYS) {
      const val = lookup(doc, key);
      assert.equal(typeof val, "string", `${lang} dashboard.json missing ${key}`);
      assert.ok(val.trim().length > 0, `${lang} dashboard.json empty ${key}`);
    }
    assert.deepEqual(collectKeys(doc.intelligence), baseIntelligenceKeys, `${lang} intelligence section parity`);
  }
});
