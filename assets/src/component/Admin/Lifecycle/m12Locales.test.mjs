import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
const LOCALES_ROOT = path.resolve(process.cwd(), "assets/public/locales");

const GUIDE_KEYS = [
  "pbAudioLifecycleTitle",
  "pbAudioLifecycleSummary",
  "pbAudioLifecycleS1",
  "pbAudioLifecycleS2",
  "pbAudioLifecycleS3",
  "pbAudioLifecycleExTitle",
  "actionOpenLifecycle",
];

test("M12 audioPlayer, guide, and dashboard lifecycle locale keys have full parity across 4 locales", () => {
  const refApp = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, "en-US/application.json"), "utf8"));
  const refDash = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, "en-US/dashboard.json"), "utf8"));

  const refAudioKeys = Object.keys(refApp.audioPlayer ?? {}).sort();
  const refLifecycleKeys = Object.keys(refDash.lifecycle ?? {}).sort();
  assert.ok(refAudioKeys.length >= 20, "expected audioPlayer keys");
  assert.ok(refLifecycleKeys.length >= 45, "expected lifecycle keys");

  for (const loc of LOCALES) {
    const appJson = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, loc, "application.json"), "utf8"));
    const dashJson = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, loc, "dashboard.json"), "utf8"));

    assert.deepEqual(
      Object.keys(appJson.audioPlayer ?? {}).sort(),
      refAudioKeys,
      `${loc} audioPlayer keys mismatch en-US`,
    );
    for (const k of refAudioKeys) {
      assert.ok(appJson.audioPlayer[k].trim().length > 0, `${loc} audioPlayer.${k} empty`);
    }
    for (const gk of GUIDE_KEYS) {
      assert.equal(typeof appJson.guide?.[gk], "string", `${loc} missing guide.${gk}`);
      assert.ok(appJson.guide[gk].trim().length > 0, `${loc} guide.${gk} empty`);
    }

    assert.equal(typeof dashJson.nav?.lifecycle, "string", `${loc} missing nav.lifecycle`);
    assert.ok(dashJson.nav.lifecycle.trim().length > 0, `${loc} nav.lifecycle empty`);
    assert.deepEqual(
      Object.keys(dashJson.lifecycle ?? {}).sort(),
      refLifecycleKeys,
      `${loc} lifecycle keys mismatch en-US`,
    );
    for (const k of refLifecycleKeys) {
      assert.ok(dashJson.lifecycle[k].trim().length > 0, `${loc} lifecycle.${k} empty`);
    }
  }
});
