import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const ts = require("typescript");

const loadTsModule = (url, deps = {}) => {
  const compiled = ts.transpileModule(readFileSync(url, "utf8"), {
    fileName: url.pathname,
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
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
};

const logic = loadTsModule(new URL("./securityRiskLogic.ts", import.meta.url));
const sentCalls = [];
const extSecurity = loadTsModule(new URL("../../../api/extSecurity.ts", import.meta.url), {
  "./extAdminOps.ts": {},
  "./extFileRequests.ts": {},
  "./request.ts": {
    defaultOpts: { noCredential: false, skipBatchError: false, errorSnackbarMsg: (e) => e.message },
    send: (url, config, opts) => {
      sentCalls.push({ url, config, opts });
      return { url, config, opts };
    },
  },
});

const tests = [];
const run = (name, fn) => {
  fn();
  tests.push(name);
};

run("parseDomainLines and parsePatternLines normalize and deduplicate rules", () => {
  assert.deepEqual(
    logic.parseDomainLines("https://Blog.Example.com/post\n*.cdn.example, blog.example.com\n\n"),
    ["blog.example.com", "*.cdn.example"],
  );
  assert.deepEqual(logic.parsePatternLines("Scrapy/2.11\ncurl, scrapy/2.11\n  Wget  "), [
    "Scrapy/2.11",
    "curl",
    "Wget",
  ]);
  assert.equal(logic.formatRuleLines(["a.com", "*.b.com"]), "a.com\n*.b.com");
});

run("validateRiskControlConfig enforces valid bounds", () => {
  assert.deepEqual(logic.validateRiskControlConfig(logic.DEFAULT_RISK_CONTROL_CONFIG), { ok: true });
  assert.deepEqual(
    logic.validateRiskControlConfig({ ...logic.DEFAULT_RISK_CONTROL_CONFIG, bulk_window_seconds: 2 }),
    { ok: false, field: "bulk_window_seconds", code: "out_of_range" },
  );
  assert.deepEqual(
    logic.validateRiskControlConfig({ ...logic.DEFAULT_RISK_CONTROL_CONFIG, bulk_max_downloads: 0 }),
    { ok: false, field: "bulk_max_downloads", code: "out_of_range" },
  );
  assert.deepEqual(
    logic.validateRiskControlConfig({ ...logic.DEFAULT_RISK_CONTROL_CONFIG, bulk_max_bytes_mb: -1 }),
    { ok: false, field: "bulk_max_bytes_mb", code: "out_of_range" },
  );
  assert.deepEqual(
    logic.validateRiskControlConfig({ ...logic.DEFAULT_RISK_CONTROL_CONFIG, alert_cooldown_seconds: 999999 }),
    { ok: false, field: "alert_cooldown_seconds", code: "out_of_range" },
  );
});

run("sanitizeAdminSessionParams and login method badges behave predictably", () => {
  assert.deepEqual(
    logic.sanitizeAdminSessionParams({
      q: " alice ",
      user_id: "",
      ip: " 198.51.100.1 ",
      include_revoked: false,
      page: 2,
      page_size: 25,
    }),
    { page: 2, page_size: 25, q: "alice", ip: "198.51.100.1" },
  );
  assert.equal(logic.isSessionRevoked({ revoked_at: 0 }), false);
  assert.equal(logic.isSessionRevoked({ revoked_at: 1700000000 }), true);
  assert.deepEqual(logic.getLoginMethodBadge("oidc"), { methodKey: "oidc", color: "info" });
  assert.deepEqual(logic.getLoginMethodBadge("passkey"), { methodKey: "passkey", color: "success" });
});

run("extSecurity API helpers target expected endpoints and methods", () => {
  sentCalls.length = 0;
  extSecurity.sendListMySessions();
  extSecurity.sendRevokeMySession("sess_1");
  extSecurity.sendRevokeOtherMySessions();
  extSecurity.sendAdminListSessions({ page: 1, page_size: 25, q: "bob" });
  extSecurity.sendAdminRevokeSession("sess_2");
  extSecurity.sendAdminRevokeUserSessions("usr_abc");
  extSecurity.sendAdminGetRiskControl();
  extSecurity.sendAdminUpdateRiskControl(logic.DEFAULT_RISK_CONTROL_CONFIG);
  extSecurity.sendAdminTestRiskControl({ referer: "https://evil.example", user_agent: "Mozilla/5.0" });

  assert.equal(sentCalls[0].url, "/api/ext/v1/sessions");
  assert.equal(sentCalls[1].url, "/api/ext/v1/sessions/sess_1");
  assert.equal(sentCalls[1].config.method, "DELETE");
  assert.equal(sentCalls[2].url, "/api/ext/v1/sessions/revoke-others");
  assert.equal(sentCalls[3].url, "/api/ext/v1/admin/sessions");
  assert.equal(sentCalls[4].url, "/api/ext/v1/admin/sessions/sess_2");
  assert.equal(sentCalls[5].url, "/api/ext/v1/admin/sessions/revoke-user/usr_abc");
  assert.equal(sentCalls[6].url, "/api/ext/v1/admin/security/risk-control");
  assert.equal(sentCalls[7].config.method, "PUT");
  assert.equal(sentCalls[8].url, "/api/ext/v1/admin/security/risk-control/test");
});

console.log(`PASS (${tests.length} tests): ${tests.join(", ")}`);
