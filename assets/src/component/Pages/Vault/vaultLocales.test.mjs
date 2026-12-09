import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const localesRoot = path.resolve(__dirname, "../../../../public/locales");
const LANGUAGES = ["en-US", "zh-CN", "zh-TW", "ja-JP"];

function loadLocaleAppJson(lang) {
  const filePath = path.join(localesRoot, lang, "application.json");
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

test("Milestone 8 Vault locale keys exist and match cleanly across en-US, zh-CN, zh-TW, ja-JP", () => {
  const baseline = loadLocaleAppJson("en-US");
  assert.ok(baseline.navbar && typeof baseline.navbar.vault === "string", "en-US missing navbar.vault");
  assert.ok(baseline.vault && typeof baseline.vault === "object", "en-US missing vault section");

  const baseVaultKeys = collectKeys(baseline.vault);
  assert.ok(baseVaultKeys.length >= 90, "expected comprehensive vault locale keys");

  for (const lang of LANGUAGES) {
    const doc = loadLocaleAppJson(lang);
    assert.equal(typeof doc.navbar?.vault, "string", `${lang} missing navbar.vault`);
    assert.ok(doc.navbar.vault.trim().length > 0, `${lang} empty navbar.vault`);

    assert.ok(doc.vault && typeof doc.vault === "object", `${lang} missing vault section`);
    const langVaultKeys = collectKeys(doc.vault);
    assert.deepEqual(langVaultKeys, baseVaultKeys, `${lang} vault keyset mismatch against en-US`);

    for (const k of langVaultKeys) {
      const val = doc.vault[k];
      assert.equal(typeof val, "string", `${lang}: vault.${k} must be string`);
      assert.ok(val.trim().length > 0, `${lang}: vault.${k} must not be empty`);
    }
  }
});
