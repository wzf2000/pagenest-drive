// Exact source modules/handlers with mocked React, Redux and HTTP. No browser
// or server is started; these tests do not prove real authorization.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import vm from "node:vm";
const require = createRequire(import.meta.url),
  ts = require("typescript");
const source = (file) => readFileSync(new URL(file, import.meta.url), "utf8");
const compile = (file, mocks = {}, extra = {}) => {
  const output = ts.transpileModule(source(file), {
    fileName: file,
    compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  }).outputText;
  const exported = {};
  vm.runInNewContext(output, {
    exports: exported,
    require: (name) => {
      if (!(name in mocks)) throw Error("Unexpected module " + name);
      return mocks[name];
    },
    AbortController,
    setTimeout,
    clearTimeout,
    ...extra,
  });
  return exported;
};
const json = (value) => JSON.parse(JSON.stringify(value));
const cases = [];
const test = async (name, fn) => {
  await fn();
  cases.push(name);
};
const tick = () => new Promise((ok) => setImmediate(ok));
const defer = () => {
  let resolve, reject;
  const promise = new Promise((a, b) => {
    resolve = a;
    reject = b;
  });
  return { promise, resolve, reject };
};
const state = compile("./restrictedShareState.ts");
await test("resource-bound draft is retained only for the exact actor/file/path/share tuple", () => {
  const key = state.restrictedShareResourceKey("owner", "fileA", "cloudreve://my/A", "shareA");
  const value = { enabled: true, user_ids: ["allowed"] },
    draft = { key, value };
  assert.equal(state.restrictedShareDraftForResource(draft, key), value);
  for (const args of [
    ["other", "fileA", "cloudreve://my/A", "shareA"],
    ["owner", "fileB", "cloudreve://my/A", "shareA"],
    ["owner", "fileA", "cloudreve://my/B", "shareA"],
    ["owner", "fileA", "cloudreve://my/A", "shareB"],
  ])
    assert.equal(state.restrictedShareDraftForResource(draft, state.restrictedShareResourceKey(...args)), undefined);
});
await test("open remaining true cannot carry ACL from a prior resource or an old completion closure", () => {
  const oldKey = state.restrictedShareResourceKey("owner", "fileA", "/A", "A");
  const currentKey = state.restrictedShareResourceKey("owner", "fileB", "/B", "B");
  const lateOldCompletion = { key: oldKey, value: { enabled: false, user_ids: [] } };
  assert.equal(state.restrictedShareDraftForResource(lateOldCompletion, currentKey), undefined);
  assert.equal(
    JSON.stringify({ ext_access: state.restrictedShareDraftForResource(lateOldCompletion, currentKey) }),
    "{}",
  );
});

function componentHarness() {
  const slots = [],
    pending = [],
    calls = [],
    changes = [];
  let cursor = 0,
    actor = "owner",
    props,
    tree;
  const get = (initial) => {
    const i = cursor++;
    if (!(i in slots)) slots[i] = typeof initial === "function" ? initial() : initial;
    return [
      slots[i],
      (value) => {
        slots[i] = typeof value === "function" ? value(slots[i]) : value;
      },
    ];
  };
  const react = {
    useState: get,
    useRef: (initial) => {
      const [value] = get({ current: initial });
      return value;
    },
    useEffect: (effect, deps) => {
      const i = cursor++,
        previous = slots[i];
      if (!previous || deps.some((value, n) => !Object.is(value, previous.deps[n]))) {
        slots[i] = { deps, cleanup: previous?.cleanup };
        pending.push(() => {
          slots[i].cleanup?.();
          slots[i].cleanup = effect();
        });
      }
    },
  };
  const element = (type, elementProps) => {
    if (elementProps?.inputRef)
      elementProps.inputRef.current = { checkValidity: () => true, reportValidity: () => true };
    return { type, props: elementProps };
  };
  const infoResponses = [],
    recipientResponses = [];
  const dispatch = (action) => {
    calls.push(action);
    const queue = action.kind === "info" ? infoResponses : recipientResponses;
    if (!queue.length) throw Error("Unexpected dispatched read");
    return queue.shift().promise;
  };
  const Component = compile("./RestrictedShareAccess.tsx", {
    react,
    "react/jsx-runtime": { jsx: element, jsxs: element },
    "@mui/material": Object.fromEntries(
      ["Alert", "Box", "Button", "Chip", "FormControlLabel", "Stack", "Switch"].map((name) => [name, name]),
    ),
    "react-i18next": {
      useTranslation: () => ({ t: (_key, options) => options.defaultValue, i18n: { language: "en" } }),
    },
    "../../../../api/api": { getShareInfo: (...args) => ({ kind: "info", args }) },
    "../../../../api/extShare": {
      getExtShareCapabilities: async () => ({ restricted_shares: true }),
      findExtShareRecipient: (request) => ({ kind: "recipient", request }),
    },
    "../../../../redux/hooks": { useAppDispatch: () => dispatch },
    "../../../../session": { default: { currentLoginOrNull: () => (actor ? { user: { id: actor } } : null) } },
    "../../../Common/StyledComponents": { DenseFilledTextField: "Email" },
    "../../../Admin/Settings/Settings": { NoMarginHelperText: "Help" },
  }).default;
  const render = (next) => {
    props = next ?? props;
    cursor = 0;
    tree = Component(props);
    for (const task of pending.splice(0)) task();
    return tree;
  };
  const elements = (type) => {
    const out = [];
    const visit = (value) => {
      if (!value || typeof value !== "object") return;
      if (Array.isArray(value)) {
        for (const item of value) visit(item);
        return;
      }
      if (value.type === type) out.push(value);
      visit(value.props?.children);
      visit(value.props?.control);
    };
    visit(tree);
    return out;
  };
  return {
    render,
    elements,
    calls,
    changes,
    infoResponses,
    recipientResponses,
    setActor: (value) => {
      actor = value;
    },
    props: (extra) => ({
      open: true,
      uri: "cloudreve://my/A",
      onChange: (value) => changes.push(json(value)),
      ...extra,
    }),
  };
}
await test("owner_extended precise info reads settings without marking access dirty", async () => {
  const h = componentHarness(),
    response = defer();
  h.infoResponses.push(response);
  h.render(h.props({ editingId: "shareA", password: "fixture-password" }));
  await tick();
  assert.deepEqual(json(h.calls[0]), { kind: "info", args: ["shareA", "fixture-password", false, true] });
  response.resolve({ id: "shareA", owner: { id: "owner" }, ext_access: { enabled: true, user_ids: ["allowed"] } });
  await tick();
  h.render();
  assert.equal(h.elements("Switch")[0].props.checked, true);
  assert.deepEqual(h.changes, []);
});
await test("open-stable resource switch drops the old asynchronous owner info response", async () => {
  const h = componentHarness(),
    old = defer(),
    fresh = defer();
  h.infoResponses.push(old, fresh);
  h.render(h.props({ editingId: "shareA" }));
  await tick();
  h.render(h.props({ uri: "cloudreve://my/B", editingId: "shareB" }));
  await tick();
  old.resolve({ id: "shareA", owner: { id: "owner" }, ext_access: { enabled: true, user_ids: ["old-private-id"] } });
  await tick();
  h.render();
  assert.equal(h.elements("Switch").length, 0);
  assert.deepEqual(h.changes, []);
  fresh.resolve({ id: "shareB", owner: { id: "owner" }, ext_access: { enabled: true, user_ids: [] } });
  await tick();
  h.render();
  assert.equal(h.elements("Switch")[0].props.checked, true);
  assert.equal(h.elements("Chip").length, 0);
});
await test("owner info failure or non-owner response never guesses that restrictions are public", async () => {
  for (const fail of [false, true]) {
    const h = componentHarness(),
      d = defer();
    h.infoResponses.push(d);
    h.render(h.props({ editingId: "A" }));
    await tick();
    if (fail) d.reject(Error("synthetic error"));
    else d.resolve({ id: "A", owner: { id: "other" } });
    await tick();
    h.render();
    assert.equal(h.elements("Switch").length, 0);
    assert.deepEqual(h.changes, []);
  }
});
await test("explicit disable clears IDs; enabling empty stays enabled and owner-only", async () => {
  const h = componentHarness();
  h.render(h.props({ draft: { enabled: true, user_ids: ["allowed"] } }));
  await tick();
  h.render();
  h.elements("Switch")[0].props.onChange({}, false);
  assert.deepEqual(h.changes.pop(), { enabled: false, user_ids: [] });
  h.render(h.props({ draft: { enabled: false, user_ids: [] } }));
  h.elements("Switch")[0].props.onChange({}, true);
  assert.deepEqual(h.changes.pop(), { enabled: true, user_ids: [] });
});
await test("recipient lookup is explicit exact email, and late result cannot modify another open resource", async () => {
  const h = componentHarness(),
    response = defer();
  h.recipientResponses.push(response);
  h.render(h.props({ draft: { enabled: true, user_ids: [] } }));
  await tick();
  h.render();
  h.elements("Email")[0].props.onChange({ target: { value: " allowed@example.test " } });
  h.render();
  assert.equal(h.calls.length, 0);
  const button = h.elements("Button").find((x) => x.props.children === "Add");
  button.props.onClick();
  await tick();
  assert.deepEqual(json(h.calls[0]), {
    kind: "recipient",
    request: { uri: "cloudreve://my/A", email: "allowed@example.test" },
  });
  h.render(h.props({ uri: "cloudreve://my/B", draft: { enabled: true, user_ids: [] } }));
  response.resolve({ id: "allowed", nickname: "Allowed" });
  await tick();
  h.render();
  assert.deepEqual(h.changes, []);
});
await test("the 32-recipient limit prevents another lookup", async () => {
  const h = componentHarness();
  h.render(h.props({ draft: { enabled: true, user_ids: Array.from({ length: 32 }, (_, i) => "id" + i) } }));
  await tick();
  h.render();
  assert.equal(h.elements("Email")[0].props.disabled, true);
  assert.equal(h.elements("Button").find((x) => x.props.children === "Add").props.disabled, true);
  assert.equal(h.calls.length, 0);
});

const apiFile = "../../../../api/extShare.ts";
await test("new authenticated APIs override the v4 base URL without changing request bodies", async () => {
  const sent = [],
    api = compile(
      apiFile,
      {
        "./request": {
          defaultOpts: { noCredential: false },
          send: (...args) => {
            sent.push(args);
            return args;
          },
        },
      },
      { fetch: async () => ({ ok: true, json: async () => ({}) }) },
    );
  await api.findExtShareRecipient({ uri: "cloudreve://my/A", email: "a@example.test" })((action) => action);
  await api.saveExtShareShortcut({ uri: "cloudreve://share/id/pwd" })((action) => action);
  assert.equal(sent[0][0], "/api/ext/v1/share/recipient");
  assert.equal(sent[1][0], "/api/ext/v1/share/shortcut");
  assert.equal(sent[0][1].baseURL, "");
  assert.equal(sent[1][1].baseURL, "");
  assert.equal(sent[0][1].method, "POST");
  assert.equal(sent[0][2].noCredential, false);
  assert.equal(sent[1][1].data.uri, "cloudreve://share/id/pwd");
});
await test("capabilities require literal true and unknown servers fail closed", async () => {
  for (const advertised of [
    undefined,
    { restricted_shares: "true", saved_share_shortcuts: 1 },
    { restricted_shares: true, saved_share_shortcuts: true },
  ]) {
    let reads = 0;
    const api = compile(
      apiFile,
      { "./request": {} },
      {
        fetch: async (url, options) => {
          reads++;
          assert.equal(url, "/api/ext/v1/build");
          assert.equal(options.redirect, "error");
          return { ok: true, json: async () => ({ capabilities: advertised }) };
        },
      },
    );
    const first = await api.getExtShareCapabilities(),
      second = await api.getExtShareCapabilities();
    assert.equal(first.restricted_shares, advertised?.restricted_shares === true);
    assert.equal(first.saved_share_shortcuts, advertised?.saved_share_shortcuts === true);
    assert.equal(reads, 1);
    assert.deepEqual(json(first), json(second));
  }
});
console.log(
  JSON.stringify({
    schema: "ext-restricted-share-frontend-unit/v1",
    passed: cases.length,
    failed: 0,
    cases,
    scope: "exact source hooks/Redux/HTTP mocked, not React DOM/browser/server authorization",
  }),
);
