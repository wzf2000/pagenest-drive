// Executes the exact two source thunks with mocked API/Redux effects. No HTTP,
// browser, production credentials or data mutation is involved.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import vm from "node:vm";

const require = createRequire(import.meta.url);
const ts = require("typescript");
const browserPath = require("path-browserify");
const sourceUrl = new URL("./file.ts", import.meta.url);
const source = ts.createSourceFile(sourceUrl.pathname, readFileSync(sourceUrl, "utf8"), ts.ScriptTarget.Latest, true);
const names = ["createShareShortcut", "refreshSingleFileSymbolicLinks"];
const selected = names.map((name) =>
  source.statements.find((node) => ts.isFunctionDeclaration(node) && node.name?.text === name)?.getText(source),
);
assert.ok(selected.every(Boolean), "The real source thunk functions must exist");
const uriUrl = new URL("../../util/uri.ts", import.meta.url);
const uriSource = ts.createSourceFile(uriUrl.pathname, readFileSync(uriUrl, "utf8"), ts.ScriptTarget.Latest, true);
const uriWithoutImports = uriSource.statements
  .filter((node) => !ts.isImportDeclaration(node))
  .map((node) => node.getText(uriSource))
  .join("\n");
const compile = (code) =>
  ts.transpileModule(code, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS } })
    .outputText;
const FileType = { file: 0, folder: 1 };
const Metadata = { share_redirect: "sys:shared_redirect", share_owner: "sys:shared_owner" };
const marker = "sys:ext_share_shortcut";
let actor = "reader";
let state;
let latestFiles = [];
let saveFailure = false;
const effects = [];
const notifications = [];
const SessionManager = { currentLoginOrNull: () => (actor ? { user: { id: actor } } : null) };
const uriExports = {};
vm.runInNewContext(compile(uriWithoutImports), {
  exports: uriExports,
  URL,
  path: browserPath,
  FileType,
  Metadata,
  SessionManager,
});
const token = (operation, data) => ({ operation, data });
const context = {
  exports: {},
  SessionManager,
  FileType,
  Metadata,
  CrUri: uriExports.default,
  Filesystem: uriExports.Filesystem,
  EXT_SHARE_SHORTCUT_METADATA: marker,
  defaultPath: "cloudreve://my",
  PathSelectionVariantOptions: { shortcut: "shortcut" },
  FileManagerIndex: { main: 0 },
  i18next: { language: "en-US", t: (key, options) => options?.defaultValue ?? key },
  enqueueSnackbar: (entry) => notifications.push(entry),
  ViewDstAction: (dst) => ({ view: dst }),
  selectPath: (variant, initial) => token("select", { variant, initial }),
  queueLoadShareInfo: (uri) => token("share", { uri: uri.toString() }),
  sendCreateFile: (request) => token("legacy-create", request),
  saveExtShareShortcut: (request) => token("save", request),
  getFileLinkedUri: (file) => file.metadata?.[Metadata.share_redirect] ?? file.path,
  getFileList: (request, skipSnackbar) => token("list", { request, skipSnackbar }),
  patchFileMetadata: (index, files, patches) => token("patch", { index, files, patches }),
};
vm.runInNewContext(compile(selected.join("\n")), context);
const functions = context.exports;
const dispatch = async (effect) => {
  effects.push(effect);
  switch (effect.operation) {
    case "save":
      if (saveFailure) throw Error("synthetic refusal");
      return {
        id: "own-shortcut",
        path: "cloudreve://my/saved",
        shared_path: "cloudreve://shared_with_me/own-shortcut",
        name: "saved",
        type: "folder",
        created: true,
      };
    case "select":
      return "cloudreve://my/target";
    case "share":
      return { name: "shared-file.txt", owner: { id: "owner" }, source_type: 0 };
    case "list":
      return { files: latestFiles };
    default:
      return undefined;
  }
};
const currentFile = (metadata = {}) => ({
  type: 0,
  path: "cloudreve://my/shortcut",
  metadata: { [Metadata.share_redirect]: "cloudreve://link@share/old.txt", ...metadata },
});
const reset = ({
  base = "cloudreve://link:temporary-password@share",
  single = true,
  files = [{ path: "cloudreve://link:temporary-password@share/old.txt" }],
} = {}) => {
  effects.length = 0;
  notifications.length = 0;
  actor = "reader";
  saveFailure = false;
  latestFiles = [];
  state = { fileManager: { 0: { path_root: base, list: { single_file_view: single, files } } } };
};
const create = (supported) => functions.createShareShortcut(0, supported)(dispatch, () => state);
const refresh = (file) => functions.refreshSingleFileSymbolicLinks(file)(dispatch, () => state);
const tests = [];
const test = async (name, body) => {
  await body();
  tests.push(name);
};

await test("new saved folder does not require single-file view or a destination picker", async () => {
  reset({ single: false, files: [{ path: "a" }, { path: "b" }] });
  await create(true);
  assert.deepEqual(
    effects.map((entry) => entry.operation),
    ["save"],
  );
  assert.equal(effects[0].data.uri, "cloudreve://link:temporary-password@share");
  assert.equal(notifications[0].action.view, "cloudreve://shared_with_me/own-shortcut");
  assert.match(notifications[0].message, /passwords are not stored/);
  assert.ok(!notifications[0].message.includes("temporary-password"));
});
await test("new saved single file sends only its share root and not the latest filename", async () => {
  reset({ base: "cloudreve://link:temporary-password@share/sub/folder" });
  await create(true);
  assert.equal(effects[0].data.uri, "cloudreve://link:temporary-password@share");
  assert.equal(Object.keys(effects[0].data).join(","), "uri");
});
await test("legacy default still uses the original destination selector and metadata create", async () => {
  reset();
  await create(undefined);
  assert.deepEqual(
    effects.map((entry) => entry.operation),
    ["select", "share", "legacy-create"],
  );
  const request = effects[2].data;
  assert.equal(request.uri, "cloudreve://my/target/shared-file.txt");
  assert.equal(request.metadata[Metadata.share_redirect], "cloudreve://link:temporary-password@share/old.txt");
  assert.equal(request.metadata[Metadata.share_owner], "owner");
});
await test("legacy folder behavior remains a no-op rather than claiming saved-folder support", async () => {
  reset({ single: false });
  await create(false);
  assert.equal(effects.length, 0);
});
await test("a rejected capability request falls back to the legacy path", async () => {
  reset();
  await create(Promise.reject(Error("synthetic unknown capability")));
  assert.equal(effects[0].operation, "select");
});
await test("the clicked share is captured before delayed capability completion and navigation", async () => {
  reset();
  let resolveCapability;
  const supported = new Promise((ok) => {
    resolveCapability = ok;
  });
  const pending = create(supported);
  state = {
    fileManager: { 0: { path_root: "cloudreve://different@share", list: { files: [], single_file_view: false } } },
  };
  resolveCapability(true);
  await pending;
  assert.equal(effects[0].data.uri, "cloudreve://link:temporary-password@share");
});
await test("an account switch during capability completion cannot save into the next account", async () => {
  reset();
  let resolveCapability;
  const supported = new Promise((ok) => {
    resolveCapability = ok;
  });
  const pending = create(supported);
  actor = "other-reader";
  resolveCapability(true);
  await pending;
  assert.equal(effects.length, 0);
});
await test("an account switch also blocks an asynchronous unknown-capability legacy fallback", async () => {
  reset();
  let resolveCapability;
  const supported = new Promise((ok) => {
    resolveCapability = ok;
  });
  const pending = create(supported);
  actor = "other-reader";
  resolveCapability(false);
  await pending;
  assert.equal(effects.length, 0);
});
await test("saved shortcuts cannot be requested from a non-share filesystem", async () => {
  reset({ base: "cloudreve://my/private" });
  await create(true);
  assert.equal(effects.length, 0);
});
await test("anonymous state cannot invoke saved-shortcut API", async () => {
  reset();
  actor = "";
  await create(true);
  assert.equal(effects.length, 0);
});
await test("a failed saved-shortcut request does not display a success notification", async () => {
  reset();
  saveFailure = true;
  await assert.rejects(create(true), /synthetic refusal/);
  assert.equal(notifications.length, 0);
});
await test("marked saved single-file links resolve fresh data without patching protected metadata", async () => {
  reset();
  const file = currentFile({ [marker]: "1" });
  latestFiles = [{ type: 0, path: "cloudreve://link@share/renamed.txt" }];
  const result = await refresh(file);
  assert.equal(result, latestFiles[0]);
  assert.deepEqual(
    effects.map((entry) => entry.operation),
    ["list"],
  );
  assert.equal(effects[0].data.request.uri, "cloudreve://link@share");
});
await test("unmarked legacy links keep their rename-metadata refresh behavior", async () => {
  reset();
  const file = currentFile();
  latestFiles = [{ type: 0, path: "cloudreve://link@share/renamed.txt" }];
  await refresh(file);
  assert.deepEqual(
    effects.map((entry) => entry.operation),
    ["list", "patch"],
  );
  assert.equal(effects[1].data.patches[0].value, latestFiles[0].path);
});
await test("a folder is not passed through the single-file refresh path", async () => {
  reset();
  const file = { ...currentFile({ [marker]: "1" }), type: 1 };
  assert.equal(await refresh(file), file);
  assert.equal(effects.length, 0);
});
await test("missing current shared file never causes a metadata write", async () => {
  reset();
  const file = currentFile({ [marker]: "1" });
  latestFiles = [];
  assert.equal(await refresh(file), file);
  assert.deepEqual(
    effects.map((entry) => entry.operation),
    ["list"],
  );
});
console.log(
  JSON.stringify({
    scope: "AST-extracted source thunk logic and real CrUri with mocked API/Redux; not browser or server authorization",
    passed: tests.length,
    failed: 0,
    cases: tests,
  }),
);
