import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import ts from "typescript";

function loadTsModule(relPath) {
  const fullPath = path.resolve(process.cwd(), relPath);
  const source = fs.readFileSync(fullPath, "utf8");
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
    },
  });
  const mod = { exports: {} };
  vm.runInNewContext(outputText, {
    module: mod,
    exports: mod.exports,
    require: () => {
      throw new Error("Unexpected require in zero-dependency qrCode.ts");
    },
    TextEncoder,
    Uint8Array,
    RangeError,
    Error,
    Math,
    Array,
  });
  return mod.exports;
}

const qr = loadTsModule("assets/src/util/qrCode.ts");

function assertFinderPattern(matrix, topLeftX, topLeftY) {
  const expected = [
    [1, 1, 1, 1, 1, 1, 1],
    [1, 0, 0, 0, 0, 0, 1],
    [1, 0, 1, 1, 1, 0, 1],
    [1, 0, 1, 1, 1, 0, 1],
    [1, 0, 1, 1, 1, 0, 1],
    [1, 0, 0, 0, 0, 0, 1],
    [1, 1, 1, 1, 1, 1, 1],
  ];
  for (let r = 0; r < 7; r++) {
    for (let c = 0; c < 7; c++) {
      assert.equal(
        matrix[topLeftY + r][topLeftX + c],
        expected[r][c] === 1,
        `finder mismatch at (${topLeftX + c}, ${topLeftY + r})`,
      );
    }
  }
}

test("encodeQrCode auto-selects versions 1 through 10 with valid matrix sizes and patterns", () => {
  const samples = [
    { text: "https://a.co/1", expectVersion: 1, expectSize: 21 },
    { text: "https://ex.co/s/abc123", expectVersion: 2, expectSize: 25 },
    { text: "https://drive.example.com/s/9xK2mP7q/pass", expectVersion: 3, expectSize: 29 },
    { text: "https://drive.example.com/s/" + "a".repeat(26), expectVersion: 4, expectSize: 33 },
    { text: "https://drive.example.com/s/" + "b".repeat(50), expectVersion: 5, expectSize: 37 },
    { text: "https://drive.example.com/s/" + "c".repeat(70), expectVersion: 6, expectSize: 41 },
    { text: "https://drive.example.com/s/" + "d".repeat(90), expectVersion: 7, expectSize: 45 },
    { text: "https://drive.example.com/s/" + "e".repeat(120), expectVersion: 8, expectSize: 49 },
    { text: "https://drive.example.com/s/" + "f".repeat(145), expectVersion: 9, expectSize: 53 },
    { text: "https://drive.example.com/s/" + "g".repeat(175), expectVersion: 10, expectSize: 57 },
  ];

  for (const s of samples) {
    const res = qr.encodeQrCode(s.text);
    assert.equal(res.version, s.expectVersion, `version mismatch for len=${s.text.length}`);
    assert.equal(res.size, s.expectSize);
    assert.equal(res.matrix.length, s.expectSize);
    assert.equal(res.matrix[0].length, s.expectSize);

    // Three 7x7 finder patterns
    assertFinderPattern(res.matrix, 0, 0);
    assertFinderPattern(res.matrix, res.size - 7, 0);
    assertFinderPattern(res.matrix, 0, res.size - 7);

    // Dark module at (x=8, y=4*V+9)
    assert.equal(res.matrix[4 * res.version + 9][8], true);

    // Timing patterns on row 6 and col 6 between separators
    for (let i = 8; i < res.size - 8; i++) {
      assert.equal(res.matrix[6][i], i % 2 === 0);
      assert.equal(res.matrix[i][6], i % 2 === 0);
    }

    // Format info consistency between copy 1 and expected BCH bits
    const fmtBits = qr.computeFormatInfoBits(res.mask);
    for (let i = 0; i <= 5; i++) {
      assert.equal(res.matrix[i][8], ((fmtBits >>> i) & 1) === 1);
    }
    assert.equal(res.matrix[7][8], ((fmtBits >>> 6) & 1) === 1);
    assert.equal(res.matrix[8][8], ((fmtBits >>> 7) & 1) === 1);
    assert.equal(res.matrix[8][7], ((fmtBits >>> 8) & 1) === 1);
    for (let i = 9; i < 15; i++) {
      assert.equal(res.matrix[8][14 - i], ((fmtBits >>> i) & 1) === 1);
    }

    // Second copy format info matches
    for (let i = 0; i < 8; i++) {
      assert.equal(res.matrix[8][res.size - 1 - i], ((fmtBits >>> i) & 1) === 1);
    }
    for (let i = 8; i < 15; i++) {
      assert.equal(res.matrix[res.size - 15 + i][8], ((fmtBits >>> i) & 1) === 1);
    }

    // Version info BCH consistency for V7-V10
    if (res.version >= 7) {
      const vBits = qr.computeVersionInfoBits(res.version);
      for (let i = 0; i < 18; i++) {
        const expected = ((vBits >>> i) & 1) === 1;
        const a = res.size - 11 + (i % 3);
        const b = Math.floor(i / 3);
        assert.equal(res.matrix[b][a], expected);
        assert.equal(res.matrix[a][b], expected);
      }
    }
  }
});

test("encodeQrCode handles UTF-8 share links and rejects empty or oversized input", () => {
  const utf8Res = qr.encodeQrCode("https://drive.example.com/s/分享链接/测试");
  assert.ok(utf8Res.version >= 1 && utf8Res.version <= 10);
  assert.ok(utf8Res.byteLength > 30);

  const svg = qr.qrMatrixToSvg(utf8Res.matrix, { quietZone: 2, title: "Share <QR>" });
  assert.ok(svg.startsWith("<svg "));
  assert.ok(svg.includes("viewBox="));
  assert.ok(svg.includes("Share &lt;QR&gt;"));
  assert.ok(svg.includes("<path d=\"M"));

  assert.throws(() => qr.encodeQrCode(""), /non-empty/);
  assert.throws(() => qr.encodeQrCode("x".repeat(qr.QR_MAX_BYTE_LENGTH + 1)), RangeError);
});
