import { fingerprintReloadContent } from "./content-fingerprint.ts";
import { hashReloadUploadTarget } from "./negotiate.ts";
import { matchReloadUploadContent, type ReloadUploadRecordV2 } from "./record.ts";
import { type ReloadUploadAckExpectation, type ReloadUploadAcknowledgmentV2 } from "./reload-ack.ts";
import { type ReloadStoreContext, type ReloadUploadStore } from "./reload-store.ts";
import { type createReloadUploadTransport } from "./transport.ts";
import type { ReloadUploadController, ReloadUploadSnapshot, ReloadUploadTaskView } from "./ui-contract.ts";

export interface ReloadUploadModelOptions {
  getContext(): ReloadStoreContext | null;
  /** Undefined policy checks feature availability only; a selected policy must return positive geometry. */
  capability(policyId?: string): Promise<{ available: boolean; chunkBytes?: number }>;
  store: ReloadUploadStore;
  transport: ReturnType<typeof createReloadUploadTransport>;
}

type Failure = NonNullable<ReloadUploadTaskView["error"]>;
type Start = Parameters<ReloadUploadController["start"]>[0];
type Placeholder = Parameters<ReloadUploadController["checkPlaceholder"]>[0];
type Job = {
  scope: ReloadStoreContext;
  file: File;
  label?: string;
  uri: string;
  frontier?: ReloadUploadAckExpectation;
  previous: ReloadUploadRecordV2 | null;
  last?: ReloadUploadAcknowledgmentV2;
  want: "write" | "save" | "cancel";
};

const isUuidV8 = (id: string) => typeof id === "string" && id.length === 36 &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u.test(id);
const isOwnedFolder = (uri: string, owner: string) => typeof uri === "string" &&
  (uri === "cloudreve://my" || uri.startsWith("cloudreve://my/") ||
    uri === `cloudreve://${owner}@my` || uri.startsWith(`cloudreve://${owner}@my/`)) && !/[?#\\]/u.test(uri);

export function createReloadUploadModel({ getContext, capability, store, transport }: ReloadUploadModelOptions):
  ReloadUploadController & { invalidate(): void } {
  let snapshot: ReloadUploadSnapshot = Object.freeze({ enabled: false, task: null });
  const listeners = new Set<() => void>();
  let job: Job | undefined;
  let checked: { scope: AbortSignal; time: number; available: boolean } | undefined;
  let probeSerial = 0;

  const set = (next: ReloadUploadSnapshot) => {
    snapshot = Object.freeze(next);
    for (const listener of listeners) listener();
  };
  const same = (context: ReloadStoreContext) => {
    const active = getContext();
    return active?.ownerId === context.ownerId && active.accountSignal === context.accountSignal && !context.accountSignal.aborted;
  };
  const live = (current: Job) => job === current && same(current.scope);
  const phase = () => snapshot.task?.phase;
  function show(current: Job, state: ReloadUploadTaskView["phase"], error?: Failure, done?: number) {
    if (!live(current)) return;
    const task: ReloadUploadTaskView = Object.freeze({ phase: state, name: current.label ?? current.file.name, uri: current.uri,
      totalBytes: current.file.size, acknowledgedBytes: done ?? current.frontier?.precedingAcknowledgedBytes ?? 0,
      ...(error ? { error } : {}) });
    set({ enabled: snapshot.enabled, task });
  }
  function end(current: Job, state: "complete" | "canceled" | "error", error?: Failure) {
    if (!live(current)) return;
    show(current, state, error, state === "complete" ? current.file.size : undefined);
    job = undefined;
  }
  function rejectInput(file: File, uri: string, scope: ReloadStoreContext, error: Failure) {
    // Only called by an explicit picker action, never by passive menu probes.
    const next = { scope, file, uri, previous: null, want: "write" } as const;
    if (!job && same(scope)) {
      job = { ...next };
      end(job, "error", error);
    }
  }

  function canStart({ folderUri, policy }: Omit<Start, "file">) {
    const scope = getContext();
    return !!scope && snapshot.enabled && job === undefined && isOwnedFolder(folderUri, scope.ownerId) &&
      !!policy?.id && policy.type === "local" && !policy.relay && !policy.ext_server_auto;
  }
  async function observe(placeholder: Placeholder, scope: ReloadStoreContext) {
    if (!isUuidV8(placeholder.sessionId) || !placeholder.fileId || !placeholder.name) return null;
    const target = await hashReloadUploadTarget(placeholder.targetUri, scope.ownerId);
    if (!target || !same(scope)) return null;
    const outcome = await store.read(target);
    return same(scope) && outcome.state === "found" && outcome.record.sessionId === placeholder.sessionId ? outcome.record : null;
  }

  async function cancelKnown(current: Job) {
    if (!live(current) || !current.frontier) return;
    await transport.cancel(current.frontier);
    if (!live(current)) return;
    if (current.previous) await store.remove(current.previous);
    end(current, "canceled");
  }

  async function write(current: Job): Promise<void> {
    while (live(current) && current.frontier) {
      if (current.want === "cancel") { await cancelKnown(current); return; }
      if (current.want === "save" && current.last) {
        show(current, "saving");
        const fingerprint = await fingerprintReloadContent(current.file, current.last.acknowledgedBytes, current.scope.accountSignal);
        if (!live(current)) return;
        const checkpoint = await store.checkpoint(current.previous, current.last, fingerprint);
        if (!live(current)) return;
        if (checkpoint.state !== "committed") {
          end(current, "error", checkpoint.state === "conflict" ? "conflict" : "storage");
          return;
        }
        const saved = await store.read(current.frontier.targetHash);
        if (!live(current)) return;
        if (saved.state !== "found" || saved.record.sessionId !== current.frontier.sessionId ||
          saved.record.generation !== current.frontier.generation || saved.record.acknowledgedBytes !== current.last.acknowledgedBytes) {
          end(current, "error", "conflict");
          return;
        }
        current.previous = saved.record;
        show(current, "saved");
        return;
      }
      show(current, "uploading");
      const next = await transport.chunk(current.frontier);
      if (!live(current)) return;
      current.last = next.acknowledgment;
      if (!next.next) {
        // A confirmed server terminal outcome supersedes an older browser row.
        // CAS deletion may lose to another tab; do not reclassify the file as failed.
        if (current.previous) await store.remove(current.previous);
        end(current, "complete");
        return;
      }
      current.frontier = next.next;
    }
  }

  return {
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    getSnapshot: () => snapshot,
    invalidate() {
      job = undefined;
      checked = undefined;
      ++probeSerial;
      if (snapshot.enabled || snapshot.task) set({ enabled: false, task: null });
    },
    async probe() {
      const scope = getContext();
      if (!scope) return;
      try { if (!globalThis.crypto?.subtle || !globalThis.indexedDB) return; } catch { return; }
      if (checked?.scope === scope.accountSignal && Date.now() - checked.time < 15_000) return;
      const serial = ++probeSerial;
      let available = false;
      try { available = (await capability()).available; } catch { /* default hidden */ }
      if (serial !== probeSerial || !same(scope)) return;
      checked = { scope: scope.accountSignal, time: Date.now(), available };
      if (snapshot.enabled !== available) set({ ...snapshot, enabled: available });
    },
    canStart,
    async checkPlaceholder(placeholder, signal) {
      const scope = getContext();
      if (!snapshot.enabled || !scope || signal?.aborted || (job && phase() !== "saved")) return false;
      try { return !!(await observe(placeholder, scope)) && !signal?.aborted; } catch { return false; }
    },
    async start({ folderUri, policy, file }) {
      const scope = getContext();
      if (!scope || !canStart({ folderUri, policy })) return;
      const root = folderUri.replace(/\/$/u, "");
      let uri = root;
      try {
        if (!(file instanceof File) || file.name === "." || file.name === ".." || /[\\/]/u.test(file.name)) throw new TypeError();
        uri += "/" + encodeURIComponent(file.name);
      } catch { rejectInput(file, uri, scope, "not-resumable"); return; }
      const current: Job = { scope, file, uri, previous: null, want: "write" };
      job = current;
      show(current, "negotiating");
      try {
        const target = await hashReloadUploadTarget(uri, scope.ownerId);
        if (!live(current)) return;
        const admitted = await capability(policy.id);
        if (!live(current)) return;
        const chunkBytes = admitted.chunkBytes;
        if (!target || !admitted.available || !chunkBytes || !Number.isSafeInteger(chunkBytes) || chunkBytes >= file.size ||
          (policy.max_size > 0 && file.size > policy.max_size)) { end(current, "error", "not-resumable"); return; }
        let receipt = await store.read(target);
        if (!live(current)) return;
        if (receipt.state === "expired") {
          const expired = await store.discardExpired(target);
          if (expired.state === "committed") receipt = { state: "missing" };
        }
        if (!live(current)) return;
        if (receipt.state !== "missing") {
          end(current, "error", receipt.state === "found" ? "conflict" : "storage");
          return;
        }
        current.frontier = await transport.begin({ uri, size: file.size, chunkBytes, policyId: policy.id,
          mimeType: file.type, lastModified: file.lastModified }, file);
        if (!live(current)) return;
        await write(current);
      } catch { end(current, "error", "unconfirmed"); }
    },
    prepareToRefresh() {
      if (job && phase() === "uploading" && job.want === "write") job.want = "save";
    },
    async resume(placeholder, file) {
      const scope = getContext();
      if (!scope || !snapshot.enabled || (job && (phase() !== "saved" || job.frontier?.sessionId !== placeholder.sessionId))) return;
      const current: Job = { scope, file, label: placeholder.name, uri: placeholder.targetUri, previous: null, want: "write" };
      job = current;
      show(current, "verifying");
      try {
        const record = await observe(placeholder, scope);
        if (!live(current)) return;
        if (!record) { end(current, "error", "not-resumable"); return; }
        const picked = await matchReloadUploadContent(record, file, scope, scope.accountSignal);
        if (!live(current)) return;
        if (!picked) { end(current, "error", "file-mismatch"); return; }
        const next = await transport.reopen(record, picked, store);
        if (!live(current)) return;
        current.previous = next.record;
        current.frontier = next.next;
        await write(current);
      } catch { end(current, "error", "unconfirmed"); }
    },
    async cancel() {
      const current = job;
      if (!current || !live(current)) return;
      if (phase() === "uploading") { current.want = "cancel"; return; }
      if (phase() !== "saved") return;
      current.want = "cancel";
      show(current, "uploading"); // Busy until the exact cancellation transaction is acknowledged.
      try { await cancelKnown(current); } catch { end(current, "error", "unconfirmed"); }
    },
    dismiss() {
      const previous = phase();
      if (previous === "saved") job = undefined;
      if (!job && snapshot.task) set({ ...snapshot, task: null });
    },
  };
}
