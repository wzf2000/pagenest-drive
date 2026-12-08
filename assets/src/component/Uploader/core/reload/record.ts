import { fingerprintReloadContent, reloadFingerprintFormat, type ReloadContentFingerprint } from "./content-fingerprint.ts";

export const reloadUploadRecordSchema = "ext-upload-reload-record/v2";
export const reloadUploadReopenSchema = "ext-upload-reload-reopen/v2";

interface ReloadUploadBinding {
  readonly ownerId: string;
  readonly targetHash: string;
  /** Server SHA-256 over the immutable, resolved authority including private IDs. */
  readonly bindingHash: string;
  readonly sessionId: string;
  readonly totalBytes: number;
  readonly chunkBytes: number;
  readonly expiresUnix: number;
}

export interface ReloadUploadRecordV2 extends ReloadUploadBinding {
  readonly schema: typeof reloadUploadRecordSchema;
  readonly generation: string;
  /** Last whole, nonfinal prefix confirmed by the successful application API. */
  readonly acknowledgedBytes: number;
  readonly fingerprint: ReloadContentFingerprint;
}

/** Success data of the negotiated local-upload reopen endpoint, not an upload credential. */
export interface ReloadUploadReopenReceiptV2 extends ReloadUploadBinding {
  readonly schema: typeof reloadUploadReopenSchema;
  readonly previousGeneration: string;
  readonly generation: string;
  readonly acknowledgedBytes: number;
  readonly fingerprintFormat: typeof reloadFingerprintFormat;
  readonly prefix: string;
}

export interface ReloadUploadRecordContext {
  /** The current authenticated SessionManager account's stable public ID. */
  readonly ownerId: string;
  /** A fresh Unix time in whole seconds, obtained when this gate is exercised. */
  readonly nowUnix: number;
}

const bindingKeys = ["ownerId", "targetHash", "bindingHash", "sessionId",
  "totalBytes", "chunkBytes", "expiresUnix"] as const satisfies ReadonlyArray<keyof ReloadUploadBinding>;
const recordKeys = ["schema", ...bindingKeys, "generation", "acknowledgedBytes", "fingerprint"] as const;
const reopenKeys = ["schema", ...bindingKeys, "previousGeneration", "generation", "acknowledgedBytes",
  "fingerprintFormat", "prefix"] as const;
const fingerprintKeys = ["format", "bytes", "acknowledgedBytes", "full", "prefix"] as const;

function ownData<K extends string>(value: unknown, fields: readonly K[]): Record<K, unknown> | null {
  if (typeof value !== "object" || value === null) return null;
  try {
    const proto: unknown = Object.getPrototypeOf(value);
    if ((proto !== Object.prototype && proto !== null) || Reflect.ownKeys(value).length !== fields.length) return null;
    const snapshot = Object.create(null) as Record<K, unknown>;
    for (const field of fields) {
      const descriptor = Object.getOwnPropertyDescriptor(value, field);
      if (!descriptor?.enumerable || !Object.prototype.hasOwnProperty.call(descriptor, "value")) return null;
      snapshot[field] = descriptor.value;
    }
    return snapshot;
  } catch {
    return null;
  }
}

function publicOwner(value: unknown): value is string {
  return typeof value === "string" && value.length <= 128 && /^[A-Za-z0-9]+$/u.exec(value)?.[0] === value;
}

function hex256(value: unknown): value is string {
  return typeof value === "string" && value.length === 64 && /^[a-f0-9]{64}$/u.test(value);
}

function uuidV8(value: unknown): value is string {
  return typeof value === "string" && value.length === 36 &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u.test(value);
}

function positive(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}

function parseBinding(row: Record<(typeof bindingKeys)[number], unknown>, context: ReloadUploadRecordContext): ReloadUploadBinding | null {
  if (!context || typeof context !== "object") return null;
  const { ownerId, targetHash, bindingHash, sessionId, totalBytes, chunkBytes, expiresUnix } = row;
  const { ownerId: currentOwner, nowUnix } = context;
  if (!publicOwner(currentOwner) || ownerId !== currentOwner || !hex256(targetHash) || !hex256(bindingHash) || !uuidV8(sessionId) ||
      !positive(totalBytes) || !positive(chunkBytes) || chunkBytes >= totalBytes ||
      !positive(expiresUnix) || !Number.isSafeInteger(nowUnix) || nowUnix < 0 || nowUnix >= expiresUnix) return null;
  return { ownerId: currentOwner, targetHash, bindingHash, sessionId, totalBytes, chunkBytes, expiresUnix };
}

function isConfirmedPrefix(value: unknown, { totalBytes, chunkBytes }: ReloadUploadBinding): value is number {
  return positive(value) && value < totalBytes && value % chunkBytes === 0;
}

function parseFingerprint(input: unknown, bytes: number, acknowledgedBytes: number): ReloadContentFingerprint | null {
  const row = ownData(input, fingerprintKeys);
  if (!row || row.format !== reloadFingerprintFormat || row.bytes !== bytes || row.acknowledgedBytes !== acknowledgedBytes ||
      !hex256(row.full) || !hex256(row.prefix)) return null;
  return Object.freeze({ format: reloadFingerprintFormat, bytes, acknowledgedBytes, full: row.full, prefix: row.prefix });
}

/** Decode only a complete v2 record; in particular v1 metadata is not promoted. */
export function validateReloadUploadRecord(input: unknown, context: ReloadUploadRecordContext): ReloadUploadRecordV2 | null {
  const row = ownData(input, recordKeys);
  if (!row || row.schema !== reloadUploadRecordSchema || !hex256(row.generation)) return null;
  const binding = parseBinding(row, context);
  if (!binding || !isConfirmedPrefix(row.acknowledgedBytes, binding)) return null;
  const fingerprint = parseFingerprint(row.fingerprint, binding.totalBytes, row.acknowledgedBytes);
  if (!fingerprint) return null;
  return Object.freeze({ schema: reloadUploadRecordSchema, ...binding, generation: row.generation,
    acknowledgedBytes: row.acknowledgedBytes, fingerprint });
}

function sameBinding(a: ReloadUploadBinding, b: ReloadUploadBinding): boolean {
  return bindingKeys.every(key => a[key] === b[key]);
}

function sameFingerprint(a: ReloadContentFingerprint, b: ReloadContentFingerprint): boolean {
  return fingerprintKeys.every(key => a[key] === b[key]);
}

declare const matchBrand: unique symbol;
export type ReloadUploadContentMatch = { readonly [matchBrand]: true };

// Evidence is in memory only. Neither the selected Blob/File nor this token
// is placed in the record or transferred to IndexedDB or the server.
const matches = new WeakMap<ReloadUploadContentMatch, Readonly<{ record: ReloadUploadRecordV2; selected: Blob }>>();

/** Fingerprint the newly picked immutable bytes, never the name/mtime/type. */
export async function matchReloadUploadContent(input: unknown, selected: Blob, context: ReloadUploadRecordContext,
  signal?: AbortSignal): Promise<ReloadUploadContentMatch | null> {
  const record = validateReloadUploadRecord(input, context);
  if (!record) return null;
  // Use the Blob's intrinsic size and slicing rather than user-defined metadata
  // or methods. File inherits the same immutable native Blob data.
  const getSize = Object.getOwnPropertyDescriptor(Blob.prototype, "size")?.get;
  if (!getSize) return null;
  let size: unknown;
  try { size = getSize.call(selected); } catch { return null; }
  if (size !== record.totalBytes) return null;
  const slice = Blob.prototype.slice;
  const observed = await fingerprintReloadContent({ size: record.totalBytes, slice: (start, end) => slice.call(selected, start, end) },
    record.acknowledgedBytes, signal);
  if (!sameFingerprint(observed, record.fingerprint)) return null;
  const match = Object.freeze({}) as ReloadUploadContentMatch;
  matches.set(match, { record, selected });
  return match;
}

function getSelection(record: ReloadUploadRecordV2, match: ReloadUploadContentMatch | null): Blob | null {
  const found = match && matches.get(match);
  return found && sameBinding(found.record, record) && found.record.generation === record.generation &&
    found.record.acknowledgedBytes === record.acknowledgedBytes && sameFingerprint(found.record.fingerprint, record.fingerprint)
    ? found.selected : null;
}

/** At the reopen request gate, recover only the selected Blob that proved this still-live record. */
export function getMatchedReloadUploadFile(input: unknown, match: ReloadUploadContentMatch | null,
  context: ReloadUploadRecordContext): Blob | null {
  const record = validateReloadUploadRecord(input, context);
  return record ? getSelection(record, match) : null;
}

function acceptReloadReopenReceipt(input: unknown, match: ReloadUploadContentMatch | null, receipt: unknown,
  context: ReloadUploadRecordContext): ReloadUploadRecordV2 | null {
  const record = validateReloadUploadRecord(input, context);
  if (!record || !getSelection(record, match)) return null;
  const row = ownData(receipt, reopenKeys);
  if (!row || row.schema !== reloadUploadReopenSchema || row.previousGeneration !== record.generation ||
      !hex256(row.generation) || row.generation === record.generation || row.acknowledgedBytes !== record.acknowledgedBytes ||
      row.fingerprintFormat !== reloadFingerprintFormat || row.prefix !== record.fingerprint.prefix) return null;
  const binding = parseBinding(row, context);
  if (!binding || !sameBinding(binding, record)) return null;
  return Object.freeze({ ...record, generation: row.generation });
}

/**
 * Consume the negotiated reopen endpoint's raw application envelope, requiring
 * an explicit numeric code 0. HTTP success or generic unwrapped data is not
 * an acknowledgment. The receipt does not publish raw internal IDs, paths,
 * tokens, or the full client-only fingerprint.
 *
 * Supply current context again, not the snapshot before the hash or HTTP. To
 * persist the result, atomically compare the prior generation AND confirmed
 * prefix against the row then replace it; null never authorizes a write.
 */
export function acceptReloadReopenResponse(input: unknown, match: ReloadUploadContentMatch | null, response: unknown,
  context: ReloadUploadRecordContext): ReloadUploadRecordV2 | null {
  if (!response || typeof response !== "object") return null;
  try {
    const code = Object.getOwnPropertyDescriptor(response, "code"), data = Object.getOwnPropertyDescriptor(response, "data");
    if (!code?.enumerable || !Object.prototype.hasOwnProperty.call(code, "value") || !Object.is(code.value, 0) ||
        !data?.enumerable || !Object.prototype.hasOwnProperty.call(data, "value")) return null;
    return acceptReloadReopenReceipt(input, match, data.value, context);
  } catch {
    return null;
  }
}
