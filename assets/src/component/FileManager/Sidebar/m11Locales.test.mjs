import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
const SECTIONS = ["fileComments", "spaceActivities", "shareReview"];
const EXTRA_SHARE_DELIVERY_KEYS = [
  "reviewSectionTitle",
  "allowReviewComments",
  "allowReviewCommentsHint",
  "allowPicks",
  "allowPicksHint",
];
const EXTRA_GUIDE_KEYS = [
  "pbCollabReviewTitle",
  "pbCollabReviewSummary",
  "pbCollabReviewS1",
  "pbCollabReviewS2",
  "pbCollabReviewS3",
  "pbCollabReviewExTitle",
];

function loadLocale(loc) {
  return JSON.parse(
    fs.readFileSync(new URL(`../../../../public/locales/${loc}/application.json`, import.meta.url), "utf8"),
  );
}

function collectKeys(obj, prefix = "") {
  const keys = [];
  for (const [k, v] of Object.entries(obj || {})) {
    const full = prefix ? `${prefix}.${k}` : k;
    if (v && typeof v === "object" && !Array.isArray(v)) {
      keys.push(...collectKeys(v, full));
    } else {
      keys.push(full);
    }
  }
  return keys.sort();
}

test("all 4 locales have complete matching M11 collaboration, space activity, and share review keys", () => {
  const loaded = Object.fromEntries(LOCALES.map((loc) => [loc, loadLocale(loc)]));
  const en = loaded["en-US"];

  for (const section of SECTIONS) {
    assert.ok(en[section] && typeof en[section] === "object", `en-US missing section ${section}`);
    const baseKeys = collectKeys(en[section]);
    for (const loc of LOCALES) {
      assert.deepEqual(collectKeys(loaded[loc][section]), baseKeys, `${loc} section ${section} mismatch`);
    }
  }

  for (const key of EXTRA_SHARE_DELIVERY_KEYS) {
    for (const loc of LOCALES) {
      assert.ok(loaded[loc].shareDelivery?.[key], `${loc} missing shareDelivery.${key}`);
    }
  }

  for (const key of EXTRA_GUIDE_KEYS) {
    for (const loc of LOCALES) {
      assert.ok(loaded[loc].guide?.[key], `${loc} missing guide.${key}`);
    }
  }
});
