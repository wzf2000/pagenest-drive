import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
const LOCALES_ROOT = path.resolve(process.cwd(), "assets/public/locales");

const GUIDE_KEYS = [
  "pbOfflineShortcutsSnapshotTitle",
  "pbOfflineShortcutsSnapshotSummary",
  "pbOfflineShortcutsSnapshotS1",
  "pbOfflineShortcutsSnapshotS2",
  "pbOfflineShortcutsSnapshotS3",
  "pbOfflineShortcutsSnapshotExTitle",
  "actionOpenBackup",
];

test("M14 offlinePack, shortcuts, reading, guide, and dashboard backup keys have full parity across 4 locales", () => {
  const refApp = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, "en-US/application.json"), "utf8"));
  const refDash = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, "en-US/dashboard.json"), "utf8"));

  for (const section of ["offlinePack", "shortcuts"]) {
    const refKeys = Object.keys(refApp[section] ?? {}).sort();
    assert.ok(refKeys.length >= 10, `expected en-US ${section} keys`);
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
    assert.ok(
      typeof appJson.reading?.annotationQueuedOffline === "string" &&
        appJson.reading.annotationQueuedOffline.trim().length > 0,
      `${loc} missing reading.annotationQueuedOffline`,
    );
    for (const gk of GUIDE_KEYS) {
      assert.ok(
        typeof appJson.guide?.[gk] === "string" && appJson.guide[gk].trim().length > 0,
        `${loc} missing guide.${gk}`,
      );
    }
  }

  const refBackupKeys = Object.keys(refDash.backup ?? {}).sort();
  assert.ok(refBackupKeys.length >= 20, "expected en-US dashboard.backup keys");
  for (const loc of LOCALES) {
    const dashJson = JSON.parse(fs.readFileSync(path.join(LOCALES_ROOT, loc, "dashboard.json"), "utf8"));
    assert.ok(
      typeof dashJson.nav?.backup === "string" && dashJson.nav.backup.trim().length > 0,
      `${loc} missing dashboard.nav.backup`,
    );
    assert.deepEqual(
      Object.keys(dashJson.backup ?? {}).sort(),
      refBackupKeys,
      `${loc} dashboard.backup keys mismatch en-US`,
    );
    for (const k of refBackupKeys) {
      assert.ok(
        typeof dashJson.backup[k] === "string" && dashJson.backup[k].trim().length > 0,
        `${loc} dashboard.backup.${k} empty`,
      );
    }
  }
});
