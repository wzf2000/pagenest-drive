// Unit-only VM harness: actual uploader/driver code, mocked HTTP and browser
// storage. No service/browser/cloud access. Run with --experimental-vm-modules.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";
import ts from "typescript";

const here = dirname(fileURLToPath(import.meta.url));
const state = {
  owner: "unit-owner",
  calls: [],
  creates: [],
  deleted: [],
  selected: null,
  gate: null,
  transferGate: null,
  failChunk: 0,
  transportChunk: -1,
  transportCreate: false,
  placeholderOwned: true,
  directChunks: [],
  callbackPolicies: [],
};
const storage = new Map();
const storageReads = { keys: 0, items: 0 };
const localStorage = {
  get length() {
    return storage.size;
  },
  key: (index) => {
    storageReads.keys++;
    return [...storage.keys()][index] ?? null;
  },
  getItem: (key) => {
    storageReads.items++;
    return storage.get(key) ?? null;
  },
  setItem: (key, value) => storage.set(key, value),
  removeItem: (key) => storage.delete(key),
};
const networkError = (method, url) => Object.assign(new Error("Synthetic transport failure"), {
  isAxiosError: true, code: "ERR_NETWORK", config: { baseURL: "/api/v4", method, url },
});
class UnconfirmedApiResponse extends Error {}
class CanceledError extends Error {}
class UploaderError extends Error {
  constructor(name, message = "Synthetic upload failure", retryable = false) {
    super(message);
    this.name = name;
    this.retryable = retryable;
  }
  Retryable() {
    return this.retryable;
  }
}
const CancelToken = {
  source() {
    const token = {
      reason: null,
      throwIfRequested() {
        if (this.reason) throw this.reason;
      },
    };
    return {
      token,
      cancel() {
        token.reason ??= new CanceledError("Synthetic cancel");
      },
    };
  },
};
const policyTypes = Object.fromEntries(
  ["local", "remote", "onedrive", "oss", "qiniu", "cos", "upyun", "s3", "obs", "load_balance"].map((x) => [x, x]),
);
class CrUri {
  constructor(uri) {
    this.uri = uri;
  }
  join(name) {
    this.uri = this.uri.replace(/\/$/, "") + "/" + name;
    return this;
  }
  toString() {
    return this.uri;
  }
}
const element = () => {
  const attributes = new Map();
  return {
    setAttribute: (key, value) => attributes.set(key, value),
    removeAttribute: (key) => attributes.delete(key),
    getAttribute: (key) => attributes.get(key) ?? null,
    addEventListener() {},
    click() {},
    style: {},
  };
};
const context = vm.createContext({
  Blob,
  File,
  Event,
  URL,
  console,
  Date,
  Promise,
  setTimeout,
  clearTimeout,
  localStorage,
  navigator: { onLine: true },
  document: { createElement: element, body: { appendChild() {} } },
  window: { addEventListener() {} },
});
const modules = new Map();
const synthetic = (key, exports) => {
  if (!modules.has(key))
    modules.set(
      key,
      new vm.SyntheticModule(
        Object.keys(exports),
        function () {
          for (const [name, value] of Object.entries(exports)) this.setExport(name, value);
        },
        { context, identifier: key },
      ),
    );
  return modules.get(key);
};
const apiSource = await readFile(resolve(here, "api/index.ts"), "utf8");
const apiNames = [...apiSource.matchAll(/export async function (\w+)/g)].map((x) => x[1]);
const api = Object.fromEntries(
  apiNames.map((name) => [
    name,
    async (...args) => {
      state.calls.push(name);
      if (name === "s3LikeUploadCallback") state.callbackPolicies.push(args[2]);
      if (state.transferGate) await state.transferGate;
      args.find((x) => typeof x?.throwIfRequested === "function")?.throwIfRequested();
      const chunk = args.find((x) => x?.chunk instanceof Blob);
      if (chunk && state.failChunk === chunk.index + 1) {
        state.failChunk = 0;
        throw new UploaderError("LocalChunkUploadFailed", "Synthetic retryable chunk failure", true);
      }
      const body = chunk?.chunk ?? args.find((x) => x instanceof Blob);
      args.find((x) => typeof x === "function")?.({ loaded: body?.size ?? 0, total: body?.size ?? 0 });
      if (name === "localUploadChunk" && args.at(-1) === true) {
        state.directChunks.push([args[0], chunk.index]);
        if (state.transportChunk === chunk.index) {
          state.transportChunk = -1;
          throw networkError("post", `/file/upload/${args[0]}/${chunk.index}`);
        }
      }
      return name === "qiniuDriveUploadChunk" ? { etag: "synthetic-etag", md5: "synthetic-md5" } : "synthetic-etag";
    },
  ]),
);
api.createUploadSession = async (request) => {
  state.creates.push({ ...request });
  if (state.transportCreate) throw networkError("put", "/file/upload");
  if (state.gate) await state.gate;
  return {
    session_id: "synthetic-session-" + state.creates.length,
    expires: Math.floor(Date.now() / 1000) + 600,
    chunk_size: 4,
    upload_urls: ["https://storage.invalid/unit-0", "https://storage.invalid/unit-1"],
    storage_policy: { ...state.selected, id: request.policy_id || state.selected.id },
    uri: request.uri,
    callback_secret: "synthetic-only",
  };
};
api.ownsPendingLocalUpload = async () => { state.calls.push("ownsPendingLocalUpload"); return state.placeholderOwned; };
api.deleteUploadSession = async (id) => {
  state.deleted.push(id);
};
const errorSource = await readFile(resolve(here, "errors/index.ts"), "utf8");
const errors = Object.fromEntries(
  [...errorSource.matchAll(/export class (\w+)/g)].map((m) => [m[1], class extends UploaderError {}]),
);
Object.assign(errors, { UploaderError, UploaderErrorName: { NoPolicySelected: "NoPolicySelected" },
  LocalUploadRecoveryError: class extends UploaderError {
    constructor(disposition) { super("LocalUploadRecovery", disposition, disposition === "resume"); this.disposition = disposition; }
  },
});

async function load(filename) {
  if (modules.has(filename)) return modules.get(filename);
  const source = await readFile(filename, "utf8");
  const result = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
    fileName: filename,
    reportDiagnostics: true,
  });
  assert.equal(result.diagnostics?.filter((x) => x.category === ts.DiagnosticCategory.Error).length ?? 0, 0);
  const module = new vm.SourceTextModule(result.outputText, { context, identifier: filename });
  modules.set(filename, module);
  return module;
}
async function linker(specifier, referencing) {
  if (specifier === "axios") return synthetic("axios", { default: { CancelToken, isCancel: e => e instanceof CanceledError,
    isAxiosError: e => e?.isAxiosError === true }, CancelToken, CanceledError });
  let target = resolve(dirname(referencing.identifier), specifier);
  if (target.endsWith("/hooks/useNavigation.tsx")) return synthetic("navigation", { defaultPath: "cloudreve://my" });
  if (target.endsWith("/session"))
    return synthetic("session", { default: { currentUser: () => ({ id: state.owner }) } });
  if (target.endsWith("/api/explorer.ts")) return synthetic("explorer", { PolicyType: policyTypes });
  if (target.endsWith("/api/request.ts")) return synthetic("appRequest", { ApiPrefix: "/api/v4", UnconfirmedApiResponse });
  if (target.endsWith("/util/uri") || target.endsWith("/util/uri.ts")) return synthetic("uri", { default: CrUri });
  if (target === resolve(here, "api")) return synthetic("api", api);
  if (target === resolve(here, "errors")) return synthetic("errors", errors);
  if (target === resolve(here, "utils/request") || target === resolve(here, "utils/request.ts"))
    return synthetic("request", {
      CancelToken,
      request() {
        throw Error("Unexpected real HTTP");
      },
    });
  if (target.endsWith("/utils")) target += "/index.ts";
  else if (!target.endsWith(".ts")) target += ".ts";
  return load(target);
}
const root = await load(resolve(here, "index.ts"));
await root.link(linker);
await root.evaluate();
const Manager = root.namespace.default;
const base = modules.get(resolve(here, "uploader/base.ts")).namespace;
const helper = modules.get(resolve(here, "utils/helper.ts")).namespace;
const Status = base.Status;
const manager = () => new Manager({ logLevel: "OFF", concurrentLimit: 2, dropZone: null, onToast() {} });
const actual = (type, relay = false) => ({ id: "selected-" + type, name: type, type, relay, max_size: 0 });
const task = (auto = true, lastModified = 1700000000000) => ({
  type: 0,
  name: "unit.bin",
  size: 8,
  dst: "cloudreve://my/unit",
  file: new File([new Uint8Array(8)], "unit.bin", { lastModified }),
  policy: {
    id: "placeholder",
    type: "local",
    name: "unit",
    max_size: auto ? 1 : 0,
    allowed_suffix: auto ? ["jpg"] : undefined,
    ...(auto ? { ext_server_auto: true } : {}),
  },
  chunkProgress: [],
  resumed: false,
});
function reset() {
  storage.clear();
  state.owner = "unit-owner";
  state.calls = [];
  state.creates = [];
  state.deleted = [];
  state.gate = null;
  state.transferGate = null;
  state.failChunk = 0;
  state.transportChunk = -1;
  state.transportCreate = false;
  state.placeholderOwned = true;
  state.directChunks = [];
  context.navigator.onLine = true;
  state.callbackPolicies = [];
  storageReads.keys = storageReads.items = 0;
}
const passed = [];
const test = async (name, fn) => {
  reset();
  await fn();
  passed.push(name);
};
const until = async (fn) => {
  for (let i = 0; i < 400 && !fn(); i++) await new Promise((ok) => setTimeout(ok, 5));
  assert.ok(fn());
};

for (const [type, chunkAPI, completeAPI] of [
  ["local", "localUploadChunk"],
  ["remote", "slaveUploadChunk"],
  ["onedrive", "oneDriveUploadChunk", "finishOneDriveUpload"],
  ["oss", "s3LikeUploadChunk", "s3LikeFinishUpload"],
  ["qiniu", "qiniuDriveUploadChunk", "qiniuFinishUpload"],
  ["cos", "s3LikeUploadChunk", "s3LikeUploadCallback"],
  ["upyun", "upyunFormUploadChunk"],
  ["s3", "s3LikeUploadChunk", "s3LikeUploadCallback"],
  ["obs", "s3LikeUploadChunk", "obsFinishUpload"],
])
  await test("single-session auto handoff: " + type, async () => {
    state.selected = actual(type);
    const m = manager(),
      dispatched = [],
      dispatch = m.dispatchUploader.bind(m);
    m.dispatchUploader = (t) => {
      const driver = dispatch(t);
      dispatched.push(driver);
      return driver;
    };
    const t = task(),
      uploader = m.dispatchUploader(t),
      transitions = [];
    uploader.subscribe({
      onTransition: (s) => transitions.push(s),
      onProgress() {},
      onMsg() {},
      onError(e) {
        throw e;
      },
    });
    await uploader.run();
    assert.equal(state.creates.length, 1);
    assert.equal(state.creates[0].policy_id, "");
    assert.equal(t.policy.id, state.selected.id);
    assert.equal(t.policy.ext_server_auto, false);
    assert.equal(dispatched.length, 2, "one automatic placeholder, then one actual driver");
    assert.equal(dispatched[1].constructor, modules.get(resolve(here, "uploader/" + type + ".ts")).namespace.default);
    assert.equal(dispatched[1].task, t);
    assert.equal(dispatched[1].cancelToken, uploader.cancelToken);
    assert.ok(state.calls.includes(chunkAPI));
    if (completeAPI) assert.ok(state.calls.includes(completeAPI));
    assert.deepEqual(state.callbackPolicies, type === "cos" || type === "s3" ? [type] : []);
    assert.equal(uploader.progress.total.loaded, 8);
    assert.equal(uploader.status, Status.finished);
    assert.ok(transitions.includes(Status.processing));
    assert.equal(storage.size, 0);
  });
await test("relay uses local transfer after server selection", async () => {
  state.selected = actual("oss", true);
  await manager().dispatchUploader(task()).run();
  assert.equal(state.calls.filter((x) => x === "localUploadChunk").length, 2);
  assert.ok(!state.calls.includes("s3LikeUploadChunk"));
  assert.equal(state.creates.length, 1);
});
await test("auto bypasses placeholder validator but legacy path remains explicit", async () => {
  state.selected = actual("local");
  const m = manager(),
    automatic = m.dispatchUploader(task());
  await automatic.start();
  await until(() => automatic.status === Status.finished);
  assert.equal(state.creates[0].policy_id, "");
  const legacyTask = task(false),
    legacy = m.dispatchUploader(legacyTask);
  await legacy.run();
  assert.equal(state.creates[1].policy_id, "placeholder");
  assert.equal(legacyTask.extServerAuto, undefined);
});
await test("resume fixes real policy, cache key and remaining chunks", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run(), /Synthetic retryable/);
  assert.equal(storage.size, 1);
  const second = m.dispatchUploader(task());
  assert.equal(second.task.policy.id, state.selected.id);
  assert.equal(second.key(), first.key());
  await second.run();
  assert.equal(state.creates.length, 1);
  assert.equal(storage.size, 0);
  assert.equal(state.calls.filter((x) => x === "localUploadChunk").length, 3);
});
async function reselect(m, original, file) {
  const pending = m.select(original.dst, 0, original);
  const input = m.fileInput;
  input.files = [file];
  const event = new Event("change");
  Object.defineProperty(event, "target", { value: input });
  input.onchange(event);
  return pending;
}
await test("old automatic session resumes after the listing switches to a legacy policy", async () => {
  state.selected = actual("remote");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  const originalKey = first.key();
  const hint = m.resumeTasks()[0];
  assert.ok(hint);
  assert.equal(hint.task.file.lastModified, undefined, "JSON File contains no lastModified");
  assert.equal(hint.task.extLastModified, 1700000000000);
  m.setPolicy({ ...actual("local"), id: "different-current-policy" }, first.task.dst);
  const [replacement] = await reselect(m, hint.task, task().file);
  assert.equal(replacement.key(), originalKey);
  assert.equal(replacement.task.policy.id, "selected-remote");
  assert.equal(replacement.task.extOwnerId, "unit-owner");
  await replacement.run();
  assert.equal(state.creates.length, 1);
  assert.equal(state.calls.filter((name) => name === "slaveUploadChunk").length, 3);
});
await test("pinned automatic resume also works without a current listing policy", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  const hint = m.resumeTasks()[0];
  assert.equal(hint.task.file.lastModified, undefined);
  m.setPolicy(undefined, first.task.dst);
  const [replacement] = await reselect(m, hint.task, task().file);
  assert.equal(replacement.key(), first.key());
  await replacement.run();
  assert.equal(state.creates.length, 1);
});
await test("pinned resume picker bypasses today's suffix filter and the next ordinary picker restores it", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  const hint = m.resumeTasks()[0];
  m.setPolicy({ ...actual("local"), allowed_suffix: ["jpg"] }, hint.task.dst);
  assert.equal(m.fileInput.getAttribute("accept"), ".jpg");
  const resumed = reselect(m, hint.task, task().file);
  assert.equal(m.fileInput.getAttribute("accept"), null);
  assert.equal((await resumed)[0].key(), hint.key());
  const ordinary = m.select(hint.task.dst);
  assert.equal(m.fileInput.getAttribute("accept"), ".jpg");
  m.fileInput.files = [new File([new Uint8Array(8)], "unit.jpg", { lastModified: 1700000000000 })];
  const event = new Event("change");
  Object.defineProperty(event, "target", { value: m.fileInput });
  m.fileInput.onchange(event);
  assert.equal((await ordinary)[0].task.extServerAuto, undefined);
  assert.equal(state.creates.length, 1);
});
await test("pinned re-selection still refuses changed bytes identity and owner", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  m.setPolicy(actual("remote"), first.task.dst);
  await assert.rejects(reselect(m, first.task, task(true, 1700000000001).file), errors.ResumeFileMismatchError);
  await assert.rejects(
    reselect(m, first.task, new File([new Uint8Array(9)], "unit.bin", { lastModified: 1700000000000 })),
    errors.ResumeFileMismatchError,
  );
  await assert.rejects(
    reselect(m, first.task, new File([new Uint8Array(8)], "other.bin", { lastModified: 1700000000000 })),
    errors.ResumeFileMismatchError,
  );
  state.owner = "another-owner";
  await assert.rejects(reselect(m, first.task, task().file), errors.ResumeFileMismatchError);
  assert.equal(state.creates.length, 1);
  assert.equal(state.deleted.length, 0);
});
await test("known actual-policy resume uses one exact cache lookup without scanning unrelated entries", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  for (let i = 0; i < 200; i++) storage.set("unrelated-" + i, "synthetic");
  storageReads.keys = storageReads.items = 0;
  const cached = helper.getServerAutoResumeCtx(first.task, m.logger);
  assert.ok(cached);
  assert.equal(storageReads.keys, 0);
  assert.equal(storageReads.items, 1);
  const oldKey = first.key();
  storage.delete(oldKey);
  assert.equal(helper.getServerAutoResumeCtx(first.task, m.logger), null);
  assert.equal(storageReads.keys, 0);
});
await test("missing persisted mtime is never inferred from an old JSON File", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  const cached = helper.listResumeCtx(m.logger)[0];
  delete cached.extLastModified;
  helper.setResumeCtx(cached, m.logger);
  const hint = m.resumeTasks()[0];
  assert.equal(hint.task.file.lastModified, undefined);
  m.setPolicy(actual("remote"), hint.task.dst);
  await assert.rejects(reselect(m, hint.task, task().file), errors.ResumeFileMismatchError);
  m.setPolicy({ ...actual("local"), ext_server_auto: true }, hint.task.dst);
  assert.equal(m.dispatchUploader(task()).task.session, undefined);
  assert.equal(state.creates.length, 1);
});
await test("auto cache is owner and file-mtime scoped; ambiguity is not selected", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    first = m.dispatchUploader(task());
  await assert.rejects(first.run());
  state.owner = "another-owner";
  assert.equal(m.resumeTasks().length, 0);
  const foreign = m.dispatchUploader(task());
  assert.equal(foreign.task.session, undefined);
  state.owner = "unit-owner";
  assert.equal(m.dispatchUploader(task(true, 1700000000001)).task.session, undefined);
  const cached = helper.listResumeCtx(m.logger)[0];
  const otherPolicy = actual("remote");
  helper.setResumeCtx(
    { ...cached, policy: otherPolicy, session: { ...cached.session, storage_policy: otherPolicy } },
    m.logger,
  );
  assert.equal(m.dispatchUploader(task()).task.session, undefined);
});
await test("retry without cache keeps the selected policy instead of randomizing", async () => {
  state.selected = actual("upyun");
  const u = manager().dispatchUploader(task());
  await u.run();
  await u.run();
  assert.deepEqual(
    state.creates.map((x) => x.policy_id),
    ["", state.selected.id],
  );
});
await test("late prepare after cancel is deleted, never transferred", async () => {
  state.selected = actual("local");
  let resume;
  state.gate = new Promise((ok) => {
    resume = ok;
  });
  const u = manager().dispatchUploader(task());
  const running = u.run();
  await until(() => state.creates.length === 1);
  await u.cancel();
  resume();
  await assert.rejects(running, CanceledError);
  assert.equal(state.calls.length, 0);
  assert.deepEqual(state.deleted, ["synthetic-session-1"]);
});
await test("account switch before dispatch never transfers or clears foreign cache", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const m = manager(),
    u = m.dispatchUploader(task());
  await assert.rejects(u.run());
  state.owner = "another-owner";
  await u.cancel();
  assert.equal(state.deleted.length, 0);
  assert.equal(storage.size, 1);
  await assert.rejects(u.run(), /account changed/);
});
await test("account switch during prepare does not hand late credentials to a driver", async () => {
  state.selected = actual("local");
  let resume;
  state.gate = new Promise((ok) => {
    resume = ok;
  });
  const u = manager().dispatchUploader(task()),
    running = u.run();
  await until(() => state.creates.length === 1);
  state.owner = "another-owner";
  resume();
  await assert.rejects(running, /account changed/);
  assert.equal(state.calls.length, 0);
  assert.equal(storage.size, 0);
});
await test("cancel reaches the selected driver's token and removes its real cache key", async () => {
  state.selected = actual("remote");
  let resume;
  state.transferGate = new Promise((ok) => {
    resume = ok;
  });
  const u = manager().dispatchUploader(task()),
    running = u.run();
  await until(() => state.calls.includes("slaveUploadChunk"));
  assert.equal(storage.size, 1);
  const rejection = assert.rejects(running, CanceledError),
    canceling = u.cancel();
  resume();
  await Promise.all([rejection, canceling]);
  assert.equal(storage.size, 0);
  assert.deepEqual(state.deleted, ["synthetic-session-1"]);
});
await test("an invalid server placeholder is refused before any transfer", async () => {
  state.selected = { ...actual("local"), ext_server_auto: true };
  const u = manager().dispatchUploader(task());
  await u.start();
  await until(() => u.status === Status.error && state.deleted.length === 1);
  assert.equal(state.calls.length, 0);
  assert.equal(storage.size, 0);
});
await test("delayed cancellation captures the old session, not a replacement", async () => {
  state.selected = actual("local");
  const u = manager().dispatchUploader(task(false));
  u.task.session = { session_id: "old-session", uri: "cloudreve://my/old" };
  const pending = u.cancelUploadSession();
  u.task.session = { session_id: "replacement-session", uri: "cloudreve://my/new" };
  await pending;
  assert.deepEqual(state.deleted, ["old-session"]);
});
const direct = () => {
  const value = task(false);
  return { ...value, size: 12, file: new File([new Uint8Array(12)], value.file.name, { lastModified: value.file.lastModified }) };
};
await test("direct classifier keeps cancellation/auth/definite responses and other routes separate", async () => {
  const { unconfirmedLocalUpload } = modules.get(resolve(here, "uploader/direct-local-recovery.ts")).namespace;
  const url = "/file/upload/synthetic-session/1";
  const reply = status => Object.assign(networkError("post", url), { response: { status } });
  assert.equal(unconfirmedLocalUpload(networkError("post", url), "post", url), true);
  assert.equal(unconfirmedLocalUpload(new UnconfirmedApiResponse(), "post", url), true);
  for (const status of [502, 503, 504]) assert.equal(unconfirmedLocalUpload(reply(status), "post", url), true);
  for (const reason of [reply(401), reply(403), reply(413), reply(409), new CanceledError(), new errors.UploaderError("definite"),
    networkError("post", "/session/token"), networkError("put", "/file/upload")]) {
    assert.equal(unconfirmedLocalUpload(reason, "post", url), false);
  }
});
await test("direct local transport failure rolls 100% XHR progress back to ACK, waits offline, and retries same session", async () => {
  state.selected = actual("local");
  state.transportChunk = 1;
  const u = manager().dispatchUploader(direct());
  await u.start();
  await until(() => u.status === Status.error);
  assert.equal(u.error.disposition, "resume");
  assert.deepEqual(Array.from(u.task.chunkProgress, part => part.loaded), [4, 0, 0]);
  const saved = JSON.parse(storage.get(u.key()));
  assert.deepEqual(saved.chunkProgress.map(part => part.loaded), [4, 0, 0]);
  assert.equal(saved.directLocalResume.sameFileOnly, true);
  const fresh = manager();
  assert.equal(fresh.resumeTasks()[0].error.disposition, "check-destination");
  await assert.rejects(reselect(fresh, fresh.resumeTasks()[0].task, direct().file), errors.ResumeFileMismatchError);
  assert.equal(state.deleted.length, 0);
  assert.equal(state.creates.length, 1);
  context.navigator.onLine = false;
  u.retry();
  assert.equal(u.status, Status.error);
  assert.equal(state.directChunks.length, 2);
  context.navigator.onLine = true;
  u.retry();
  u.retry();
  await until(() => u.status === Status.finished);
  assert.deepEqual(state.directChunks.map(row => row[1]), [0, 1, 1, 2]);
  assert.ok(state.directChunks.every(row => row[0] === "synthetic-session-1"));
  assert.equal(state.calls.filter(name => name === "ownsPendingLocalUpload").length, 1);
  assert.equal(state.creates.length, 1); assert.equal(state.deleted.length, 0); assert.equal(storage.size, 0);
});
await test("ordinary direct local reselect keeps original owner, file metadata and policy; a missing placeholder is never retried", async () => {
  state.selected = actual("local");
  state.failChunk = 2;
  const first = manager().dispatchUploader(direct());
  await first.start(); await until(() => first.status === Status.error);
  const m = manager(), hint = m.resumeTasks()[0];
  assert.equal(hint.status, Status.resumable);
  await assert.rejects(reselect(m, hint.task, new File([new Uint8Array(12)], "unit.bin", {lastModified: 1})), errors.ResumeFileMismatchError);
  state.owner = "another-owner";
  assert.equal(m.resumeTasks().length, 0);
  state.owner = "unit-owner";
  m.setPolicy(actual("remote"), hint.task.dst);
  const [replacement] = await reselect(m, hint.task, direct().file);
  assert.equal(replacement.key(), first.key());
  state.placeholderOwned = false;
  await replacement.start(); await until(() => replacement.status === Status.error);
  assert.equal(replacement.error.disposition, "check-destination");
  replacement.retry();
  assert.equal(state.creates.length, 1);
  assert.equal(state.directChunks.length, 1);
  assert.equal(state.deleted.length, 0);
});
await test("unconfirmed final or first POST and unknown creation never recreate, replay or cancel server state", async () => {
  for (const failing of ["final", "first", "create"]) {
    reset();
    state.selected = actual("local");
    state.transportCreate = failing === "create";
    state.transportChunk = failing === "final" ? 2 : failing === "first" ? 0 : -1;
    const m = manager(), u = m.dispatchUploader(direct());
    await u.start(); await until(() => u.status === Status.error);
    assert.equal(u.error.disposition, "check-destination");
    u.retry();
    if (failing !== "create") {
      const hint = m.resumeTasks()[0];
      assert.equal(hint?.error?.disposition, "check-destination");
      hint.retry();
    }
    await u.cancel();
    assert.equal(state.creates.length, 1); assert.equal(state.deleted.length, 0);
    assert.equal(state.directChunks.length, failing === "final" ? 3 : failing === "first" ? 1 : 0);
  }
});
console.log(
  JSON.stringify({
    scope: "mocked uploader unit tests, not cloud or browser E2E",
    passed: passed.length,
    tests: passed,
  }),
);
