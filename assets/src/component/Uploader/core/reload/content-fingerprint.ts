// Recovery-only content identity. Not imported by the sealed uploader yet.
// This is a versioned chain of SHA-256 hashes, not SHA-256 of the whole file.
export const reloadFingerprintFormat = "ext-upload-reload-chain-sha256-v1";
export const reloadFingerprintLeafBytes = 1024 * 1024;

export interface ReloadContentFingerprint {
  readonly format: typeof reloadFingerprintFormat;
  readonly bytes: number;
  readonly acknowledgedBytes: number;
  readonly full: string;
  readonly prefix: string;
}

const domain = new TextEncoder().encode(reloadFingerprintFormat);
const fullDomain = 1;
const prefixDomain = 2;
const seedDomain = 0;
const stepDomain = 3;

function u64(view: DataView, at: number, value: number) {
  // All offsets are validated safe integers. Both halves are big-endian.
  view.setUint32(at, Math.floor(value / 0x100000000));
  view.setUint32(at + 4, value % 0x100000000);
}

function seedInput(kind: number, fileBytes: number, extent: number) {
  const input = new Uint8Array(domain.length + 22);
  input.set(domain);
  const view = new DataView(input.buffer, domain.length);
  view.setUint8(0, seedDomain);
  view.setUint8(1, kind);
  u64(view, 2, fileBytes);
  u64(view, 10, extent);
  view.setUint32(18, reloadFingerprintLeafBytes);
  return input;
}

function stepInput(root: Uint8Array, leaf: Uint8Array, start: number, bytes: number) {
  const input = new Uint8Array(domain.length + 77);
  input.set(domain);
  const view = new DataView(input.buffer, domain.length);
  view.setUint8(0, stepDomain);
  input.set(root, domain.length + 1);
  u64(view, 33, start);
  view.setUint32(41, bytes);
  input.set(leaf, domain.length + 45);
  return input;
}

const hex = (bytes: Uint8Array) => Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");

/**
 * Pass the retained original File, or the user-selected candidate File.
 * Only the selected file is read, one bounded slice at a time. The prefix
 * extent is the actual byte boundary of the last confirmed API acknowledgment,
 * never a browser progress event or a guessed server offset.
 *
 * A matching digest only identifies content. Ownership, writer fencing,
 * acknowledged server state and session freshness are separate gates.
 */
export async function fingerprintReloadContent(
  file: Pick<Blob, "size" | "slice">,
  acknowledgedBytes: number,
  signal?: AbortSignal,
): Promise<ReloadContentFingerprint> {
  const bytes = file.size;
  if (!Number.isSafeInteger(bytes) || bytes < 0 || !Number.isSafeInteger(acknowledgedBytes) ||
      acknowledgedBytes < 0 || acknowledgedBytes > bytes) {
    throw new RangeError("Invalid reload fingerprint extent");
  }
  const checkAbort = () => {
    if (signal?.aborted) throw signal.reason ?? new DOMException("Aborted", "AbortError");
  };
  checkAbort();
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) throw new Error("Native SHA-256 is unavailable");
  const hash = async (input: BufferSource) => {
    checkAbort();
    const output = new Uint8Array(await subtle.digest("SHA-256", input));
    checkAbort();
    return output;
  };
  let full = await hash(seedInput(fullDomain, bytes, bytes));
  let prefix = await hash(seedInput(prefixDomain, bytes, acknowledgedBytes));
  let start = 0;
  while (start < bytes) {
    checkAbort();
    const length = Math.min(reloadFingerprintLeafBytes, bytes - start);
    const slice = file.slice(start, start + length);
    if (slice.size !== length) throw new Error("Unexpected file slice size");
    const content = await slice.arrayBuffer();
    checkAbort();
    if (content.byteLength !== length) throw new Error("File slice became unreadable");
    const leaf = await hash(content);
    full = await hash(stepInput(full, leaf, start, length));
    const inPrefix = Math.min(length, acknowledgedBytes - start);
    if (inPrefix > 0) {
      const prefixLeaf = inPrefix === length ? leaf : await hash(new Uint8Array(content, 0, inPrefix));
      prefix = await hash(stepInput(prefix, prefixLeaf, start, inPrefix));
    }
    start += length;
  }
  checkAbort();
  return {format: reloadFingerprintFormat, bytes, acknowledgedBytes, full: hex(full), prefix: hex(prefix)};
}
