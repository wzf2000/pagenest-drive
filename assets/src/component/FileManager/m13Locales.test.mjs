import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
const LOCALES_ROOT = path.resolve(process.cwd(), "assets/public/locales");

const GUIDE_KEYS = [
  "pbHighlightsPresetsTitle",
  "pbHighlightsPresetsSummary",
  "pbHighlightsPresetsS1",
  "pbHighlightsPresetsS2",
  "pbHighlightsPresetsS3",
  "pbHighlightsPresetsExTitle",
  "actionOpenSmartViews",
];

test("M13 highlight, folderPreset, metaTemplate, and guide keys have full parity across 4 locales", () => {
  const refApp = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, "en-US/application.json"), "utf8"));
  const sections = ["highlight", "folderPreset", "metaTemplate"];

  for (const section of sections) {
    const refKeys = Object.keys(refApp[section] ?? {}).sort();
    assert.ok(refKeys.length > 0, `expected en-US ${section} keys`);

    for (const loc of LOCALES) {
      const appJson = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, loc, "application.json"), "utf8"));
      assert.deepEqual(
        Object.keys(appJson[section] ?? {}).sort(),
        refKeys,
        `${loc} ${section} keys mismatch en-US`,
      );
      for (const k of refKeys) {
        assert.ok(
          typeof appJson[section][k] === "string" && appJson[section][k].trim().length > 0,
          `${loc} ${section}.${k} empty`,
        );
      }
    }
  }

  for (const loc of LOCALES) {
    const appJson = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, loc, "application.json"), "utf8"));
    for (const gk of GUIDE_KEYS) {
      assert.equal(typeof appJson.guide?.[gk], "string", `${loc} missing guide.${gk}`);
      assert.ok(appJson.guide[gk].trim().length > 0, `${loc} guide.${gk} empty`);
    }
  }
});
