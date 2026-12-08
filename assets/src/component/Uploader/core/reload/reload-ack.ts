import {
  reloadUploadRecordSchema, validateReloadUploadRecord, type ReloadUploadRecordContext, type ReloadUploadRecordV2,
} from "./record.ts";
import type { ReloadContentFingerprint } from "./content-fingerprint.ts";

export const reloadUploadAckSchema = "ext-upload-reload-ack/v2";

type Binding = Pick<ReloadUploadRecordV2, "ownerId" | "targetHash" | "bindingHash" | "sessionId" |
  "generation" | "totalBytes" | "chunkBytes" | "expiresUnix">;

export interface ReloadUploadAckExpectation extends Binding {
  /** Before the just-dispatched chunk. Zero only before the first ACK. */
  readonly precedingAcknowledgedBytes: number;
}

export interface ReloadUploadAcknowledgmentV2 extends Binding {
  readonly schema: typeof reloadUploadAckSchema;
  readonly acknowledgedBytes: number;
  readonly stage: "resumable" | "terminal";
}

const bindingKeys = ["ownerId", "targetHash", "bindingHash", "sessionId", "generation", "totalBytes", "chunkBytes", "expiresUnix"] as const;
const ackKeys = ["schema", ...bindingKeys, "acknowledgedBytes"] as const;
const parsedAcks = new WeakSet<ReloadUploadAcknowledgmentV2>();
const target256 = (value: unknown): value is string =>
  typeof value === "string" && value.length === 64 && /^[a-f0-9]{64}$/u.test(value);

function property(value: object, name: string): unknown {
  const descriptor = Object.getOwnPropertyDescriptor(value, name);
  return descriptor?.enumerable && Object.prototype.hasOwnProperty.call(descriptor, "value") ? descriptor.value : undefined;
}

/** Decode only numeric API0 and the exact acknowledgment expected from this one dispatched local chunk. */
export function parseReloadUploadAcknowledgment(apiEnvelope: unknown, expected: ReloadUploadAckExpectation,
  context: ReloadUploadRecordContext): ReloadUploadAcknowledgmentV2 | null {
  if (!apiEnvelope || typeof apiEnvelope !== "object" || !expected || !context) return null;
  try {
    if (!Object.is(property(apiEnvelope, "code"), 0)) return null;
    const body = property(apiEnvelope, "data");
    if (!body || typeof body !== "object" || Reflect.ownKeys(body).length !== ackKeys.length ||
        (Object.getPrototypeOf(body) !== Object.prototype && Object.getPrototypeOf(body) !== null)) return null;
    if (property(body, "schema") !== reloadUploadAckSchema) return null;

    const { ownerId, targetHash, bindingHash, sessionId, generation, totalBytes, chunkBytes, expiresUnix,
      precedingAcknowledgedBytes } = expected;
    if (typeof ownerId !== "string" || ownerId.length > 128 || /^[A-Za-z0-9]+$/u.exec(ownerId)?.[0] !== ownerId ||
        ownerId !== context.ownerId || !target256(targetHash) || !target256(bindingHash) || !target256(generation) ||
        typeof sessionId !== "string" || sessionId.length !== 36 ||
        !/^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u.test(sessionId) ||
        !Number.isSafeInteger(totalBytes) || !Number.isSafeInteger(chunkBytes) || chunkBytes < 1 || chunkBytes >= totalBytes ||
        !Number.isSafeInteger(expiresUnix) || !Number.isSafeInteger(context.nowUnix) || context.nowUnix < 0 || expiresUnix <= context.nowUnix ||
        !Number.isSafeInteger(precedingAcknowledgedBytes) || precedingAcknowledgedBytes < 0 || precedingAcknowledgedBytes >= totalBytes ||
        precedingAcknowledgedBytes % chunkBytes !== 0) return null;

    const exact = { ownerId, targetHash, bindingHash, sessionId, generation, totalBytes, chunkBytes, expiresUnix };
    if (!bindingKeys.every(key => property(body, key) === exact[key])) return null;
    const acknowledgedBytes = precedingAcknowledgedBytes + Math.min(chunkBytes, totalBytes - precedingAcknowledgedBytes);
    if (property(body, "acknowledgedBytes") !== acknowledgedBytes) return null;
    const receipt = Object.freeze({ schema: reloadUploadAckSchema, ...exact, acknowledgedBytes,
      stage: acknowledgedBytes === totalBytes ? "terminal" as const : "resumable" as const });
    parsedAcks.add(receipt);
    return receipt;
  } catch {
    return null;
  }
}

/** Only from a parsed ACK and the retained original File's fingerprint at that extent. */
export function buildReloadUploadRecordFromAcknowledgment(ack: ReloadUploadAcknowledgmentV2 | null,
  originalFileFingerprint: ReloadContentFingerprint, context: ReloadUploadRecordContext): ReloadUploadRecordV2 | null {
  if (!ack || !parsedAcks.has(ack) || ack.stage !== "resumable") return null;
  const { ownerId, targetHash, bindingHash, sessionId, generation, totalBytes, chunkBytes, expiresUnix, acknowledgedBytes } = ack;
  return validateReloadUploadRecord({ schema: reloadUploadRecordSchema, ownerId, targetHash, bindingHash, sessionId, generation,
    totalBytes, chunkBytes, expiresUnix, acknowledgedBytes, fingerprint: originalFileFingerprint }, context);
}
