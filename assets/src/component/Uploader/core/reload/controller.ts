import { ApiPrefix, getAccessToken } from "../../../../api/request.ts";
import { store as appStore } from "../../../../redux/store.ts";
import { refreshFileList, updateUserCapacity } from "../../../../redux/thunks/filemanager.ts";
import SessionManager, { type Session } from "../../../../session";
import CrUri from "../../../../util/uri.ts";
import { createReloadUploadModel } from "./controller-model.ts";
import { createReloadUploadStore, type ReloadStoreContext } from "./reload-store.ts";
import { createReloadUploadTransport, type ReloadUploadWireRequest } from "./transport.ts";
import type { ReloadUploadTaskView } from "./ui-contract.ts";

const capabilityPath = "/file/upload-reload/capability";
const own = (id: unknown): id is string => typeof id === "string" && /^[A-Za-z0-9]{1,128}$/u.exec(id)?.[0] === id;
let session: Session | null = null;
let account: AbortController | undefined;
let suspended = false;

function activeSession() {
  const found = SessionManager.currentLoginOrNull();
  return found && !found.signedOut && own(found.user?.id) && !found.user.anonymous ? found : null;
}

function getContext(): ReloadStoreContext | null {
  if (suspended || !session || !account || account.signal.aborted || activeSession() !== session) return null;
  return { ownerId: session.user.id, nowUnix: Math.trunc(Date.now() / 1000), accountSignal: account.signal };
}

function stillActive(scope: ReloadStoreContext) {
  const active = getContext();
  return active?.ownerId === scope.ownerId && active.accountSignal === scope.accountSignal;
}

const denied = () => new Error("Negotiated upload request not confirmed");

function wireAllowed(path: string, method: "GET" | ReloadUploadWireRequest["method"]): boolean {
  if (method === "GET") return /^\/file\/upload-reload\/capability(?:\?policy_id=[A-Za-z0-9]{1,128})?$/u.exec(path)?.[0] === path;
  if (method === "PUT") return path === "/file/upload-reload";
  const candidate = /^\/file\/upload-reload\/[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}(?:\/(?:chunk\/[0-9]{1,16}|reopen))?$/u.exec(path);
  if (candidate?.[0] !== path) return false;
  return method === "DELETE" ? path.split("/").length === 4 : path.split("/").length >= 5;
}

async function fetchWire(path: string, method: "GET" | ReloadUploadWireRequest["method"], scope: ReloadStoreContext,
  headers?: Readonly<Record<string, string>>, data?: ReloadUploadWireRequest["data"]): Promise<unknown> {
  if (!wireAllowed(path, method) || !stillActive(scope)) throw denied();
  // Use Cloudreve's selected-account auth helper; a switch while the helper
  // completes cannot accidentally send the new account a write for old state.
  const token = await appStore.dispatch(getAccessToken());
  if (!token || !stillActive(scope)) throw denied();
  const isBlob = data instanceof Blob;
  const response = await fetch(ApiPrefix + path, {
    method, headers: { ...headers, Authorization: token, Accept: "application/json" },
    body: data === undefined ? undefined : isBlob ? data : JSON.stringify(data),
    mode: "same-origin", credentials: "same-origin", cache: "no-store", redirect: "error", referrerPolicy: "same-origin",
    signal: scope.accountSignal,
  });
  if (response.status !== 200 || !stillActive(scope) || !response.body ||
    response.headers.get("Content-Type")?.split(";", 1)[0] !== "application/json") {
    try { await response.body?.cancel(); } catch { /* response already ended */ }
    throw denied();
  }
  // ACKs are small; bound the amount of untrusted response read into memory.
  const reader = response.body.getReader(), decoder = new TextDecoder("utf-8", { fatal: true });
  let received = 0, text = "";
  try {
    for (;;) {
      const part = await reader.read();
      if (!stillActive(scope)) throw denied();
      if (part.done) break;
      received += part.value.byteLength;
      if (received > 8192) throw denied();
      text += decoder.decode(part.value, { stream: true });
    }
    return JSON.parse(text + decoder.decode());
  } catch (error) {
    try { await reader.cancel(); } catch { /* preserve the original result */ }
    throw error;
  } finally { reader.releaseLock(); }
}

const records = createReloadUploadStore({ getContext });
const transport = createReloadUploadTransport((request, scope) => fetchWire(request.path, request.method, scope, request.headers, request.data), getContext);

export const uploadReloadController = createReloadUploadModel({ getContext, store: records, transport,
  async capability(policyId) {
    const scope = getContext();
    if (!scope || (policyId !== undefined && !own(policyId))) return { available: false };
    try {
      const result = await fetchWire(capabilityPath + (policyId ? `?policy_id=${policyId}` : ""), "GET", scope) as
        { code?: unknown; data?: { schema?: unknown; chunkBytes?: unknown } };
      if (!Object.is(result?.code, 0) || result.data?.schema !== "ext-upload-reload-capability/v2") return { available: false };
      if (!policyId) return { available: Object.keys(result.data).length === 1 };
      const chunkBytes = result.data.chunkBytes;
      if (Object.keys(result.data).length !== 2 || typeof chunkBytes !== "number" || !Number.isSafeInteger(chunkBytes) || chunkBytes <= 0) {
        return { available: false };
      }
      return { available: true, chunkBytes };
    } catch { return { available: false }; }
  },
});

function pickLocalSession() {
  account?.abort();
  session = activeSession();
  account = session ? new AbortController() : undefined;
  suspended = false;
  uploadReloadController.invalidate();
}
pickLocalSession();
SessionManager.subscribeReloadIdentity(pickLocalSession);

let renderedCompletion: ReloadUploadTaskView | null = null;
uploadReloadController.subscribe(() => {
  const task = uploadReloadController.getSnapshot().task, scope = getContext();
  if (!task || !scope || task === renderedCompletion || !["saved", "complete", "canceled"].includes(task.phase)) return;
  renderedCompletion = task;
  queueMicrotask(() => {
    if (!stillActive(scope)) return;
    try {
      const current = appStore.getState().fileManager[0]?.path;
      if (current) {
        const folder = new CrUri(current), parent = new CrUri(task.uri).parent();
        if (folder.fs() === parent.fs() && (folder.id() || scope.ownerId) === (parent.id() || scope.ownerId) &&
          folder.elements().join("/") === parent.elements().join("/") && !folder.is_search()) void appStore.dispatch(refreshFileList(0));
      }
      void appStore.dispatch(updateUserCapacity(0));
    } catch { /* the confirmed upload should not fail if its list was closed */ }
  });
});

// The legacy app still owns account switching and persistence. For this
// extra write path, invalidate the local epoch if a different login/switch
// is observed from another tab; don't synthesize a new auth context here.
window.addEventListener("storage", event => {
  if (event.storageArea !== window.localStorage || (event.key !== "cloudreve_session" && event.key !== null) || !session || suspended) return;
  try {
    const changed = JSON.parse(event.newValue ?? "null");
    const role = changed?.sessions?.[session.user.id];
    if (changed?.current === session.user.id && role && !role.signedOut && role.reloadUploadLoginEpoch === session.reloadUploadLoginEpoch) return;
  } catch { /* deny on corrupt state or foreign identity */ }
  suspended = true;
  account?.abort();
  uploadReloadController.invalidate();
});
