import type { ReloadUploadAckExpectation } from "./reload-ack.ts";
import type { ReloadUploadRecordContext } from "./record.ts";

export const reloadUploadStartSchema = "ext-upload-reload-start/v2";
const targetDomain = "ext-local-upload-target-v2";
const publicOwnerId = /^[A-Za-z0-9]{1,128}$/u;
const sha256 = /^[0-9a-f]{64}$/u;
const uuidV8 = /^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
const encoder = new TextEncoder();
const exactOwner = (value: string) => publicOwnerId.exec(value)?.[0] === value;
const exactHash = (value: unknown): value is string => typeof value === "string" && value.length === 64 && sha256.test(value);

// Compose the same net/url encodePath representation the server constructs
// from its independently resolved, decoded personal path. Never normalize
// a different browser URL or scope into an owned target.
export function canonicalReloadUploadTarget(uri: string, ownerId: string): string | null {
  if (typeof ownerId !== "string" || !exactOwner(ownerId) || typeof uri !== "string" || uri.length > 8192 || /[?#\u0000-\u0020\u007f]/u.test(uri)) return null;
  const plain = "cloudreve://my/", explicit = `cloudreve://${ownerId}@my/`;
  const start = uri.startsWith(plain) ? plain : uri.startsWith(explicit) ? explicit : "";
  if (!start) return null;
  const parts = uri.slice(start.length).split("/");
  if (!parts.length || parts.length > 64 || parts.some(part => !part)) return null;
  let decoded: string[];
  try { decoded = parts.map(part => decodeURIComponent(part)); } catch { return null; }
  if (decoded.some(part => part === "." || part === ".." || part.length === 0 || /[/\\\u0000]/u.test(part) ||
    // TextEncoder replaces unmatched surrogates; they cannot identify a filename.
    Array.from(part).some(c => c.length === 1 && c.charCodeAt(0) >= 0xd800 && c.charCodeAt(0) <= 0xdfff))) return null;
  const bytes = encoder.encode("/" + decoded.join("/"));
  if (bytes.length < 2 || bytes.length > 4096) return null;
  let path = "";
  const punctuation = "-_.~$&+,/:;=@";
  for (const byte of bytes) {
    const character = String.fromCharCode(byte);
    if (byte >= 65 && byte <= 90 || byte >= 97 && byte <= 122 || byte >= 48 && byte <= 57 || punctuation.includes(character)) {
      path += character;
    } else {
      path += "%" + byte.toString(16).toUpperCase().padStart(2, "0");
    }
  }
  return "cloudreve://my" + path;
}

export async function hashReloadUploadTarget(uri: string, ownerId: string): Promise<string | null> {
  const target = canonicalReloadUploadTarget(uri, ownerId);
  if (!target || !globalThis.crypto?.subtle) return null;
  const digest = await crypto.subtle.digest("SHA-256", encoder.encode(`${targetDomain}\0${ownerId}\0${target}`));
  return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, "0")).join("");
}

const startKeys = ["schema", "ownerId", "targetHash", "bindingHash", "sessionId", "totalBytes", "chunkBytes", "expiresUnix",
  "generation", "acknowledgedBytes"] as const;

function ownData(row: object, field: PropertyKey): unknown {
  const descriptor = Object.getOwnPropertyDescriptor(row, field);
  return descriptor?.enumerable && Object.prototype.hasOwnProperty.call(descriptor, "value") ? descriptor.value : undefined;
}

/** Accept only an explicit API0 for the exact target and active tab's owner. */
export function admitReloadUploadStart(envelope: unknown, expected: Readonly<{ targetHash: string; totalBytes: number; chunkBytes: number }>,
  context: ReloadUploadRecordContext): ReloadUploadAckExpectation | null {
  if (envelope === null || typeof envelope !== "object" || !expected || !context) return null;
  try {
    const body = ownData(envelope, "data");
    if (!Object.is(ownData(envelope, "code"), 0) || !body || typeof body !== "object" ||
      (Object.getPrototypeOf(body) !== Object.prototype && Object.getPrototypeOf(body) !== null) ||
      Reflect.ownKeys(body).length !== startKeys.length) return null;
    const field = (name: (typeof startKeys)[number]) => ownData(body, name);
    const ownerId = field("ownerId"), targetHash = field("targetHash"), bindingHash = field("bindingHash"), sessionId = field("sessionId"),
      totalBytes = field("totalBytes"), chunkBytes = field("chunkBytes"), expiresUnix = field("expiresUnix"), generation = field("generation");
    if (field("schema") !== reloadUploadStartSchema || !Object.is(field("acknowledgedBytes"), 0) ||
      typeof ownerId !== "string" || !exactOwner(ownerId) || ownerId !== context.ownerId ||
      !exactHash(targetHash) || targetHash !== expected.targetHash || !exactHash(bindingHash) || !exactHash(generation) ||
      typeof sessionId !== "string" || sessionId.length !== 36 || !uuidV8.test(sessionId) ||
      typeof totalBytes !== "number" || !Number.isSafeInteger(totalBytes) || totalBytes !== expected.totalBytes ||
      typeof chunkBytes !== "number" || !Number.isSafeInteger(chunkBytes) || chunkBytes <= 0 || chunkBytes >= totalBytes || chunkBytes !== expected.chunkBytes ||
      typeof expiresUnix !== "number" || !Number.isSafeInteger(expiresUnix) || !Number.isSafeInteger(context.nowUnix) ||
      context.nowUnix < 0 || expiresUnix <= context.nowUnix) return null;
    return Object.freeze({ ownerId, targetHash, bindingHash, sessionId, totalBytes, chunkBytes, expiresUnix, generation, precedingAcknowledgedBytes: 0 });
  } catch { return null; }
}
