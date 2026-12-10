// Unit tests for Admin Webhooks validation, API wiring, and i18n locale parity across 4 languages.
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

const webhookValidation = loadTsModule(new URL("./webhookValidation.ts", import.meta.url));
const sentCalls = [];
const extWebhooks = loadTsModule(new URL("../../../api/extWebhooks.ts", import.meta.url), {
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

run("validateWebhookForm rejects SSRF local/private targets and invalid settings", () => {
  assert.deepEqual(
    webhookValidation.validateWebhookForm({
      name: "Audit Receiver",
      url: "https://hooks.example.com/ingest",
      events: ["upload.completed", "file_request.submitted"],
      max_retries: 3,
    }),
    { ok: true },
  );

  for (const blockedURL of [
    "http://127.0.0.1:8080/hook",
    "http://localhost/hook",
    "http://169.254.169.254/latest/meta-data",
    "https://10.0.1.5/hook",
    "https://192.168.1.10/hook",
    "https://172.16.0.8/hook",
    "http://[::1]/hook",
    "https://metadata.internal/hook",
  ]) {
    const res = webhookValidation.validateWebhookForm({
      name: "Blocked",
      url: blockedURL,
      events: ["upload.completed"],
      max_retries: 1,
    });
    assert.deepEqual(res, { ok: false, field: "url", code: "url_internal_blocked" }, `Expected block for ${blockedURL}`);
  }

  assert.deepEqual(
    webhookValidation.validateWebhookForm({
      name: "BadScheme",
      url: "ftp://example.com/hook",
      events: ["upload.completed"],
      max_retries: 1,
    }),
    { ok: false, field: "url", code: "url_invalid_protocol" },
  );

  assert.deepEqual(
    webhookValidation.validateWebhookForm({
      name: "NoEvents",
      url: "https://example.com/hook",
      events: [],
      max_retries: 1,
    }),
    { ok: false, field: "events", code: "events_required" },
  );

  assert.deepEqual(
    webhookValidation.validateWebhookForm({
      name: "BadRetry",
      url: "https://example.com/hook",
      events: ["upload.completed"],
      max_retries: 99,
    }),
    { ok: false, field: "max_retries", code: "retries_out_of_range" },
  );
  assert.ok(
    webhookValidation.WEBHOOK_EVENT_OPTIONS.includes("security.download_anomaly"),
    "WEBHOOK_EVENT_OPTIONS should include security.download_anomaly",
  );
});

run("extWebhooks API calls hit expected admin endpoints", () => {
  sentCalls.length = 0;
  extWebhooks.sendListWebhooks(2, 10);
  extWebhooks.sendCreateWebhook({ name: "Test", url: "https://example.com/h", events: ["upload.completed"] });
  extWebhooks.sendTestWebhook("wh_1");
  extWebhooks.sendListWebhookDeliveries("wh_1", 1, 15);

  assert.equal(sentCalls[0].url, "/api/ext/v1/admin/webhooks");
  assert.equal(sentCalls[1].config.method, "POST");
  assert.equal(sentCalls[2].url, "/api/ext/v1/admin/webhooks/wh_1/test");
  assert.equal(sentCalls[3].url, "/api/ext/v1/admin/webhooks/wh_1/deliveries");
});

run("all 4 locales contain complete File Requests, Collect, and Webhooks translation keys", () => {
  const locales = ["zh-CN", "en-US", "zh-TW", "ja-JP"];
  const appReferenceKeys = {};
  const dashReferenceKeys = {};

  for (const loc of locales) {
    const appJson = JSON.parse(
      readFileSync(new URL(`../../../../public/locales/${loc}/application.json`, import.meta.url), "utf8"),
    );
    const dashJson = JSON.parse(
      readFileSync(new URL(`../../../../public/locales/${loc}/dashboard.json`, import.meta.url), "utf8"),
    );

    assert.ok(appJson.navbar?.fileRequests, `${loc} missing navbar.fileRequests`);
    assert.ok(appJson.fileManager?.createFileRequest, `${loc} missing fileManager.createFileRequest`);
    assert.ok(appJson.fileRequests && Object.keys(appJson.fileRequests).length > 30, `${loc} missing fileRequests`);
    assert.ok(appJson.collect && Object.keys(appJson.collect).length > 20, `${loc} missing collect`);
    assert.ok(dashJson.nav?.webhooks, `${loc} missing dashboard:nav.webhooks`);
    assert.ok(dashJson.webhooks && Object.keys(dashJson.webhooks).length > 25, `${loc} missing dashboard:webhooks`);

    const frKeys = Object.keys(appJson.fileRequests).sort();
    const colKeys = Object.keys(appJson.collect).sort();
    const whKeys = Object.keys(dashJson.webhooks).sort();
    if (!appReferenceKeys.fr) {
      appReferenceKeys.fr = frKeys;
      appReferenceKeys.col = colKeys;
      dashReferenceKeys.wh = whKeys;
    } else {
      assert.deepEqual(frKeys, appReferenceKeys.fr, `${loc} fileRequests keys mismatch`);
      assert.deepEqual(colKeys, appReferenceKeys.col, `${loc} collect keys mismatch`);
      assert.deepEqual(whKeys, dashReferenceKeys.wh, `${loc} dashboard webhooks keys mismatch`);
    }
  }
});

console.log(`PASS (${tests.length} tests): ${tests.join(", ")}`);
