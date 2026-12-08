import {
  acceptReloadReopenResponse, validateReloadUploadRecord,
  type ReloadUploadContentMatch, type ReloadUploadRecordContext, type ReloadUploadRecordV2,
} from "./record.ts";
import { buildReloadUploadRecordFromAcknowledgment, type ReloadUploadAcknowledgmentV2 } from "./reload-ack.ts";
import type { ReloadContentFingerprint } from "./content-fingerprint.ts";

export const reloadStoreDatabaseName = "ext-upload-reload-v2";
export const reloadStoreObjectStoreName = "records";
const databaseVersion = 1;
const defaultDeadlineMs = 5_000;

export interface ReloadStoreContext extends ReloadUploadRecordContext {
  /** One stable signal for this authenticated login; abort it on logout/switch, even to the same owner. */
  readonly accountSignal: AbortSignal;
}

export interface ReloadStoreOptions {
  readonly getContext: () => ReloadStoreContext | null;
  readonly indexedDB?: IDBFactory;
  readonly deadlineMs?: number;
}

type Failure = { readonly state: "inactive" | "account-changed" | "invalid" | "unavailable" | "timed-out" | "indeterminate" };
type Interrupted = Failure | { readonly state: "expired" };
type StoredState = { readonly state: "missing" | "expired" | "corrupt" };
export type ReloadReadResult = { readonly state: "found"; readonly record: ReloadUploadRecordV2 } | StoredState | Failure;
export type ReloadMutationResult = { readonly state: "committed" | "conflict" } | StoredState | Failure;

export interface ReloadUploadStore {
  read(targetHash: string): Promise<ReloadReadResult>;
  /** Only for an explicitly acknowledged first nonfinal chunk. Never seed from upload progress. */
  insert(confirmed: unknown): Promise<ReloadMutationResult>;
  /** Caller supplies a record from an explicit API acknowledgment of the next chunk. */
  advance(expected: unknown, confirmed: unknown): Promise<ReloadMutationResult>;
  /** Explicit pause may save several verified ACKs at once, with one full file scan. */
  checkpoint(expected: ReloadUploadRecordV2 | null, ack: ReloadUploadAcknowledgmentV2,
    fingerprint: ReloadContentFingerprint): Promise<ReloadMutationResult>;
  reopen(expected: unknown, match: ReloadUploadContentMatch | null, rawApiEnvelope: unknown): Promise<ReloadMutationResult>;
  /** Exact terminal compare-and-delete, e.g. following an acknowledged commit or cancellation. */
  remove(expected: unknown): Promise<ReloadMutationResult>;
  /** Remove only an expired, strictly parsed record in the active account. Never delete corrupt data. */
  discardExpired(targetHash: string): Promise<ReloadMutationResult>;
}

const isTarget = (value: unknown): value is string =>
  typeof value === "string" && value.length === 64 && /^[a-f0-9]{64}$/u.test(value);
const isOwner = (value: unknown): value is string =>
  typeof value === "string" && value.length <= 128 && /^[A-Za-z0-9]+$/u.exec(value)?.[0] === value;

const immutableKeys = ["schema", "ownerId", "targetHash", "bindingHash", "sessionId", "totalBytes", "chunkBytes",
  "expiresUnix"] as const;

function sameBinding(a: ReloadUploadRecordV2, b: ReloadUploadRecordV2): boolean {
  return immutableKeys.every(key => a[key] === b[key]) && a.fingerprint.format === b.fingerprint.format &&
    a.fingerprint.bytes === b.fingerprint.bytes && a.fingerprint.full === b.fingerprint.full;
}

function sameRecord(a: ReloadUploadRecordV2, b: ReloadUploadRecordV2): boolean {
  return sameBinding(a, b) && a.generation === b.generation && a.acknowledgedBytes === b.acknowledgedBytes &&
    a.fingerprint.acknowledgedBytes === b.fingerprint.acknowledgedBytes && a.fingerprint.prefix === b.fingerprint.prefix;
}

type Stored = { readonly state: "found" | "expired"; readonly record: ReloadUploadRecordV2 } |
  { readonly state: "missing" | "corrupt" };
type Mutation = { readonly kind: "put"; readonly record: ReloadUploadRecordV2 } | { readonly kind: "delete" };
type Plan<T> = { readonly result: T; readonly mutation?: Mutation };
const result = <T>(value: T): Plan<T> => ({ result: value });
const committed = (mutation: Mutation): Plan<ReloadMutationResult> => ({ result: { state: "committed" }, mutation });

// IndexedDB get() cannot distinguish an absent row from a physically present
// corrupt `undefined`. An exact-key cursor can, without touching other accounts.
function inspect(cursor: IDBCursorWithValue | null, context: ReloadUploadRecordContext, targetHash: string): Stored {
  if (!cursor) return { state: "missing" };
  const record = validateReloadUploadRecord(cursor.value, { ownerId: context.ownerId, nowUnix: 0 });
  if (!record || record.targetHash !== targetHash) return { state: "corrupt" };
  return { state: context.nowUnix >= record.expiresUnix ? "expired" : "found", record };
}

export function createReloadUploadStore(options: ReloadStoreOptions): ReloadUploadStore {
  const { getContext, deadlineMs = defaultDeadlineMs } = options;
  if (typeof getContext !== "function" || !Number.isSafeInteger(deadlineMs) || deadlineMs < 100 || deadlineMs > 10_000) {
    throw new TypeError("Invalid reload store bounds");
  }

  function readContext(): ReloadStoreContext | null {
    try {
      const current = getContext();
      if (!current) return null;
      const { ownerId, nowUnix, accountSignal } = current;
      if (!isOwner(ownerId) || !Number.isSafeInteger(nowUnix) || nowUnix < 0 || typeof AbortSignal !== "function" ||
          !(accountSignal instanceof AbortSignal) || accountSignal.aborted) return null;
      return { ownerId, nowUnix, accountSignal };
    } catch {
      return null;
    }
  }

  function perform<T>(initial: ReloadStoreContext, targetHash: string, mode: IDBTransactionMode, mayCreate: boolean,
    evaluate: (stored: Stored, active: ReloadStoreContext) => Plan<T>, absent: T): Promise<T | Interrupted> {
    const active = () => {
      const current = readContext();
      return current?.ownerId === initial.ownerId && current.accountSignal === initial.accountSignal ? current : null;
    };
    if (!active()) return Promise.resolve({ state: "account-changed" });
    let openDatabase: IDBFactory["open"] | undefined;
    try {
      const factory = options.indexedDB ?? globalThis.indexedDB;
      if (typeof factory?.open === "function") openDatabase = factory.open.bind(factory);
    } catch { /* disabled storage */ }
    const openAvailable = openDatabase;
    if (!openAvailable) return Promise.resolve({ state: "unavailable" });

    return new Promise(resolve => {
      const key: IDBValidKey = [initial.ownerId, targetHash];
      let pending: IDBOpenDBRequest | undefined, db: IDBDatabase | undefined, tx: IDBTransaction | undefined;
      let done = false, declinedCreate = false, queuedWrite = false;
      let final: Plan<T> | undefined;
      const timeout = setTimeout(() => cancel("timed-out"), deadlineMs);
      const onAccountAbort = () => cancel("account-changed");
      function finish(value: T | Interrupted) {
        if (done) return;
        done = true;
        clearTimeout(timeout);
        initial.accountSignal.removeEventListener("abort", onAccountAbort);
        try { db?.close(); } catch { /* closing an unusable connection is best-effort */ }
        resolve(value);
      }
      function cancel(state: "account-changed" | "timed-out" | "unavailable") {
        if (done) return;
        try { (tx ?? pending?.transaction)?.abort(); }
        catch { if (queuedWrite) { finish({ state: "indeterminate" }); return; } }
        finish({ state });
      }
      initial.accountSignal.addEventListener("abort", onAccountAbort, { once: true });
      if (!active()) { cancel("account-changed"); return; }
      try { pending = openAvailable(reloadStoreDatabaseName, databaseVersion); }
      catch { finish({ state: "unavailable" }); return; }
      const open = pending;
      open.onblocked = () => cancel("unavailable");
      open.onerror = () => {
        if (!active()) { finish({ state: "account-changed" }); return; }
        finish(declinedCreate ? absent : { state: "unavailable" });
      };
      open.onupgradeneeded = event => {
        // No IDBOpenDBRequest.abort(): ensure a formerly blocked open cannot
        // create the database later after timeout, switch or denial.
        try {
          if (done || !active() || event.oldVersion !== 0 || event.newVersion !== databaseVersion) {
            open.transaction?.abort(); return;
          }
          if (!mayCreate) { declinedCreate = true; open.transaction?.abort(); return; }
          open.result.createObjectStore(reloadStoreObjectStoreName);
        } catch { cancel("unavailable"); }
      };
      open.onsuccess = () => {
        db = open.result;
        if (done) { db.close(); return; }
        if (!active()) { cancel("account-changed"); return; }
        db.onversionchange = () => cancel("unavailable");
        try {
          if (db.version !== databaseVersion || db.objectStoreNames.length !== 1 ||
              !db.objectStoreNames.contains(reloadStoreObjectStoreName)) { cancel("unavailable"); return; }
          tx = mode === "readwrite" ? db.transaction(reloadStoreObjectStoreName, mode, { durability: "strict" }) :
            db.transaction(reloadStoreObjectStoreName, mode);
          tx.onabort = () => finish({ state: initial.accountSignal.aborted || !active() ? "account-changed" : "unavailable" });
          tx.onerror = event => { event.preventDefault(); cancel("unavailable"); };
          tx.oncomplete = () => {
            if (!active()) { finish({ state: queuedWrite ? "indeterminate" : "account-changed" }); return; }
            finish(final?.result ?? { state: "unavailable" });
          };
          const store = tx.objectStore(reloadStoreObjectStoreName);
          if (store.keyPath !== null || store.autoIncrement || store.indexNames.length !== 0) { cancel("unavailable"); return; }
          const lookup = store.openCursor(key);
          lookup.onsuccess = () => {
            const current = active();
            if (!current) { cancel("account-changed"); return; }
            try {
              final = evaluate(inspect(lookup.result, current, targetHash), current);
              if (!final.mutation) return;
              if (mode !== "readwrite") { cancel("unavailable"); return; }
              const beforeWrite = active();
              if (!beforeWrite) { cancel("account-changed"); return; }
              const mutation = final.mutation;
              if (mutation.kind === "put" && beforeWrite.nowUnix >= mutation.record.expiresUnix) {
                finish({ state: "expired" }); return;
              }
              const request = mutation.kind === "put" ? store.put(mutation.record, key) : store.delete(key);
              queuedWrite = true;
              // Request success alone is explicitly insufficient to claim a write.
              request.onsuccess = () => {
                const afterWrite = active();
                if (!afterWrite) cancel("account-changed");
                else if (mutation.kind === "put" && afterWrite.nowUnix >= mutation.record.expiresUnix) {
                  try { tx?.abort(); } catch { finish({ state: "indeterminate" }); return; }
                  finish({ state: "expired" });
                }
              };
            } catch { cancel("unavailable"); }
          };
        } catch { cancel("unavailable"); }
      };
    });
  }

  function write(initial: ReloadStoreContext, targetHash: string, mayCreate: boolean,
    decide: (stored: Stored, context: ReloadStoreContext) => Plan<ReloadMutationResult>): Promise<ReloadMutationResult> {
    return perform(initial, targetHash, "readwrite", mayCreate, decide, { state: "missing" });
  }

  return {
    async read(targetHash) {
      if (!isTarget(targetHash)) return { state: "invalid" };
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const observed = await perform<ReloadReadResult>(initial, targetHash, "readonly", false, stored => result(stored.state === "found" ?
        { state: "found", record: stored.record } : { state: stored.state }), { state: "missing" });
      if (observed.state !== "found") return observed;
      const current = readContext();
      if (current?.ownerId !== initial.ownerId || current.accountSignal !== initial.accountSignal) return { state: "account-changed" };
      return current.nowUnix >= observed.record.expiresUnix ? { state: "expired" } : observed;
    },
    async insert(confirmed) {
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const next = validateReloadUploadRecord(confirmed, initial);
      if (!next || next.acknowledgedBytes !== next.chunkBytes) return { state: "invalid" };
      return write(initial, next.targetHash, true, (stored, current) => {
        if (stored.state !== "missing") return result({ state: stored.state === "found" ? "conflict" : stored.state });
        return validateReloadUploadRecord(next, current) ? committed({ kind: "put", record: next }) : result({ state: "expired" });
      });
    },
    async checkpoint(expected, ack, fingerprint) {
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const prior = expected === null ? null : validateReloadUploadRecord(expected, initial);
      const next = buildReloadUploadRecordFromAcknowledgment(ack, fingerprint, initial);
      if (!next || (expected !== null && !prior) || (prior && (!sameBinding(prior, next) || next.generation !== prior.generation ||
          next.acknowledgedBytes <= prior.acknowledgedBytes || next.fingerprint.prefix === prior.fingerprint.prefix))) return { state: "invalid" };
      return write(initial, next.targetHash, prior === null, (stored, current) => {
        if (prior === null ? stored.state !== "missing" : stored.state !== "found" || !sameRecord(prior, stored.record)) {
          return result({ state: stored.state === "missing" || stored.state === "found" ? "conflict" : stored.state });
        }
        return validateReloadUploadRecord(next, current) ? committed({ kind: "put", record: next }) : result({ state: "expired" });
      });
    },
    async advance(expected, confirmed) {
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const prior = validateReloadUploadRecord(expected, initial), next = validateReloadUploadRecord(confirmed, initial);
      if (!prior || !next || !sameBinding(prior, next) || next.generation !== prior.generation ||
          next.acknowledgedBytes !== prior.acknowledgedBytes + prior.chunkBytes || next.fingerprint.prefix === prior.fingerprint.prefix) {
        return { state: "invalid" };
      }
      return write(initial, prior.targetHash, false, stored => {
        if (stored.state !== "found") return result({ state: stored.state });
        return sameRecord(stored.record, prior) ? committed({ kind: "put", record: next }) : result({ state: "conflict" });
      });
    },
    async reopen(expected, match, rawApiEnvelope) {
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const prior = validateReloadUploadRecord(expected, initial);
      const next = prior && acceptReloadReopenResponse(prior, match, rawApiEnvelope, initial);
      if (!prior || !next) return { state: "invalid" };
      return write(initial, prior.targetHash, false, (stored, current) => {
        if (stored.state !== "found") return result({ state: stored.state });
        if (!sameRecord(stored.record, prior)) return result({ state: "conflict" });
        const rechecked = acceptReloadReopenResponse(stored.record, match, rawApiEnvelope, current);
        return rechecked && sameRecord(rechecked, next) ? committed({ kind: "put", record: next }) : result({ state: "invalid" });
      });
    },
    async remove(expected) {
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      const prior = validateReloadUploadRecord(expected, { ownerId: initial.ownerId, nowUnix: 0 });
      if (!prior) return { state: "invalid" };
      return write(initial, prior.targetHash, false, stored => {
        if (stored.state === "missing" || stored.state === "corrupt") return result({ state: stored.state });
        return "record" in stored && sameRecord(stored.record, prior) ? committed({ kind: "delete" }) : result({ state: "conflict" });
      });
    },
    async discardExpired(targetHash) {
      if (!isTarget(targetHash)) return { state: "invalid" };
      const initial = readContext();
      if (!initial) return { state: "inactive" };
      return write(initial, targetHash, false, stored => stored.state === "expired" ? committed({ kind: "delete" }) :
        result({ state: stored.state === "found" ? "conflict" : stored.state }));
    },
  };
}
