// Unit tests for File Requests & Collect validation helpers, write-only URL building, and anonymous API options.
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

const validation = loadTsModule(new URL("./collectValidation.ts", import.meta.url));
const sentCalls = [];
const extFileRequests = loadTsModule(new URL("../../../api/extFileRequests.ts", import.meta.url), {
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

run("parseAllowedExtsInput normalizes, deduplicates, and strips globs", () => {
  assert.deepEqual(validation.parseAllowedExtsInput(".PDF, *.png; docx ,, pdf"), [".pdf", ".png", ".docx"]);
  assert.deepEqual(validation.parseAllowedExtsInput("   , . "), []);
});

run("parseSizeMBInput converts positive MB to bytes safely", () => {
  assert.equal(validation.parseSizeMBInput("10"), 10 * 1024 * 1024);
  assert.equal(validation.parseSizeMBInput("0"), 0);
  assert.equal(validation.parseSizeMBInput("-5"), 0);
  assert.equal(validation.parseSizeMBInput("invalid"), 0);
});

run("validateQueuedCollectFile enforces status, size, extension, traversal, and slots", () => {
  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "design.PDF", size: 1024 },
      { accepting_uploads: true, max_file_size: 2048, allowed_exts: [".pdf", ".png"] },
      2,
    ),
    { ok: true },
  );

  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "design.pdf", size: 1024 },
      { accepting_uploads: false, max_file_size: 2048, allowed_exts: [] },
      2,
    ),
    { ok: false, reason: "not_accepting" },
  );

  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "../secret.pdf", size: 512 },
      { accepting_uploads: true },
      2,
    ),
    { ok: false, reason: "invalid_name" },
  );

  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "huge.pdf", size: 4096 },
      { accepting_uploads: true, max_file_size: 2048 },
      2,
    ),
    { ok: false, reason: "too_large" },
  );

  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "payload.exe", size: 512 },
      { accepting_uploads: true, allowed_exts: [".pdf", ".png"] },
      2,
    ),
    { ok: false, reason: "ext_not_allowed", ext: ".exe" },
  );

  assert.deepEqual(
    validation.validateQueuedCollectFile(
      { name: "extra.pdf", size: 512 },
      { accepting_uploads: true, allowed_exts: [".pdf"] },
      0,
    ),
    { ok: false, reason: "limit_reached" },
  );
});

run("computeRemainingUploads & normalizeFolderURIInput & buildCollectUrl behave accurately", () => {
  assert.equal(validation.computeRemainingUploads(0, 10, 2), null);
  assert.equal(validation.computeRemainingUploads(5, 3, 1), 1);
  assert.equal(validation.computeRemainingUploads(5, 6, 1), 0);

  assert.equal(validation.normalizeFolderURIInput(""), "cloudreve://my");
  assert.equal(validation.normalizeFolderURIInput("/Inbox/Q4"), "cloudreve://my/Inbox/Q4");
  assert.equal(validation.normalizeFolderURIInput("cloudreve://my/Inbox"), "cloudreve://my/Inbox");

  assert.equal(
    validation.buildCollectUrl("drop-q4", "https://drive.example.com/"),
    "https://drive.example.com/collect/drop-q4",
  );
  assert.equal(
    validation.buildCollectUrl("/collect/abc123", "https://drive.example.com"),
    "https://drive.example.com/collect/abc123",
  );
});

run("extFileRequests API calls isolate public collect endpoints with noCredential", () => {
  sentCalls.length = 0;
  extFileRequests.sendGetPublicCollect("req-1", "pass-123");
  extFileRequests.sendUnlockPublicCollect("req-1", "pass-123");
  extFileRequests.sendUploadPublicCollect("req-1", { fakeForm: true }, "pass-123");
  extFileRequests.sendCreateFileRequest({ uri: "cloudreve://my/Inbox", title: "Assets" });

  assert.equal(sentCalls[0].url, "/api/ext/v1/collect/req-1");
  assert.equal(sentCalls[0].opts.noCredential, true);
  assert.equal(sentCalls[0].config.headers["X-Collect-Password"], "pass-123");

  assert.equal(sentCalls[1].url, "/api/ext/v1/collect/req-1/unlock");
  assert.equal(sentCalls[1].opts.noCredential, true);

  assert.equal(sentCalls[2].url, "/api/ext/v1/collect/req-1/upload");
  assert.equal(sentCalls[2].opts.noCredential, true);
  assert.equal(sentCalls[2].config.headers["X-Collect-Password"], "pass-123");

  assert.equal(sentCalls[3].url, "/api/ext/v1/file-requests");
  assert.equal(sentCalls[3].opts.noCredential, false);
});

console.log(`PASS (${tests.length} tests): ${tests.join(", ")}`);
