import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const LOCALES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];

const EXPECTED_APP_KEYS = {
  navbar: ["commandPaletteColumnsView"],
  fileManager: [
    "columnsView",
    "columnsFilterHint",
    "columnsFilterPlaceholder",
    "columnsNoFilterMatches",
    "columnsEmptyFolder",
    "columnsLoadMore",
    "loadFailed",
    "clipboardCopiedSingle",
    "clipboardCutSingle",
    "clipboardCopiedCount",
    "clipboardCutCount",
    "clipboardPaste",
    "clipboardPasteHere",
    "clipboardClear",
    "clipboardCopyAction",
    "clipboardCutAction",
    "clipboardReadonlyWarning",
    "clipboardCopiedToast",
    "clipboardCutToast",
    "clipboardPasteTrashBlocked",
    "clipboardPasteReadonlyBlocked",
    "clipboardPasteCrossFsBlocked",
    "clipboardPasteSameDir",
  ],
  setting: [
    "activeSessionsTitle",
    "activeSessionsDesc",
    "sessionRevokeOthers",
    "sessionRevokeOthersConfirm",
    "sessionRevokeOthersSuccess",
    "sessionRevokeConfirm",
    "sessionRevokeCurrentConfirm",
    "sessionRevokedSuccess",
    "sessionLoadUnavailable",
    "sessionEmpty",
    "sessionUnknownDevice",
    "sessionCurrent",
    "sessionMethod_password",
    "sessionMethod_oidc",
    "sessionMethod_passkey",
    "sessionMethod_2fa",
    "sessionMethod_unknown",
    "sessionLastSeen",
    "sessionCreated",
    "sessionSignOutHere",
    "sessionRevoke",
  ],
  guide: [
    "scClipboardCopyCut",
    "scClipboardCopyCutDesc",
    "scColumnsNav",
    "scColumnsNavDesc",
    "pbColumnsClipboardTitle",
    "pbColumnsClipboardSummary",
    "pbColumnsClipboardS1",
    "pbColumnsClipboardS2",
    "pbColumnsClipboardS3",
    "pbColumnsClipboardExTitle",
  ],
};

test("all 4 locales have complete and non-empty M9 application.json and dashboard.json keys", () => {
  let securityKeysRef = null;

  for (const loc of LOCALES) {
    const appJson = JSON.parse(
      readFileSync(new URL(`../../../../public/locales/${loc}/application.json`, import.meta.url), "utf8"),
    );
    const dashJson = JSON.parse(
      readFileSync(new URL(`../../../../public/locales/${loc}/dashboard.json`, import.meta.url), "utf8"),
    );

    for (const [section, keys] of Object.entries(EXPECTED_APP_KEYS)) {
      assert.ok(appJson[section], `${loc}/application.json missing section "${section}"`);
      for (const k of keys) {
        assert.equal(
          typeof appJson[section][k],
          "string",
          `${loc}/application.json missing ${section}.${k}`,
        );
        assert.ok(appJson[section][k].trim().length > 0, `${loc} ${section}.${k} is empty`);
      }
    }

    assert.equal(typeof dashJson.nav?.security, "string", `${loc}/dashboard.json missing nav.security`);
    assert.ok(dashJson.nav.security.trim().length > 0);
    assert.ok(
      dashJson.security && Object.keys(dashJson.security).length >= 70,
      `${loc}/dashboard.json missing dashboard:security section`,
    );

    const secKeys = Object.keys(dashJson.security).sort();
    for (const k of secKeys) {
      assert.ok(
        typeof dashJson.security[k] === "string" && dashJson.security[k].trim().length > 0,
        `${loc} dashboard:security.${k} empty`,
      );
    }

    if (!securityKeysRef) {
      securityKeysRef = secKeys;
    } else {
      assert.deepEqual(secKeys, securityKeysRef, `${loc} dashboard:security keys mismatch`);
    }
  }
});
