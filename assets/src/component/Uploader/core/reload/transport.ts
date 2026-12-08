import { admitReloadUploadStart, hashReloadUploadTarget } from "./negotiate.ts";
import { parseReloadUploadAcknowledgment, type ReloadUploadAckExpectation } from "./reload-ack.ts";
import { acceptReloadReopenResponse, getMatchedReloadUploadFile, validateReloadUploadRecord, type ReloadUploadContentMatch } from "./record.ts";
import type { ReloadStoreContext, ReloadUploadStore } from "./reload-store.ts";

const base = "/file/upload-reload"; // relative to the app's authenticated /api/v4 client
const uuidV8 = /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
const hash = (s: string) => typeof s === "string" && s.length === 64 && /^[a-f0-9]{64}$/u.test(s);
const id = (s: string) => typeof s === "string" && /^[A-Za-z0-9]{1,128}$/u.exec(s)?.[0] === s;

export interface ReloadUploadWireRequest {
  readonly path: string;
  readonly method: "PUT" | "POST" | "DELETE";
  readonly headers: Readonly<Record<string, string>>;
  readonly data: Blob | Readonly<Record<string, unknown>>;
}

/** App adapter contract: same-origin auth for this exact account epoch, no automatic retries or unwrapping. Return raw HTTP 200 envelope. */
export type SendReloadUploadWire = (request: ReloadUploadWireRequest, account: ReloadStoreContext) => Promise<unknown>;

export class ReloadUploadNotConfirmed extends Error {}

function refuse(): never { throw new ReloadUploadNotConfirmed("Negotiated upload was not confirmed"); }

export function createReloadUploadTransport(send: SendReloadUploadWire, getContext: () => ReloadStoreContext | null) {
  // This is an in-memory transfer capability, never persisted. Refresh
  // discards it; only a new picker proof plus a committed reopen CAS restores it.
  const files = new WeakMap<ReloadUploadAckExpectation, Readonly<{ original: Blob; accountSignal: AbortSignal }>>();
  function now(initial?: ReloadStoreContext): ReloadStoreContext {
    const account = getContext();
    if (!account || !id(account.ownerId) || !Number.isSafeInteger(account.nowUnix) || account.nowUnix < 0 ||
      !account.accountSignal || account.accountSignal.aborted || (initial &&
        (initial.ownerId !== account.ownerId || initial.accountSignal !== account.accountSignal))) refuse();
    return account;
  }
  function check(frontier: ReloadUploadAckExpectation, account: ReloadStoreContext) {
    if (frontier.ownerId !== account.ownerId || typeof frontier.sessionId !== "string" || frontier.sessionId.length !== 36 ||
      !uuidV8.test(frontier.sessionId) || !hash(frontier.targetHash) || !hash(frontier.bindingHash) || !hash(frontier.generation) ||
      !Number.isSafeInteger(frontier.totalBytes) || !Number.isSafeInteger(frontier.chunkBytes) ||
      frontier.chunkBytes <= 0 || frontier.chunkBytes >= frontier.totalBytes || !Number.isSafeInteger(frontier.expiresUnix) ||
      frontier.expiresUnix <= account.nowUnix || !Number.isSafeInteger(frontier.precedingAcknowledgedBytes) ||
      frontier.precedingAcknowledgedBytes < 0 || frontier.precedingAcknowledgedBytes >= frontier.totalBytes ||
      frontier.precedingAcknowledgedBytes % frontier.chunkBytes !== 0) refuse();
  }
  async function exchange(request: ReloadUploadWireRequest, initial: ReloadStoreContext) {
    const envelope = await send(request, now(initial));
    return { envelope, context: now(initial) };
  }
  const json = { "Content-Type": "application/json" } as const;
  function fileSize(blob: Blob): number {
    const size = Object.getOwnPropertyDescriptor(Blob.prototype, "size")?.get;
    if (!size) refuse();
    try { return size.call(blob) as number; } catch { return refuse(); }
  }

  return {
    async begin(input: { uri: string; size: number; chunkBytes: number; policyId: string; mimeType?: string; lastModified?: number;
      metadata?: Readonly<Record<string, string>> }, original: Blob) {
      const first = now();
      const { uri, size, chunkBytes, policyId, mimeType: mime_type = "", lastModified: last_modified = 0, metadata } = input;
      if (!id(policyId) || !Number.isSafeInteger(size) || !Number.isSafeInteger(chunkBytes) || chunkBytes <= 0 || chunkBytes >= size ||
        typeof mime_type !== "string" || mime_type.length > 512 || !Number.isSafeInteger(last_modified) || last_modified < 0 ||
        fileSize(original) !== size) refuse();
      const targetHash = await hashReloadUploadTarget(uri, first.ownerId);
      if (!targetHash) refuse();
      const { envelope, context } = await exchange({ path: base, method: "PUT", headers: json, data: {
        uri, size, policy_id: policyId, mime_type, last_modified, ...(metadata && { metadata: { ...metadata } }),
      } }, first);
      const frontier = admitReloadUploadStart(envelope, { targetHash, totalBytes: size, chunkBytes }, context) ?? refuse();
      files.set(frontier, { original, accountSignal: first.accountSignal });
      return frontier;
    },

    async chunk(frontier: ReloadUploadAckExpectation) {
      const first = now();
      check(frontier, first);
      const selected = files.get(frontier);
      if (!selected || selected.accountSignal !== first.accountSignal) refuse();
      const binding = { ...frontier };
      const offset = binding.precedingAcknowledgedBytes;
      const total = binding.totalBytes;
      const index = offset / binding.chunkBytes;
      const data = Blob.prototype.slice.call(selected.original, offset, offset + Math.min(binding.chunkBytes, total - offset));
      // Once dispatched we cannot infer that a lost ACK meant no write.
      files.delete(frontier);
      const { envelope, context } = await exchange({ path: `${base}/${binding.sessionId}/chunk/${index}`, method: "POST", headers: {
        "Content-Type": "application/octet-stream", "X-EXT-Upload-Generation": binding.generation,
      }, data }, first);
      const acknowledgment = parseReloadUploadAcknowledgment(envelope, binding, context) ?? refuse();
      if (acknowledgment.stage === "terminal") return { acknowledgment, next: null };
      const next = Object.freeze({ ...binding, precedingAcknowledgedBytes: acknowledgment.acknowledgedBytes });
      files.set(next, selected);
      return { acknowledgment, next };
    },

    async reopen(stored: unknown, match: ReloadUploadContentMatch | null, store: ReloadUploadStore) {
      const first = now();
      const record = validateReloadUploadRecord(stored, first);
      const original = getMatchedReloadUploadFile(record, match, first);
      if (!record || !original) refuse();
      const { envelope, context } = await exchange({ path: `${base}/${record.sessionId}/reopen`, method: "POST", headers: json, data: {
        generation: record.generation, acknowledgedBytes: record.acknowledgedBytes, prefix: record.fingerprint.prefix,
      } }, first);
      const updated = acceptReloadReopenResponse(record, match, envelope, context);
      if (!updated) refuse();
      if ((await store.reopen(record, match, envelope)).state !== "committed") refuse();
      const { ownerId, targetHash, bindingHash, sessionId, generation, totalBytes, chunkBytes, expiresUnix, acknowledgedBytes } = updated;
      const current = now(first);
      if (current.nowUnix >= expiresUnix) refuse();
      const next = Object.freeze({ ownerId, targetHash, bindingHash, sessionId, generation, totalBytes, chunkBytes, expiresUnix,
        precedingAcknowledgedBytes: acknowledgedBytes });
      files.set(next, { original, accountSignal: first.accountSignal });
      return { record: updated, next };
    },

    async cancel(frontier: ReloadUploadAckExpectation) {
      const first = now();
      check(frontier, first);
      if (files.get(frontier)?.accountSignal !== first.accountSignal) refuse();
      files.delete(frontier);
      const { envelope } = await exchange({ path: `${base}/${frontier.sessionId}`, method: "DELETE", headers: json, data: {
        generation: frontier.generation, nextIndex: frontier.precedingAcknowledgedBytes / frontier.chunkBytes,
      } }, first);
      if (!envelope || typeof envelope !== "object") refuse();
      const code = Object.getOwnPropertyDescriptor(envelope, "code");
      if (!code?.enumerable || !Object.is(code.value, 0)) refuse();
    },
  };
}
