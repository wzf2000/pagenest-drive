export const VAULT_KDF_ALGO = "PBKDF2-SHA256";
export const DEFAULT_KDF_ITERATIONS = 600_000;
export const MIN_KDF_ITERATIONS = 600_000;
export const DEFAULT_AUTO_LOCK_MINUTES = 15;

export const PNV1_MAGIC = "PNV1";
export const PNV1_HEADER_SIZE = 92;
export const PNV1_TAG_SIZE = 16;
export const PNV1_DEFAULT_CHUNK_SIZE = 1024 * 1024; // 1 MiB
export const PNV1_MIN_CHUNK_SIZE = 4096;
export const PNV1_MAX_CHUNK_SIZE = 16 * 1024 * 1024;

const RECOVERY_KEY_PREFIX = "PNVK";
const BASE32_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder("utf-8", { fatal: true });

const AAD_WRAP_PW = textEncoder.encode("PNV-MASTER-KEY-PW-V1");
const AAD_WRAP_REC = textEncoder.encode("PNV-MASTER-KEY-REC-V1");
const AAD_VERIFIER = textEncoder.encode("PNV-VERIFIER-V1");
const VERIFIER_PLAINTEXT = textEncoder.encode("PNV1-KEY-VERIFIER");
const AAD_META = textEncoder.encode("PNV1-META");
const HKDF_REC_INFO = textEncoder.encode("PNV-RECOVERY-KEK-V1");

export type VaultCryptoErrorCode =
  | "WEBCRYPTO_UNAVAILABLE"
  | "INVALID_PASSPHRASE"
  | "INVALID_RECOVERY_KEY"
  | "INVALID_ENVELOPE"
  | "CORRUPT_OR_TAMPERED";

export class VaultCryptoError extends Error {
  public readonly code: VaultCryptoErrorCode;
  constructor(code: VaultCryptoErrorCode, message: string) {
    super(message);
    this.name = "VaultCryptoError";
    this.code = code;
  }
}

export interface VaultEnvelopeMeta {
  name?: string;
  kdf_algo: string;
  kdf_iterations: number;
  kdf_salt: string;
  wrapped_key_password: string;
  wrapped_key_recovery: string;
  key_verifier: string;
  auto_lock_minutes?: number;
}

export interface CreateVaultEnvelopePayload {
  name: string;
  kdf_algo: string;
  kdf_iterations: number;
  kdf_salt: string;
  wrapped_key_password: string;
  wrapped_key_recovery: string;
  key_verifier: string;
  auto_lock_minutes: number;
}

export interface VaultKeyRotationPayload {
  kdf_algo: string;
  kdf_iterations: number;
  kdf_salt: string;
  wrapped_key_password: string;
}

export interface VaultItemPlainMeta {
  name: string;
  mime?: string;
  ext?: string;
  origSize?: number;
}

export interface PassphraseStrength {
  score: 0 | 1 | 2 | 3 | 4;
  label: "weak" | "fair" | "good" | "strong";
  lengthOk: boolean;
}

function getCrypto(): Crypto {
  const c = globalThis.crypto;
  if (!c || typeof c.getRandomValues !== "function" || !c.subtle) {
    throw new VaultCryptoError(
      "WEBCRYPTO_UNAVAILABLE",
      "WebCrypto API (crypto.subtle) requires a secure HTTPS or localhost origin.",
    );
  }
  return c;
}

function randomBytes(length: number): Uint8Array {
  const out = new Uint8Array(length);
  getCrypto().getRandomValues(out);
  return out;
}

function zeroBytes(buf: Uint8Array | null | undefined): void {
  if (buf) {
    buf.fill(0);
  }
}

function asArrayBuffer(bytes: Uint8Array): ArrayBuffer {
  if (bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength && bytes.buffer instanceof ArrayBuffer) {
    return bytes.buffer;
  }
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy.buffer;
}

export function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}

export function base64ToBytes(b64: string): Uint8Array {
  const clean = b64.trim();
  const binary = atob(clean);
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    out[i] = binary.charCodeAt(i);
  }
  return out;
}

function constantTimeEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a[i] ^ b[i];
  }
  return diff === 0;
}

function encodeBase32(bytes: Uint8Array): string {
  let bits = 0;
  let value = 0;
  let out = "";
  for (let i = 0; i < bytes.length; i++) {
    value = (value << 8) | bytes[i];
    bits += 8;
    while (bits >= 5) {
      out += BASE32_ALPHABET[(value >>> (bits - 5)) & 31];
      bits -= 5;
    }
  }
  if (bits > 0) {
    out += BASE32_ALPHABET[(value << (5 - bits)) & 31];
  }
  return out;
}

function decodeBase32(encoded: string, expectedByteLen: number): Uint8Array {
  const expectedChars = Math.ceil((expectedByteLen * 8) / 5);
  if (encoded.length !== expectedChars) {
    throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Invalid recovery key length.");
  }
  let bits = 0;
  let value = 0;
  const out = new Uint8Array(expectedByteLen);
  let idx = 0;
  for (let i = 0; i < encoded.length; i++) {
    const ch = encoded[i];
    const v = BASE32_ALPHABET.indexOf(ch);
    if (v < 0) {
      throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Invalid recovery key character.");
    }
    value = (value << 5) | v;
    bits += 5;
    if (bits >= 8) {
      out[idx++] = (value >>> (bits - 8)) & 0xff;
      bits -= 8;
    }
  }
  if (idx !== expectedByteLen) {
    throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Invalid recovery key length.");
  }
  if (bits > 0 && (value & ((1 << bits) - 1)) !== 0) {
    throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Recovery key checksum bits are invalid.");
  }
  return out;
}

/**
 * Generates a 256-bit random Recovery Key formatted as PNVK-XXXX-XXXX-... (13 groups of 4 Base32 chars).
 */
export function generateRecoveryKey(): { rawBytes: Uint8Array; formatted: string } {
  const rawBytes = randomBytes(32);
  const b32 = encodeBase32(rawBytes); // 52 chars
  const groups: string[] = [];
  for (let i = 0; i < b32.length; i += 4) {
    groups.push(b32.slice(i, i + 4));
  }
  return {
    rawBytes,
    formatted: `${RECOVERY_KEY_PREFIX}-${groups.join("-")}`,
  };
}

/**
 * Normalizes and decodes a user-entered Recovery Key back into its exact 32-byte (256-bit) entropy.
 */
export function parseRecoveryKey(input: string): Uint8Array {
  const normalized = input.trim().toUpperCase().replace(/[\s-]+/g, "");
  const body = normalized.startsWith(RECOVERY_KEY_PREFIX)
    ? normalized.slice(RECOVERY_KEY_PREFIX.length)
    : normalized;
  return decodeBase32(body, 32);
}

export function formatRecoveryKeyTxt(params: {
  recoveryKey: string;
  vaultName?: string;
  createdAtIso?: string;
}): string {
  const created = params.createdAtIso || new Date().toISOString();
  const title = params.vaultName?.trim() || "Personal Vault";
  return [
    "PageNest Drive — Zero-Knowledge Vault Recovery Key",
    "===================================================",
    "",
    `Vault Name:  ${title}`,
    `Created At:  ${created}`,
    "",
    "Recovery Key (256-bit entropy):",
    params.recoveryKey,
    "",
    "IMPORTANT SECURITY NOTICE:",
    "- Store this recovery key offline (password manager, encrypted backup, or printed paper).",
    "- The server NEVER stores your passphrase, Master Key, or this Recovery Key.",
    "- If you forget your vault passphrase, this Recovery Key is the ONLY way to recover",
    "  your encrypted files and set a new passphrase.",
    "",
  ].join("\n");
}

export function evaluatePassphraseStrength(passphrase: string): PassphraseStrength {
  const len = passphrase.length;
  const lengthOk = len >= 8;
  if (len === 0) {
    return { score: 0, label: "weak", lengthOk: false };
  }
  let classes = 0;
  if (/[a-z]/.test(passphrase)) classes++;
  if (/[A-Z]/.test(passphrase)) classes++;
  if (/[0-9]/.test(passphrase)) classes++;
  if (/[^a-zA-Z0-9]/.test(passphrase)) classes++;

  let score = 0;
  if (len >= 8) score++;
  if (len >= 12) score++;
  if (len >= 16 || classes >= 3) score++;
  if (len >= 14 && classes >= 3) score++;

  const clamped = Math.min(4, Math.max(0, score)) as 0 | 1 | 2 | 3 | 4;
  const label = clamped <= 1 ? "weak" : clamped === 2 ? "fair" : clamped === 3 ? "good" : "strong";
  return { score: clamped, label, lengthOk };
}

async function derivePasswordKEK(
  password: string,
  saltBytes: Uint8Array,
  iterations: number,
): Promise<CryptoKey> {
  const subtle = getCrypto().subtle;
  const pwBytes = textEncoder.encode(password);
  try {
    const baseKey = await subtle.importKey("raw", asArrayBuffer(pwBytes), "PBKDF2", false, ["deriveKey"]);
    return await subtle.deriveKey(
      {
        name: "PBKDF2",
        hash: "SHA-256",
        salt: asArrayBuffer(saltBytes),
        iterations,
      },
      baseKey,
      { name: "AES-GCM", length: 256 },
      false,
      ["wrapKey", "unwrapKey", "encrypt", "decrypt"],
    );
  } finally {
    zeroBytes(pwBytes);
  }
}

async function deriveRecoveryKEK(recoveryBytes: Uint8Array, saltBytes: Uint8Array): Promise<CryptoKey> {
  const subtle = getCrypto().subtle;
  const baseKey = await subtle.importKey("raw", asArrayBuffer(recoveryBytes), "HKDF", false, ["deriveKey"]);
  return await subtle.deriveKey(
    {
      name: "HKDF",
      hash: "SHA-256",
      salt: asArrayBuffer(saltBytes),
      info: asArrayBuffer(HKDF_REC_INFO),
    },
    baseKey,
    { name: "AES-GCM", length: 256 },
    false,
    ["wrapKey", "unwrapKey", "encrypt", "decrypt"],
  );
}

interface EnvelopeJSON {
  v: number;
  iv: string;
  ct: string;
  kdf?: string;
  salt?: string;
}

function parseEnvelopeJSON(raw: string, requireRecoveryFields: boolean): EnvelopeJSON {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Malformed cryptographic envelope JSON.");
  }
  if (!parsed || typeof parsed !== "object") {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Malformed cryptographic envelope object.");
  }
  const obj = parsed as Record<string, unknown>;
  if (obj.v !== 1 || typeof obj.iv !== "string" || typeof obj.ct !== "string") {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Unsupported cryptographic envelope format.");
  }
  if (requireRecoveryFields && (typeof obj.kdf !== "string" || typeof obj.salt !== "string")) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Missing recovery key derivation metadata.");
  }
  return obj as unknown as EnvelopeJSON;
}

async function wrapMasterKeyWithKEK(
  masterKeyExtractable: CryptoKey,
  kek: CryptoKey,
  aad: Uint8Array,
  extra?: { kdf: string; salt: string },
): Promise<string> {
  const subtle = getCrypto().subtle;
  const iv = randomBytes(12);
  const wrappedBuf = await subtle.wrapKey("raw", masterKeyExtractable, kek, {
    name: "AES-GCM",
    iv: asArrayBuffer(iv),
    additionalData: asArrayBuffer(aad),
  });
  const payload: EnvelopeJSON = {
    v: 1,
    iv: bytesToBase64(iv),
    ct: bytesToBase64(new Uint8Array(wrappedBuf)),
    ...(extra ? { kdf: extra.kdf, salt: extra.salt } : {}),
  };
  return JSON.stringify(payload);
}

async function unwrapMasterKeyWithKEK(
  wrappedBytes: Uint8Array,
  ivBytes: Uint8Array,
  kek: CryptoKey,
  aad: Uint8Array,
  extractable: boolean,
): Promise<CryptoKey> {
  const subtle = getCrypto().subtle;
  return await subtle.unwrapKey(
    "raw",
    asArrayBuffer(wrappedBytes),
    kek,
    {
      name: "AES-GCM",
      iv: asArrayBuffer(ivBytes),
      additionalData: asArrayBuffer(aad),
    },
    { name: "AES-GCM", length: 256 },
    extractable,
    ["encrypt", "decrypt", "wrapKey", "unwrapKey"],
  );
}

async function buildKeyVerifier(masterKey: CryptoKey): Promise<string> {
  const subtle = getCrypto().subtle;
  const iv = randomBytes(12);
  const ctBuf = await subtle.encrypt(
    {
      name: "AES-GCM",
      iv: asArrayBuffer(iv),
      additionalData: asArrayBuffer(AAD_VERIFIER),
    },
    masterKey,
    asArrayBuffer(VERIFIER_PLAINTEXT),
  );
  return JSON.stringify({
    v: 1,
    iv: bytesToBase64(iv),
    ct: bytesToBase64(new Uint8Array(ctBuf)),
  });
}

async function verifyKeyVerifier(masterKey: CryptoKey, keyVerifierRaw: string): Promise<void> {
  const subtle = getCrypto().subtle;
  const env = parseEnvelopeJSON(keyVerifierRaw, false);
  const iv = base64ToBytes(env.iv);
  const ct = base64ToBytes(env.ct);
  const plainBuf = await subtle.decrypt(
    {
      name: "AES-GCM",
      iv: asArrayBuffer(iv),
      additionalData: asArrayBuffer(AAD_VERIFIER),
    },
    masterKey,
    asArrayBuffer(ct),
  );
  const plain = new Uint8Array(plainBuf);
  if (!constantTimeEqual(plain, VERIFIER_PLAINTEXT)) {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "Key verification mismatch.");
  }
}

async function toNonExtractableMasterKey(extractableKey: CryptoKey): Promise<CryptoKey> {
  const subtle = getCrypto().subtle;
  const raw = new Uint8Array(await subtle.exportKey("raw", extractableKey));
  try {
    return await subtle.importKey(
      "raw",
      asArrayBuffer(raw),
      { name: "AES-GCM", length: 256 },
      false,
      ["encrypt", "decrypt", "wrapKey", "unwrapKey"],
    );
  } finally {
    zeroBytes(raw);
  }
}

/**
 * Initializes a brand-new Zero-Knowledge Vault in the browser:
 * generates a 256-bit Master Key, wraps it with a PBKDF2-SHA256 password KEK and
 * a 256-bit HKDF-SHA256 Recovery Key, and produces a Master-Key-bound verifier.
 */
export async function createVaultEnvelopes(
  password: string,
  options?: { vaultName?: string; iterations?: number; autoLockMinutes?: number },
): Promise<{
  masterKey: CryptoKey;
  recoveryKey: string;
  payload: CreateVaultEnvelopePayload;
}> {
  if (!password || password.length < 8) {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "Passphrase must be at least 8 characters.");
  }
  const iterations = options?.iterations ?? DEFAULT_KDF_ITERATIONS;
  if (iterations < MIN_KDF_ITERATIONS) {
    throw new VaultCryptoError("INVALID_ENVELOPE", `PBKDF2 iterations must be at least ${MIN_KDF_ITERATIONS}.`);
  }
  const subtle = getCrypto().subtle;
  const masterRaw = randomBytes(32);
  const { rawBytes: recoveryBytes, formatted: recoveryKey } = generateRecoveryKey();

  try {
    const masterExtractable = await subtle.importKey(
      "raw",
      asArrayBuffer(masterRaw),
      { name: "AES-GCM", length: 256 },
      true,
      ["encrypt", "decrypt", "wrapKey", "unwrapKey"],
    );
    const masterRuntime = await subtle.importKey(
      "raw",
      asArrayBuffer(masterRaw),
      { name: "AES-GCM", length: 256 },
      false,
      ["encrypt", "decrypt", "wrapKey", "unwrapKey"],
    );

    const kdfSaltBytes = randomBytes(16);
    const passwordKEK = await derivePasswordKEK(password, kdfSaltBytes, iterations);
    const wrappedKeyPassword = await wrapMasterKeyWithKEK(masterExtractable, passwordKEK, AAD_WRAP_PW);

    const recoverySaltBytes = randomBytes(16);
    const recoveryKEK = await deriveRecoveryKEK(recoveryBytes, recoverySaltBytes);
    const wrappedKeyRecovery = await wrapMasterKeyWithKEK(masterExtractable, recoveryKEK, AAD_WRAP_REC, {
      kdf: "HKDF-SHA256",
      salt: bytesToBase64(recoverySaltBytes),
    });

    const keyVerifier = await buildKeyVerifier(masterRuntime);

    return {
      masterKey: masterRuntime,
      recoveryKey,
      payload: {
        name: options?.vaultName?.trim() || "Personal Vault",
        kdf_algo: VAULT_KDF_ALGO,
        kdf_iterations: iterations,
        kdf_salt: bytesToBase64(kdfSaltBytes),
        wrapped_key_password: wrappedKeyPassword,
        wrapped_key_recovery: wrappedKeyRecovery,
        key_verifier: keyVerifier,
        auto_lock_minutes: options?.autoLockMinutes ?? DEFAULT_AUTO_LOCK_MINUTES,
      },
    };
  } finally {
    zeroBytes(masterRaw);
    zeroBytes(recoveryBytes);
  }
}

/**
 * Unlocks the vault Master Key using the user's passphrase and verifies key_verifier.
 */
export async function unlockVaultWithPassword(
  password: string,
  meta: VaultEnvelopeMeta,
  extractable = false,
): Promise<CryptoKey> {
  if (!password) {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "Passphrase is required.");
  }
  if (meta.kdf_algo !== VAULT_KDF_ALGO || meta.kdf_iterations < MIN_KDF_ITERATIONS) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Unsupported or unsafe KDF parameters.");
  }
  const env = parseEnvelopeJSON(meta.wrapped_key_password, false);
  const saltBytes = base64ToBytes(meta.kdf_salt);
  const ivBytes = base64ToBytes(env.iv);
  const wrappedBytes = base64ToBytes(env.ct);

  const kek = await derivePasswordKEK(password, saltBytes, meta.kdf_iterations);
  let masterKey: CryptoKey;
  try {
    masterKey = await unwrapMasterKeyWithKEK(wrappedBytes, ivBytes, kek, AAD_WRAP_PW, extractable);
  } catch {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "Incorrect vault passphrase.");
  }
  try {
    await verifyKeyVerifier(masterKey, meta.key_verifier);
  } catch {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "Vault key verification failed.");
  }
  return masterKey;
}

/**
 * Unlocks the vault Master Key using the one-time Recovery Key and verifies key_verifier.
 */
export async function unlockVaultWithRecoveryKey(
  recoveryKey: string,
  meta: VaultEnvelopeMeta,
  extractable = false,
): Promise<CryptoKey> {
  const recoveryBytes = parseRecoveryKey(recoveryKey);
  try {
    const env = parseEnvelopeJSON(meta.wrapped_key_recovery, true);
    if (env.kdf !== "HKDF-SHA256" || !env.salt) {
      throw new VaultCryptoError("INVALID_ENVELOPE", "Unsupported recovery KDF.");
    }
    const saltBytes = base64ToBytes(env.salt);
    const ivBytes = base64ToBytes(env.iv);
    const wrappedBytes = base64ToBytes(env.ct);

    const kek = await deriveRecoveryKEK(recoveryBytes, saltBytes);
    let masterKey: CryptoKey;
    try {
      masterKey = await unwrapMasterKeyWithKEK(wrappedBytes, ivBytes, kek, AAD_WRAP_REC, extractable);
    } catch {
      throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Invalid recovery key.");
    }
    try {
      await verifyKeyVerifier(masterKey, meta.key_verifier);
    } catch {
      throw new VaultCryptoError("INVALID_RECOVERY_KEY", "Recovery key verification failed.");
    }
    return masterKey;
  } finally {
    zeroBytes(recoveryBytes);
  }
}

async function rewrapWithNewPassword(
  masterExtractable: CryptoKey,
  newPassword: string,
  iterations = DEFAULT_KDF_ITERATIONS,
): Promise<{ masterKey: CryptoKey; keyUpdatePayload: VaultKeyRotationPayload }> {
  if (!newPassword || newPassword.length < 8) {
    throw new VaultCryptoError("INVALID_PASSPHRASE", "New passphrase must be at least 8 characters.");
  }
  if (iterations < MIN_KDF_ITERATIONS) {
    throw new VaultCryptoError("INVALID_ENVELOPE", `PBKDF2 iterations must be at least ${MIN_KDF_ITERATIONS}.`);
  }
  const newSalt = randomBytes(16);
  const newKEK = await derivePasswordKEK(newPassword, newSalt, iterations);
  const newWrapped = await wrapMasterKeyWithKEK(masterExtractable, newKEK, AAD_WRAP_PW);
  const runtimeKey = await toNonExtractableMasterKey(masterExtractable);
  return {
    masterKey: runtimeKey,
    keyUpdatePayload: {
      kdf_algo: VAULT_KDF_ALGO,
      kdf_iterations: iterations,
      kdf_salt: bytesToBase64(newSalt),
      wrapped_key_password: newWrapped,
    },
  };
}

export async function changeVaultPassword(
  currentPassword: string,
  newPassword: string,
  meta: VaultEnvelopeMeta,
  iterations = DEFAULT_KDF_ITERATIONS,
): Promise<{ masterKey: CryptoKey; keyUpdatePayload: VaultKeyRotationPayload }> {
  const masterExtractable = await unlockVaultWithPassword(currentPassword, meta, true);
  return rewrapWithNewPassword(masterExtractable, newPassword, iterations);
}

export async function resetVaultPasswordWithRecoveryKey(
  recoveryKey: string,
  newPassword: string,
  meta: VaultEnvelopeMeta,
  iterations = DEFAULT_KDF_ITERATIONS,
): Promise<{ masterKey: CryptoKey; keyUpdatePayload: VaultKeyRotationPayload }> {
  const masterExtractable = await unlockVaultWithRecoveryKey(recoveryKey, meta, true);
  return rewrapWithNewPassword(masterExtractable, newPassword, iterations);
}

/**
 * Encrypts item metadata JSON ({name, mime, ext, origSize}) with Master Key (AES-256-GCM).
 */
export async function encryptVaultMeta(masterKey: CryptoKey, meta: VaultItemPlainMeta): Promise<string> {
  const subtle = getCrypto().subtle;
  const cleanName = (meta.name || "").trim();
  if (!cleanName) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Item name is required.");
  }
  const normalized: VaultItemPlainMeta = {
    name: cleanName,
    ...(meta.mime ? { mime: meta.mime } : {}),
    ...(meta.ext ? { ext: meta.ext } : {}),
    ...(meta.origSize !== undefined ? { origSize: meta.origSize } : {}),
  };
  const iv = randomBytes(12);
  const plainBytes = textEncoder.encode(JSON.stringify(normalized));
  const ctBuf = await subtle.encrypt(
    {
      name: "AES-GCM",
      iv: asArrayBuffer(iv),
      additionalData: asArrayBuffer(AAD_META),
    },
    masterKey,
    asArrayBuffer(plainBytes),
  );
  return JSON.stringify({
    v: 1,
    iv: bytesToBase64(iv),
    ct: bytesToBase64(new Uint8Array(ctBuf)),
  });
}

/**
 * Decrypts item metadata JSON envelope using the in-memory Master Key.
 */
export async function decryptVaultMeta(masterKey: CryptoKey, encryptedMetaStr: string): Promise<VaultItemPlainMeta> {
  const subtle = getCrypto().subtle;
  const env = parseEnvelopeJSON(encryptedMetaStr, false);
  const iv = base64ToBytes(env.iv);
  const ct = base64ToBytes(env.ct);
  let plainBuf: ArrayBuffer;
  try {
    plainBuf = await subtle.decrypt(
      {
        name: "AES-GCM",
        iv: asArrayBuffer(iv),
        additionalData: asArrayBuffer(AAD_META),
      },
      masterKey,
      asArrayBuffer(ct),
    );
  } catch {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Failed to decrypt item metadata.");
  }
  let obj: unknown;
  try {
    obj = JSON.parse(textDecoder.decode(new Uint8Array(plainBuf)));
  } catch {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Decrypted metadata is not valid JSON.");
  }
  if (!obj || typeof obj !== "object" || typeof (obj as VaultItemPlainMeta).name !== "string") {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Decrypted metadata lacks item name.");
  }
  return obj as VaultItemPlainMeta;
}

function writeUInt64BE(view: DataView, offset: number, val: number): void {
  const hi = Math.floor(val / 0x100000000);
  const lo = val >>> 0;
  view.setUint32(offset, hi, false);
  view.setUint32(offset + 4, lo, false);
}

function readUInt64BE(view: DataView, offset: number): number {
  const hi = view.getUint32(offset, false);
  const lo = view.getUint32(offset + 4, false);
  const combined = hi * 0x100000000 + lo;
  if (!Number.isSafeInteger(combined)) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "PNV1 plainSize exceeds JS safe integer range.");
  }
  return combined;
}

function makeChunkIV(fileIdNonce: Uint8Array, chunkIndex: number): Uint8Array {
  const iv = new Uint8Array(12);
  iv.set(fileIdNonce.subarray(0, 4), 0);
  const view = new DataView(iv.buffer, iv.byteOffset, iv.byteLength);
  writeUInt64BE(view, 4, chunkIndex);
  return iv;
}

function makeChunkAAD(fileIdNonce: Uint8Array, chunkIndex: number, isFinal: boolean): Uint8Array {
  // 4 ("PNV1") + 16 (fileIdNonce) + 8 (chunkIndex u64BE) + 1 (isFinal) = 29 bytes
  const aad = new Uint8Array(29);
  aad.set(textEncoder.encode(PNV1_MAGIC), 0);
  aad.set(fileIdNonce, 4);
  const view = new DataView(aad.buffer, aad.byteOffset, aad.byteLength);
  writeUInt64BE(view, 20, chunkIndex);
  aad[28] = isFinal ? 1 : 0;
  return aad;
}

/**
 * Encrypts a File / Blob / Uint8Array into the versioned PNV1 chunked AES-256-GCM container:
 *   Header (92B): "PNV1"(4) | chunkSize(u32BE) | plainSize(u64BE) | fileIdNonce(16) | wrapIV(12) | wrappedDEK(48)
 *   Body: totalChunks chunks, each encrypted with per-file DEK, deterministic IV, and chunkIndex+isFinal AAD.
 */
export async function encryptFilePNV1(
  masterKey: CryptoKey,
  input: Blob | Uint8Array,
  options?: { chunkSize?: number; onProgress?: (processed: number, total: number) => void },
): Promise<Blob> {
  const subtle = getCrypto().subtle;
  const chunkSize = options?.chunkSize ?? PNV1_DEFAULT_CHUNK_SIZE;
  if (!Number.isInteger(chunkSize) || chunkSize < PNV1_MIN_CHUNK_SIZE || chunkSize > PNV1_MAX_CHUNK_SIZE) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Invalid PNV1 chunk size.");
  }

  const plainSize = input instanceof Uint8Array ? input.byteLength : input.size;
  const fileIdNonce = randomBytes(16);
  const wrapIV = randomBytes(12);

  // Per-file random 256-bit DEK
  const dek = await subtle.generateKey({ name: "AES-GCM", length: 256 }, true, ["encrypt", "decrypt"]);

  // Header prefix (bytes 0..31) is bound as AAD for wrappedDEK so chunkSize, plainSize, and nonce cannot be tampered.
  const headerPrefix = new Uint8Array(32);
  headerPrefix.set(textEncoder.encode(PNV1_MAGIC), 0);
  const prefixView = new DataView(headerPrefix.buffer);
  prefixView.setUint32(4, chunkSize, false);
  writeUInt64BE(prefixView, 8, plainSize);
  headerPrefix.set(fileIdNonce, 16);

  const wrappedDEKBuf = await subtle.wrapKey("raw", dek, masterKey, {
    name: "AES-GCM",
    iv: asArrayBuffer(wrapIV),
    additionalData: asArrayBuffer(headerPrefix),
  });
  const wrappedDEK = new Uint8Array(wrappedDEKBuf);
  if (wrappedDEK.byteLength !== 48) {
    throw new VaultCryptoError("INVALID_ENVELOPE", "Unexpected wrapped DEK length.");
  }

  const header = new Uint8Array(PNV1_HEADER_SIZE);
  header.set(headerPrefix, 0);
  header.set(wrapIV, 32);
  header.set(wrappedDEK, 44);

  const totalChunks = plainSize === 0 ? 1 : Math.ceil(plainSize / chunkSize);
  const parts: BlobPart[] = [asArrayBuffer(header)];

  let offset = 0;
  for (let i = 0; i < totalChunks; i++) {
    const end = plainSize === 0 ? 0 : Math.min(offset + chunkSize, plainSize);
    let plainChunk: Uint8Array;
    if (input instanceof Uint8Array) {
      plainChunk = input.subarray(offset, end);
    } else {
      const ab = await input.slice(offset, end).arrayBuffer();
      plainChunk = new Uint8Array(ab);
    }
    const isFinal = i === totalChunks - 1;
    const iv = makeChunkIV(fileIdNonce, i);
    const aad = makeChunkAAD(fileIdNonce, i, isFinal);
    const ctBuf = await subtle.encrypt(
      {
        name: "AES-GCM",
        iv: asArrayBuffer(iv),
        additionalData: asArrayBuffer(aad),
      },
      dek,
      asArrayBuffer(plainChunk),
    );
    parts.push(ctBuf);
    offset = end;
    options?.onProgress?.(offset, plainSize);
  }

  return new Blob(parts, { type: "application/octet-stream" });
}

/**
 * Decrypts and authenticates a PNV1 ciphertext Blob / ArrayBuffer / Uint8Array.
 * Rejects any header tampering, byte flips, chunk swaps, truncation, or trailing appended data.
 */
export async function decryptFilePNV1(
  masterKey: CryptoKey,
  encryptedInput: Blob | ArrayBuffer | Uint8Array,
  options?: { mime?: string; onProgress?: (processed: number, total: number) => void },
): Promise<Blob> {
  const subtle = getCrypto().subtle;
  const blob: Blob =
    encryptedInput instanceof Blob
      ? encryptedInput
      : new Blob([encryptedInput instanceof Uint8Array ? asArrayBuffer(encryptedInput) : encryptedInput]);

  if (blob.size < PNV1_HEADER_SIZE) {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Encrypted PNV1 payload is truncated.");
  }

  const header = new Uint8Array(await blob.slice(0, PNV1_HEADER_SIZE).arrayBuffer());
  const magic = String.fromCharCode(header[0], header[1], header[2], header[3]);
  if (magic !== PNV1_MAGIC) {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Invalid PNV1 magic header.");
  }

  const headerView = new DataView(header.buffer, header.byteOffset, header.byteLength);
  const chunkSize = headerView.getUint32(4, false);
  if (chunkSize < PNV1_MIN_CHUNK_SIZE || chunkSize > PNV1_MAX_CHUNK_SIZE) {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Invalid PNV1 chunk size.");
  }
  const plainSize = readUInt64BE(headerView, 8);
  const fileIdNonce = header.subarray(16, 32);
  const wrapIV = header.subarray(32, 44);
  const wrappedDEK = header.subarray(44, 92);
  const headerPrefix = header.subarray(0, 32);

  const totalChunks = plainSize === 0 ? 1 : Math.ceil(plainSize / chunkSize);
  const expectedTotalCipherBytes = PNV1_HEADER_SIZE + plainSize + totalChunks * PNV1_TAG_SIZE;
  if (blob.size !== expectedTotalCipherBytes) {
    throw new VaultCryptoError(
      "CORRUPT_OR_TAMPERED",
      "Encrypted payload size mismatch (truncated or modified container).",
    );
  }

  let dek: CryptoKey;
  try {
    dek = await subtle.unwrapKey(
      "raw",
      asArrayBuffer(wrappedDEK),
      masterKey,
      {
        name: "AES-GCM",
        iv: asArrayBuffer(wrapIV),
        additionalData: asArrayBuffer(headerPrefix),
      },
      { name: "AES-GCM", length: 256 },
      false,
      ["decrypt"],
    );
  } catch {
    throw new VaultCryptoError("CORRUPT_OR_TAMPERED", "Failed to unwrap file DEK (wrong key or tampered header).");
  }

  const plainParts: BlobPart[] = [];
  let cipherOffset = PNV1_HEADER_SIZE;
  let plainOffset = 0;

  for (let i = 0; i < totalChunks; i++) {
    const expectedPlainLen =
      plainSize === 0 ? 0 : Math.min(chunkSize, plainSize - i * chunkSize);
    const expectedCipherLen = expectedPlainLen + PNV1_TAG_SIZE;
    const cipherChunkBuf = await blob.slice(cipherOffset, cipherOffset + expectedCipherLen).arrayBuffer();
    if (cipherChunkBuf.byteLength !== expectedCipherLen) {
      throw new VaultCryptoError("CORRUPT_OR_TAMPERED", `Chunk ${i} is truncated.`);
    }

    const isFinal = i === totalChunks - 1;
    const iv = makeChunkIV(fileIdNonce, i);
    const aad = makeChunkAAD(fileIdNonce, i, isFinal);
    let plainChunkBuf: ArrayBuffer;
    try {
      plainChunkBuf = await subtle.decrypt(
        {
          name: "AES-GCM",
          iv: asArrayBuffer(iv),
          additionalData: asArrayBuffer(aad),
        },
        dek,
        cipherChunkBuf,
      );
    } catch {
      throw new VaultCryptoError("CORRUPT_OR_TAMPERED", `Chunk ${i} failed AES-GCM authentication.`);
    }
    if (plainChunkBuf.byteLength !== expectedPlainLen) {
      throw new VaultCryptoError("CORRUPT_OR_TAMPERED", `Chunk ${i} plaintext size mismatch.`);
    }

    if (expectedPlainLen > 0) {
      plainParts.push(plainChunkBuf);
    }
    cipherOffset += expectedCipherLen;
    plainOffset += expectedPlainLen;
    options?.onProgress?.(plainOffset, plainSize);
  }

  return new Blob(plainParts, { type: options?.mime || "application/octet-stream" });
}
