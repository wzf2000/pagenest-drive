import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadGuideData() {
  const fullPath = path.resolve("assets/src/component/Pages/Guide/guideData.ts");
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  new Function("exports", "module", transpiled)(mod.exports, mod);
  return mod.exports;
}

test("onboarding auto-open rules and per-user dismissal persistence", () => {
  const {
    isOnboardingDismissed,
    markOnboardingDismissed,
    shouldAutoOpenOnboarding,
  } = loadGuideData();

  const mem = new Map();
  const storage = {
    getItem: (k) => mem.get(k) ?? null,
    setItem: (k, v) => mem.set(k, v),
  };

  // Anonymous or dashboard/public routes never auto-open onboarding.
  assert.equal(shouldAutoOpenOnboarding({ userId: undefined, pathname: "/home", isDashboard: false, storage }), false);
  assert.equal(shouldAutoOpenOnboarding({ userId: "u1", pathname: "/admin/home", isDashboard: true, storage }), false);
  assert.equal(shouldAutoOpenOnboarding({ userId: "u1", pathname: "/collect/tok", isDashboard: false, storage }), false);
  assert.equal(shouldAutoOpenOnboarding({ userId: "u1", pathname: "/guide", isDashboard: false, storage }), false);

  // First-time signed-in user on /home auto-opens onboarding.
  assert.equal(shouldAutoOpenOnboarding({ userId: "u1", pathname: "/home", isDashboard: false, storage }), true);
  assert.equal(isOnboardingDismissed("u1", storage), false);

  // Dismissing persists only for that user ID.
  markOnboardingDismissed("u1", storage);
  assert.equal(isOnboardingDismissed("u1", storage), true);
  assert.equal(shouldAutoOpenOnboarding({ userId: "u1", pathname: "/home", isDashboard: false, storage }), false);
  assert.equal(shouldAutoOpenOnboarding({ userId: "u2", pathname: "/home", isDashboard: false, storage }), true);
});

test("guide playbooks cover all categories and filter cleanly", () => {
  const { GUIDE_PLAYBOOKS, GUIDE_SHORTCUTS, ONBOARDING_STEPS, filterGuidePlaybooks } = loadGuideData();

  assert.equal(GUIDE_PLAYBOOKS.length, 13);
  assert.equal(GUIDE_SHORTCUTS.length, 9);
  assert.equal(ONBOARDING_STEPS.length, 4);

  const vaultOnly = filterGuidePlaybooks(GUIDE_PLAYBOOKS, "security", "", (k) => k);
  assert.equal(vaultOnly.length, 1);
  assert.equal(vaultOnly[0].id, "vault-and-cli");

  const matched = filterGuidePlaybooks(GUIDE_PLAYBOOKS, "all", "pagenest-cli watch", (k) => k);
  assert.equal(matched.length, 1);
  assert.equal(matched[0].id, "vault-and-cli");
});

test("all 4 locales have matching guide and navbar.guide translation keys", () => {
  const locales = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
  const keySets = locales.map((loc) => {
    const data = JSON.parse(fs.readFileSync(path.resolve(`assets/public/locales/${loc}/application.json`), "utf8"));
    assert.ok(data.navbar?.guide, `${loc} missing navbar.guide`);
    assert.ok(data.guide && typeof data.guide === "object", `${loc} missing guide section`);
    return Object.keys(data.guide).sort();
  });

  for (let i = 1; i < keySets.length; i++) {
    assert.deepEqual(keySets[i], keySets[0], `locale ${locales[i]} guide keys mismatch en-US`);
  }

  // Verify every translation key referenced in guideData.ts exists in en-US.
  const { GUIDE_PLAYBOOKS, GUIDE_SHORTCUTS, ONBOARDING_STEPS } = loadGuideData();
  const en = JSON.parse(fs.readFileSync(path.resolve("assets/public/locales/en-US/application.json"), "utf8"));
  const referenced = new Set();
  for (const s of GUIDE_SHORTCUTS) {
    referenced.add(s.labelKey);
    referenced.add(s.descKey);
  }
  for (const st of ONBOARDING_STEPS) {
    referenced.add(st.titleKey);
    referenced.add(st.descKey);
    st.highlightsKeys.forEach((k) => referenced.add(k));
    if (st.actionLabelKey) referenced.add(st.actionLabelKey);
  }
  for (const pb of GUIDE_PLAYBOOKS) {
    referenced.add(pb.titleKey);
    referenced.add(pb.summaryKey);
    pb.stepKeys.forEach((k) => referenced.add(k));
    if (pb.exampleTitleKey) referenced.add(pb.exampleTitleKey);
    referenced.add(pb.actionLabelKey);
  }
  for (const fullKey of referenced) {
    const subKey = fullKey.replace(/^guide\./, "");
    assert.ok(en.guide[subKey], `Missing en-US translation for ${fullKey}`);
  }
});
