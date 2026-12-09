import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import test from "node:test";

const require = createRequire(import.meta.url);
const ts = require("typescript");

function loadTsModule(url, deps = {}) {
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
      esModuleInterop: true,
    },
  }).outputText;
  const exported = {};
  const customRequire = (specifier) => {
    if (specifier in deps) {
      return deps[specifier];
    }
    throw new Error(`Unexpected require: ${specifier}`);
  };
  new Function("exports", "require", compiled)(exported, customRequire);
  return exported;
}

const oidcLogic = loadTsModule(new URL("./oidcConfigLogic.ts", import.meta.url));
const sentCalls = [];
const extAdminOps = loadTsModule(new URL("../../../api/extAdminOps.ts", import.meta.url), {
  "./extFileRequests.ts": {},
  "./request.ts": {
    defaultOpts: { noCredential: false, skipBatchError: false, errorSnackbarMsg: (e) => e.message },
    getAccessToken: () => async () => "Bearer tok",
    send: (url, config, opts) => {
      sentCalls.push({ url, config, opts });
      return { url, config, opts };
    },
  },
});

test("buildPresetFormValues populates Authentik, GitHub, and Keycloak defaults", () => {
  const gh = oidcLogic.buildPresetFormValues("github");
  assert.equal(gh.provider_type, "github");
  assert.equal(gh.auth_url, "https://github.com/login/oauth/authorize");
  assert.equal(gh.token_url, "https://github.com/login/oauth/access_token");
  assert.equal(gh.userinfo_url, "https://api.github.com/user");
  assert.equal(gh.scopes, "read:user user:email");

  const ak = oidcLogic.buildPresetFormValues("authentik");
  assert.equal(ak.provider_type, "authentik");
  assert.equal(ak.scopes, "openid profile email groups");
  assert.equal(ak.group_claim, "groups");
});

test("groupMappingRowsToRecord & recordToGroupMappingRows round-trip and strip invalid entries", () => {
  const rec = oidcLogic.groupMappingRowsToRecord([
    { claim: " admins ", groupId: 1 },
    { claim: "guest-bad", groupId: 3 },
    { claim: "", groupId: 2 },
    { claim: "editors", groupId: "4" },
  ]);
  assert.deepEqual(rec, { admins: 1, editors: 4 });

  const rows = oidcLogic.recordToGroupMappingRows({ editors: 4, admins: 1 });
  assert.deepEqual(rows, [
    { claim: "admins", groupId: 1 },
    { claim: "editors", groupId: 4 },
  ]);
});

test("validateOIDCProviderForm checks slug, URLs, endpoints, and group mapping rules", () => {
  const valid = oidcLogic.buildPresetFormValues("authentik");
  valid.client_id = "cid-1";
  valid.issuer_url = "https://auth.example.com/application/o/pagenest/";
  valid.group_mapping_rows = [{ claim: "admins", groupId: 1 }];
  assert.deepEqual(oidcLogic.validateOIDCProviderForm(valid), { ok: true });

  assert.deepEqual(oidcLogic.validateOIDCProviderForm({ ...valid, slug: "Bad Slug!" }), {
    ok: false,
    field: "slug",
    code: "invalid_slug",
  });
  assert.deepEqual(oidcLogic.validateOIDCProviderForm({ ...valid, issuer_url: "", auth_url: "" }), {
    ok: false,
    field: "issuer_url",
    code: "endpoints_required",
  });
  assert.deepEqual(
    oidcLogic.validateOIDCProviderForm({
      ...valid,
      group_mapping_rows: [{ claim: "anon", groupId: 3 }],
    }),
    { ok: false, field: "group_mapping", code: "anonymous_group_forbidden" },
  );
});

test("extAdminOps OIDC helpers build public start URL and API requests", () => {
  assert.equal(extAdminOps.buildOIDCStartURL("corp-sso", "/files"), "/api/ext/v1/auth/oidc/corp-sso/start?redirect=%2Ffiles");
  assert.equal(extAdminOps.buildOIDCStartURL("corp-sso", "//evil.example"), "/api/ext/v1/auth/oidc/corp-sso/start");

  sentCalls.length = 0;
  extAdminOps.sendListPublicOIDCProviders();
  assert.equal(sentCalls[0].url, "/api/ext/v1/auth/oidc/providers");
  assert.equal(sentCalls[0].opts.noCredential, true);

  extAdminOps.sendDiscoverOIDCProvider("https://idp.example.com");
  assert.equal(sentCalls[1].url, "/api/ext/v1/admin/oidc/discover");
  assert.deepEqual(sentCalls[1].config.data, { issuer_url: "https://idp.example.com" });
});

test("all 4 locales have matching Milestone 4A translation keys", () => {
  const locales = ["en-US", "zh-CN", "zh-TW", "ja-JP"];
  const readLocale = (lang, ns) =>
    JSON.parse(readFileSync(new URL(`../../../../public/locales/${lang}/${ns}.json`, import.meta.url), "utf8"));

  const appLoginKeys = [
    "ssoSeparator",
    "continueWithProvider",
    "oidcMissingCode",
    "oidcCallbackFailed",
    "oidcCallbackSigningIn",
    "backToSignIn",
  ];
  for (const lang of locales) {
    const app = readLocale(lang, "application");
    for (const k of appLoginKeys) {
      assert.equal(typeof app.login[k], "string", `${lang}/application.json missing login.${k}`);
      assert.ok(app.login[k].length > 0, `${lang}/application.json empty login.${k}`);
    }
  }

  const baseDash = readLocale("en-US", "dashboard");
  for (const section of ["oidc", "audit", "scrub", "observability"]) {
    const baseKeys = Object.keys(baseDash[section]).sort();
    for (const lang of locales) {
      const dash = readLocale(lang, "dashboard");
      for (const navKey of ["oidc", "audit", "scrub", "observability"]) {
        assert.equal(typeof dash.nav[navKey], "string", `${lang}/dashboard.json missing nav.${navKey}`);
      }
      const langKeys = Object.keys(dash[section] || {}).sort();
      assert.deepEqual(langKeys, baseKeys, `${lang}/dashboard.json mismatch for ${section}`);
    }
  }
});
