import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import ts from "typescript";

function loadTsExports(relPath) {
  const fullPath = path.resolve(relPath);
  const src = fs.readFileSync(fullPath, "utf8");
  const transpiled = ts.transpileModule(src, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2020,
    },
    fileName: fullPath,
  }).outputText;

  const mod = { exports: {} };
  const fn = new Function("exports", "require", "module", transpiled);
  fn(mod.exports, () => ({}), mod);
  return mod.exports;
}

const cryptoMod = loadTsExports("assets/src/component/Pages/Vault/vaultCrypto.ts");
const {
  VAULT_KDF_ALGO,
  MIN_KDF_ITERATIONS,
  PNV1_HEADER_SIZE,
  PNV1_TAG_SIZE,
  generateRecoveryKey,
  parseRecoveryKey,
  formatRecoveryKeyTxt,
  evaluatePassphraseStrength,
  createVaultEnvelopes,
  unlockVaultWithPassword,
  unlockVaultWithRecoveryKey,
  changeVaultPassword,
  resetVaultPasswordWithRecoveryKey,
  encryptVaultMeta,
  decryptVaultMeta,
  encryptFilePNV1,
  decryptFilePNV1,
} = cryptoMod;

test("Recovery key generates true 256-bit entropy and normalizes flexibly", () => {
  const rec = generateRecoveryKey();
  assert.equal(rec.rawBytes.byteLength, 32);
  assert.ok(rec.formatted.startsWith("PNVK-"));

  // Round-trip exact
  const parsed = parseRecoveryKey(rec.formatted);
  assert.deepEqual(parsed, rec.rawBytes);

  // Lowercase with extra whitespace and without hyphens
  const messy = "  " + rec.formatted.toLowerCase().replace(/-/g, " ") + "  ";
  assert.deepEqual(parseRecoveryKey(messy), rec.rawBytes);

  // Invalid inputs reject cleanly
  assert.throws(() => parseRecoveryKey("PNVK-SHORT"), /length/i);
  assert.throws(() => parseRecoveryKey(rec.formatted.slice(0, -1) + "1"), /character|length/i);

  const txt = formatRecoveryKeyTxt({ recoveryKey: rec.formatted, vaultName: "My Secrets" });
  assert.ok(txt.includes(rec.formatted));
  assert.ok(txt.includes("My Secrets"));
  assert.ok(txt.includes("256-bit"));

  assert.equal(evaluatePassphraseStrength("").lengthOk, false);
  assert.equal(evaluatePassphraseStrength("short").lengthOk, false);
  assert.equal(evaluatePassphraseStrength("Correct-Horse-Battery-99!").label, "strong");
});

test("Vault creation, unlock, key_verifier check, passphrase change, and Recovery Key reset", async () => {
  const pass1 = "Initial-Strong-Pass-42!";
  const pass2 = "Rotated-Passphrase-88#";
  const pass3 = "Recovered-Passphrase-99$";

  const created = await createVaultEnvelopes(pass1, { vaultName: "Work Vault" });
  assert.equal(created.payload.kdf_algo, VAULT_KDF_ALGO);
  assert.ok(created.payload.kdf_iterations >= MIN_KDF_ITERATIONS);
  assert.ok(created.recoveryKey.startsWith("PNVK-"));

  // Encrypt sample metadata + file under initial Master Key
  const sampleMeta = { name: "财务报表-2026.pdf", mime: "application/pdf", ext: "pdf", origSize: 1234 };
  const encMeta = await encryptVaultMeta(created.masterKey, sampleMeta);
  assert.ok(!encMeta.includes("财务报表"), "encrypted_meta must never expose plaintext filename");

  const samplePlain = new TextEncoder().encode("Top secret balance sheet bytes — 保密测试");
  const encBlob = await encryptFilePNV1(created.masterKey, samplePlain, { chunkSize: 4096 });

  // Wrong passphrase MUST fail
  await assert.rejects(
    () => unlockVaultWithPassword("wrong-passphrase-123", created.payload),
    /incorrect|verification|passphrase/i,
  );

  // Tampered key_verifier MUST fail even with right passphrase
  const tamperedMeta = {
    ...created.payload,
    key_verifier: JSON.stringify({
      ...JSON.parse(created.payload.key_verifier),
      ct: Buffer.from(new Uint8Array(32).fill(7)).toString("base64"),
    }),
  };
  await assert.rejects(() => unlockVaultWithPassword(pass1, tamperedMeta), /verification|passphrase/i);

  // Correct passphrase unlocks and decrypts metadata + file
  const unlocked1 = await unlockVaultWithPassword(pass1, created.payload);
  assert.equal(unlocked1.extractable, false, "runtime masterKey must stay non-extractable");
  const decMeta1 = await decryptVaultMeta(unlocked1, encMeta);
  assert.deepEqual(decMeta1, sampleMeta);
  const decBytes1 = new Uint8Array(await (await decryptFilePNV1(unlocked1, encBlob)).arrayBuffer());
  assert.deepEqual(decBytes1, samplePlain);

  // Change passphrase: wrong current passphrase rejected
  await assert.rejects(() => changeVaultPassword("bad-current-pw", pass2, created.payload), /incorrect|passphrase/i);

  // Change passphrase: rotates salt & wrapped_key_password while preserving same Master Key & Recovery Key
  const rotated = await changeVaultPassword(pass1, pass2, created.payload);
  assert.notEqual(rotated.keyUpdatePayload.kdf_salt, created.payload.kdf_salt);
  const metaAfterChange = { ...created.payload, ...rotated.keyUpdatePayload };

  await assert.rejects(() => unlockVaultWithPassword(pass1, metaAfterChange), /incorrect|passphrase/i);
  const unlocked2 = await unlockVaultWithPassword(pass2, metaAfterChange);
  assert.deepEqual(await decryptVaultMeta(unlocked2, encMeta), sampleMeta);

  // Recovery Key STILL unlocks and allows resetting passphrase after salt rotation!
  const unlockedByRec = await unlockVaultWithRecoveryKey(created.recoveryKey, metaAfterChange);
  assert.deepEqual(await decryptVaultMeta(unlockedByRec, encMeta), sampleMeta);

  const reset = await resetVaultPasswordWithRecoveryKey(created.recoveryKey, pass3, metaAfterChange);
  const metaAfterReset = { ...metaAfterChange, ...reset.keyUpdatePayload };
  await assert.rejects(() => unlockVaultWithPassword(pass2, metaAfterReset), /incorrect|passphrase/i);
  const unlocked3 = await unlockVaultWithPassword(pass3, metaAfterReset);
  const decBytes3 = new Uint8Array(await (await decryptFilePNV1(unlocked3, encBlob)).arrayBuffer());
  assert.deepEqual(decBytes3, samplePlain);
});

test("PNV1 multi-chunk encryption/decryption handles empty, exact, and unaligned sizes and blocks all tampering", async () => {
  const { masterKey } = await createVaultEnvelopes("Chunk-Test-Pass-2026!");
  const { masterKey: otherMasterKey } = await createVaultEnvelopes("Different-Vault-Pass-2026!");

  // 1. Empty 0-byte file
  const emptyEnc = await encryptFilePNV1(masterKey, new Uint8Array(0), { chunkSize: 4096 });
  assert.equal(emptyEnc.size, PNV1_HEADER_SIZE + PNV1_TAG_SIZE);
  const emptyDec = new Uint8Array(await (await decryptFilePNV1(masterKey, emptyEnc)).arrayBuffer());
  assert.equal(emptyDec.byteLength, 0);

  // 2. Multi-chunk file (exact 2 chunks of 4096 bytes = 8192 bytes, plus unaligned 10_503 bytes = 3 chunks)
  const exactPlain = new Uint8Array(8192);
  for (let i = 0; i < exactPlain.length; i++) exactPlain[i] = (i * 31 + 7) & 0xff;
  const exactEnc = await encryptFilePNV1(masterKey, exactPlain, { chunkSize: 4096 });
  const exactBytes = new Uint8Array(await exactEnc.arrayBuffer());

  const unalignedPlain = new Uint8Array(10_503);
  for (let i = 0; i < unalignedPlain.length; i++) unalignedPlain[i] = (i * 17 + 3) & 0xff;
  let lastProgress = 0;
  const unalignedEnc = await encryptFilePNV1(masterKey, unalignedPlain, {
    chunkSize: 4096,
    onProgress: (done, total) => {
      assert.equal(total, unalignedPlain.length);
      assert.ok(done >= lastProgress);
      lastProgress = done;
    },
  });
  assert.equal(lastProgress, unalignedPlain.length);
  const unalignedDec = new Uint8Array(await (await decryptFilePNV1(masterKey, unalignedEnc)).arrayBuffer());
  assert.deepEqual(unalignedDec, unalignedPlain);

  // 3. Different Master Key MUST fail
  await assert.rejects(() => decryptFilePNV1(otherMasterKey, exactBytes), /failed to unwrap|wrong key/i);

  // 4. Flip 1 byte at multiple positions (magic, header plainSize, wrappedDEK, chunk0 body, chunk1 tag) -> MUST fail!
  for (const offset of [0, 10, 50, PNV1_HEADER_SIZE + 5, exactBytes.length - 1]) {
    const mutated = new Uint8Array(exactBytes);
    mutated[offset] ^= 0x01;
    await assert.rejects(
      () => decryptFilePNV1(masterKey, mutated),
      /header|unwrap|authentication|truncated|mismatch/i,
      `1-byte flip at offset ${offset} was not rejected!`,
    );
  }

  // 5. Swap chunk 0 and chunk 1 (both are exact 4096 + 16 = 4112 bytes!) -> MUST fail via chunkIndex & isFinal AAD!
  const chunkCipherLen = 4096 + PNV1_TAG_SIZE;
  const swapped = new Uint8Array(exactBytes);
  const c0 = exactBytes.slice(PNV1_HEADER_SIZE, PNV1_HEADER_SIZE + chunkCipherLen);
  const c1 = exactBytes.slice(PNV1_HEADER_SIZE + chunkCipherLen, PNV1_HEADER_SIZE + 2 * chunkCipherLen);
  swapped.set(c1, PNV1_HEADER_SIZE);
  swapped.set(c0, PNV1_HEADER_SIZE + chunkCipherLen);
  await assert.rejects(
    () => decryptFilePNV1(masterKey, swapped),
    /authentication/i,
    "chunk reordering was not rejected!",
  );

  // 6. Truncate 1 byte or append 1 byte -> MUST fail!
  await assert.rejects(() => decryptFilePNV1(masterKey, exactBytes.slice(0, -1)), /size mismatch|truncated/i);
  const extended = new Uint8Array(exactBytes.length + 1);
  extended.set(exactBytes, 0);
  await assert.rejects(() => decryptFilePNV1(masterKey, extended), /size mismatch/i);
});
