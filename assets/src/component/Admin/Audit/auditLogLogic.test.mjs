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

const auditLogic = loadTsModule(new URL("./auditLogLogic.ts", import.meta.url));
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

test("normalizeAuditFilterParams and buildAuditExportQueryString preserve active filters", () => {
  const params = auditLogic.normalizeAuditFilterParams({
    q: "  oidc ",
    category: "auth",
    action: "",
    outcome: "denied",
    from: "2026-12-01",
    to: "2026-12-09",
    page: 2,
    page_size: 25,
  });
  assert.deepEqual(params, {
    q: "oidc",
    category: "auth",
    outcome: "denied",
    from: "2026-12-01",
    to: "2026-12-09",
    page: 2,
    page_size: 25,
  });

  const csvURL = auditLogic.buildAuditExportQueryString(params, "csv");
  assert.equal(
    csvURL,
    "/api/ext/v1/admin/audit-logs/export?format=csv&q=oidc&category=auth&outcome=denied&from=2026-12-01&to=2026-12-09",
  );
  assert.equal(extAdminOps.buildAuditExportPath(params, "json"),
    "/api/ext/v1/admin/audit-logs/export?format=json&q=oidc&category=auth&outcome=denied&from=2026-12-01&to=2026-12-09",
  );
});

test("computeDatePresetRange produces deterministic UTC YYYY-MM-DD windows", () => {
  const fixedNow = new Date("2026-12-09T06:00:00Z");
  assert.deepEqual(auditLogic.computeDatePresetRange("today", fixedNow), {
    from: "2026-12-09",
    to: "2026-12-09",
  });
  assert.deepEqual(auditLogic.computeDatePresetRange("7d", fixedNow), {
    from: "2026-12-03",
    to: "2026-12-09",
  });
  assert.deepEqual(auditLogic.computeDatePresetRange("all", fixedNow), {
    from: "",
    to: "",
  });
});

test("getOutcomeColorToken maps outcomes cleanly", () => {
  assert.equal(auditLogic.getOutcomeColorToken("success"), "success");
  assert.equal(auditLogic.getOutcomeColorToken("denied"), "warning");
  assert.equal(auditLogic.getOutcomeColorToken("error"), "error");
});
