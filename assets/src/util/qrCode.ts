/**
 * Zero-dependency QR Code Model 2 encoder (Byte mode, Error Correction Level M, Versions 1–10).
 * Implements ISO/IEC 18004: GF(256) Reed-Solomon EC, block interleaving, alignment/timing/finder/
 * dark-module/format/version patterns, all 8 masks with 4 penalty evaluations, and SVG export.
 */

export type QrMatrix = boolean[][];

export interface QrCodeResult {
  version: number;
  size: number;
  mask: number;
  matrix: QrMatrix;
  byteLength: number;
}

export interface QrSvgOptions {
  quietZone?: number;
  moduleColor?: string;
  backgroundColor?: string;
  sizePx?: number;
  radius?: number;
  title?: string;
}

interface VersionSpec {
  version: number;
  dataCodewords: number;
  ecPerBlock: number;
  g1Blocks: number;
  g1DataCW: number;
  g2Blocks: number;
  g2DataCW: number;
  alignment: number[];
  maxBytes: number;
}

// ISO/IEC 18004 Table 9 (EC Level M) & Table E.1 (Alignment Pattern Centers), Versions 1–10.
const VERSION_SPECS_M: readonly VersionSpec[] = [
  { version: 1, dataCodewords: 16, ecPerBlock: 10, g1Blocks: 1, g1DataCW: 16, g2Blocks: 0, g2DataCW: 0, alignment: [], maxBytes: 14 },
  { version: 2, dataCodewords: 28, ecPerBlock: 16, g1Blocks: 1, g1DataCW: 28, g2Blocks: 0, g2DataCW: 0, alignment: [6, 18], maxBytes: 26 },
  { version: 3, dataCodewords: 44, ecPerBlock: 26, g1Blocks: 1, g1DataCW: 44, g2Blocks: 0, g2DataCW: 0, alignment: [6, 22], maxBytes: 42 },
  { version: 4, dataCodewords: 64, ecPerBlock: 18, g1Blocks: 2, g1DataCW: 32, g2Blocks: 0, g2DataCW: 0, alignment: [6, 26], maxBytes: 62 },
  { version: 5, dataCodewords: 86, ecPerBlock: 24, g1Blocks: 2, g1DataCW: 43, g2Blocks: 0, g2DataCW: 0, alignment: [6, 30], maxBytes: 84 },
  { version: 6, dataCodewords: 108, ecPerBlock: 16, g1Blocks: 4, g1DataCW: 27, g2Blocks: 0, g2DataCW: 0, alignment: [6, 34], maxBytes: 106 },
  { version: 7, dataCodewords: 124, ecPerBlock: 18, g1Blocks: 4, g1DataCW: 31, g2Blocks: 0, g2DataCW: 0, alignment: [6, 22, 38], maxBytes: 122 },
  { version: 8, dataCodewords: 154, ecPerBlock: 22, g1Blocks: 2, g1DataCW: 38, g2Blocks: 2, g2DataCW: 39, alignment: [6, 24, 42], maxBytes: 152 },
  { version: 9, dataCodewords: 182, ecPerBlock: 22, g1Blocks: 3, g1DataCW: 36, g2Blocks: 2, g2DataCW: 37, alignment: [6, 26, 46], maxBytes: 180 },
  { version: 10, dataCodewords: 216, ecPerBlock: 26, g1Blocks: 4, g1DataCW: 43, g2Blocks: 1, g2DataCW: 44, alignment: [6, 28, 50], maxBytes: 213 },
];

export const QR_MAX_BYTE_LENGTH = VERSION_SPECS_M[VERSION_SPECS_M.length - 1].maxBytes;
const EC_FORMAT_BITS_M = 0; // ISO/IEC 18004: Level M = 0b00

// Precompute GF(256) exp/log tables with primitive polynomial 0x11d.
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) {
      x ^= 0x11d;
    }
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255];
  }
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const root = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], root);
    }
    poly = next;
  }
  return poly;
}

function rsComputeRemainder(data: Uint8Array, ecCount: number): Uint8Array {
  const gen = rsGeneratorPoly(ecCount);
  const rem = new Uint8Array(ecCount);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[ecCount - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecCount; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

export function computeFormatInfoBits(mask: number, ecBits = EC_FORMAT_BITS_M): number {
  const data = ((ecBits & 0x03) << 3) | (mask & 0x07);
  let rem = data;
  for (let i = 0; i < 10; i++) {
    rem = (rem << 1) ^ (((rem >>> 9) & 1) * 0x537);
  }
  return ((data << 10) | (rem & 0x3ff)) ^ 0x5412;
}

export function computeVersionInfoBits(version: number): number {
  let rem = version;
  for (let i = 0; i < 12; i++) {
    rem = (rem << 1) ^ (((rem >>> 11) & 1) * 0x1f25);
  }
  return (version << 12) | (rem & 0xfff);
}

function utf8Encode(text: string): Uint8Array {
  return new TextEncoder().encode(text);
}

function selectVersion(byteLength: number): VersionSpec {
  for (const spec of VERSION_SPECS_M) {
    if (byteLength <= spec.maxBytes) {
      return spec;
    }
  }
  throw new RangeError(`Text length (${byteLength} UTF-8 bytes) exceeds QR Version 10 Level M capacity (${QR_MAX_BYTE_LENGTH} bytes).`);
}

function appendBits(target: number[], value: number, bitLen: number): void {
  for (let i = bitLen - 1; i >= 0; i--) {
    target.push((value >>> i) & 1);
  }
}

function buildDataCodewords(bytes: Uint8Array, spec: VersionSpec): Uint8Array {
  const bits: number[] = [];
  // Mode indicator for Byte mode: 0100
  appendBits(bits, 0b0100, 4);
  // Character count indicator: 8 bits for V1-V9, 16 bits for V10
  const countBits = spec.version <= 9 ? 8 : 16;
  appendBits(bits, bytes.length, countBits);
  for (let i = 0; i < bytes.length; i++) {
    appendBits(bits, bytes[i], 8);
  }

  const capacityBits = spec.dataCodewords * 8;
  // Terminator (up to 4 zero bits)
  const terminatorLen = Math.min(4, capacityBits - bits.length);
  appendBits(bits, 0, terminatorLen);
  // Pad to byte boundary
  while (bits.length % 8 !== 0) {
    bits.push(0);
  }

  const out = new Uint8Array(spec.dataCodewords);
  const byteCount = bits.length / 8;
  for (let i = 0; i < byteCount; i++) {
    let b = 0;
    for (let j = 0; j < 8; j++) {
      b = (b << 1) | bits[i * 8 + j];
    }
    out[i] = b;
  }

  // Pad remaining codewords alternately with 0xEC and 0x11
  const padBytes = [0xec, 0x11];
  for (let i = byteCount, p = 0; i < spec.dataCodewords; i++, p++) {
    out[i] = padBytes[p & 1];
  }
  return out;
}

function interleaveWithECC(dataCW: Uint8Array, spec: VersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;
  let maxDataLen = 0;

  for (let i = 0; i < spec.g1Blocks; i++) {
    const block = dataCW.slice(offset, offset + spec.g1DataCW);
    offset += spec.g1DataCW;
    dataBlocks.push(block);
    ecBlocks.push(rsComputeRemainder(block, spec.ecPerBlock));
    if (block.length > maxDataLen) maxDataLen = block.length;
  }
  for (let i = 0; i < spec.g2Blocks; i++) {
    const block = dataCW.slice(offset, offset + spec.g2DataCW);
    offset += spec.g2DataCW;
    dataBlocks.push(block);
    ecBlocks.push(rsComputeRemainder(block, spec.ecPerBlock));
    if (block.length > maxDataLen) maxDataLen = block.length;
  }

  const totalLen = dataCW.length + (spec.g1Blocks + spec.g2Blocks) * spec.ecPerBlock;
  const interleaved = new Uint8Array(totalLen);
  let pos = 0;

  for (let i = 0; i < maxDataLen; i++) {
    for (let b = 0; b < dataBlocks.length; b++) {
      if (i < dataBlocks[b].length) {
        interleaved[pos++] = dataBlocks[b][i];
      }
    }
  }
  for (let i = 0; i < spec.ecPerBlock; i++) {
    for (let b = 0; b < ecBlocks.length; b++) {
      interleaved[pos++] = ecBlocks[b][i];
    }
  }
  return interleaved;
}

function createBoolGrid(size: number): boolean[][] {
  return Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
}

function drawFunctionPatterns(modules: QrMatrix, isFunction: boolean[][], spec: VersionSpec): void {
  const size = modules.length;

  const setFn = (x: number, y: number, dark: boolean) => {
    modules[y][x] = dark;
    isFunction[y][x] = true;
  };

  // Timing patterns
  for (let i = 0; i < size; i++) {
    setFn(6, i, i % 2 === 0);
    setFn(i, 6, i % 2 === 0);
  }

  // Finder patterns + separators (top-left, top-right, bottom-left)
  const drawFinder = (cx: number, cy: number) => {
    for (let dy = -4; dy <= 4; dy++) {
      for (let dx = -4; dx <= 4; dx++) {
        const x = cx + dx;
        const y = cy + dy;
        if (x < 0 || y < 0 || x >= size || y >= size) continue;
        const dist = Math.max(Math.abs(dx), Math.abs(dy));
        setFn(x, y, dist !== 2 && dist !== 4);
      }
    }
  };
  drawFinder(3, 3);
  drawFinder(size - 4, 3);
  drawFinder(3, size - 4);

  // Alignment patterns
  const centers = spec.alignment;
  for (let i = 0; i < centers.length; i++) {
    for (let j = 0; j < centers.length; j++) {
      // Skip the three corners occupied by finder patterns
      if (
        (i === 0 && j === 0) ||
        (i === 0 && j === centers.length - 1) ||
        (i === centers.length - 1 && j === 0)
      ) {
        continue;
      }
      const cx = centers[j];
      const cy = centers[i];
      for (let dy = -2; dy <= 2; dy++) {
        for (let dx = -2; dx <= 2; dx++) {
          const dist = Math.max(Math.abs(dx), Math.abs(dy));
          setFn(cx + dx, cy + dy, dist !== 1);
        }
      }
    }
  }

  // Reserve format info bits (dummy fill, replaced per mask)
  drawFormatBits(modules, isFunction, 0);

  // Dark module at (x=8, y=4*V+9)
  setFn(8, 4 * spec.version + 9, true);

  // Version info blocks for V7-V10
  if (spec.version >= 7) {
    const vBits = computeVersionInfoBits(spec.version);
    for (let i = 0; i < 18; i++) {
      const dark = ((vBits >>> i) & 1) === 1;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      setFn(a, b, dark); // top-right
      setFn(b, a, dark); // bottom-left
    }
  }
}

function drawFormatBits(modules: QrMatrix, isFunction: boolean[][], mask: number): void {
  const size = modules.length;
  const bits = computeFormatInfoBits(mask, EC_FORMAT_BITS_M);
  const setFn = (x: number, y: number, dark: boolean) => {
    modules[y][x] = dark;
    isFunction[y][x] = true;
  };

  // First copy around top-left finder
  for (let i = 0; i <= 5; i++) setFn(8, i, ((bits >>> i) & 1) === 1);
  setFn(8, 7, ((bits >>> 6) & 1) === 1);
  setFn(8, 8, ((bits >>> 7) & 1) === 1);
  setFn(7, 8, ((bits >>> 8) & 1) === 1);
  for (let i = 9; i < 15; i++) setFn(14 - i, 8, ((bits >>> i) & 1) === 1);

  // Second copy near top-right & bottom-left finders
  for (let i = 0; i < 8; i++) setFn(size - 1 - i, 8, ((bits >>> i) & 1) === 1);
  for (let i = 8; i < 15; i++) setFn(8, size - 15 + i, ((bits >>> i) & 1) === 1);
}

function placeDataCodewords(modules: QrMatrix, isFunction: boolean[][], codewords: Uint8Array): void {
  const size = modules.length;
  let bitIdx = 0;
  const totalBits = codewords.length * 8;

  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) {
      right = 5;
    }
    const upward = ((right + 1) & 2) === 0;
    for (let vert = 0; vert < size; vert++) {
      const y = upward ? size - 1 - vert : vert;
      for (let j = 0; j < 2; j++) {
        const x = right - j;
        if (isFunction[y][x]) continue;
        let dark = false;
        if (bitIdx < totalBits) {
          dark = ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) === 1;
          bitIdx++;
        }
        modules[y][x] = dark;
      }
    }
  }
}

function shouldFlipMask(mask: number, x: number, y: number): boolean {
  switch (mask) {
    case 0: return (x + y) % 2 === 0;
    case 1: return y % 2 === 0;
    case 2: return x % 3 === 0;
    case 3: return (x + y) % 3 === 0;
    case 4: return (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0;
    case 5: return ((x * y) % 2) + ((x * y) % 3) === 0;
    case 6: return (((x * y) % 2) + ((x * y) % 3)) % 2 === 0;
    case 7: return (((x + y) % 2) + ((x * y) % 3)) % 2 === 0;
    default: return false;
  }
}

function applyMask(modules: QrMatrix, isFunction: boolean[][], mask: number): QrMatrix {
  const size = modules.length;
  const out = createBoolGrid(size);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      out[y][x] = !isFunction[y][x] && shouldFlipMask(mask, x, y) ? !modules[y][x] : modules[y][x];
    }
  }
  drawFormatBits(out, isFunction, mask);
  return out;
}

function evaluatePenalty(modules: QrMatrix): number {
  const size = modules.length;
  let penalty = 0;

  // Rule 1: Adjacent modules in row/col in same color (5+ => 3 + (len-5))
  const scoreRuns = (getter: (i: number) => boolean) => {
    let runColor = getter(0);
    let runLen = 1;
    for (let i = 1; i < size; i++) {
      const val = getter(i);
      if (val === runColor) {
        runLen++;
      } else {
        if (runLen >= 5) penalty += 3 + (runLen - 5);
        runColor = val;
        runLen = 1;
      }
    }
    if (runLen >= 5) penalty += 3 + (runLen - 5);
  };
  for (let r = 0; r < size; r++) {
    scoreRuns((c) => modules[r][c]);
    scoreRuns((c) => modules[c][r]);
  }

  // Rule 2: 2x2 blocks of same color
  for (let y = 0; y < size - 1; y++) {
    for (let x = 0; x < size - 1; x++) {
      const v = modules[y][x];
      if (v === modules[y][x + 1] && v === modules[y + 1][x] && v === modules[y + 1][x + 1]) {
        penalty += 3;
      }
    }
  }

  // Rule 3: Finder-like 1:1:3:1:1 patterns preceded or followed by 4 light modules
  const hasFinderPattern = (getter: (i: number) => boolean) => {
    for (let i = 0; i <= size - 11; i++) {
      const a =
        getter(i) && !getter(i + 1) && getter(i + 2) && getter(i + 3) && getter(i + 4) &&
        !getter(i + 5) && getter(i + 6) && !getter(i + 7) && !getter(i + 8) && !getter(i + 9) && !getter(i + 10);
      const b =
        !getter(i) && !getter(i + 1) && !getter(i + 2) && !getter(i + 3) && getter(i + 4) &&
        !getter(i + 5) && getter(i + 6) && getter(i + 7) && getter(i + 8) && !getter(i + 9) && getter(i + 10);
      if (a || b) penalty += 40;
    }
  };
  for (let r = 0; r < size; r++) {
    hasFinderPattern((c) => modules[r][c]);
    hasFinderPattern((c) => modules[c][r]);
  }

  // Rule 4: Dark module balance around 50%
  let darkCount = 0;
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (modules[y][x]) darkCount++;
    }
  }
  const total = size * size;
  const k = Math.floor(Math.abs(darkCount * 20 - total * 10) / total);
  penalty += k * 10;

  return penalty;
}

/**
 * Encodes a UTF-8 string (e.g., PageNest share URL) into a QR Code Model 2 matrix
 * using Byte mode, Error Correction Level M, and automatic version selection (V1–V10).
 */
export function encodeQrCode(text: string): QrCodeResult {
  if (typeof text !== "string" || text.length === 0) {
    throw new Error("QR code text must be a non-empty string.");
  }
  const bytes = utf8Encode(text);
  const spec = selectVersion(bytes.length);
  const size = 17 + spec.version * 4;

  const dataCW = buildDataCodewords(bytes, spec);
  const codewords = interleaveWithECC(dataCW, spec);

  const baseModules = createBoolGrid(size);
  const isFunction = createBoolGrid(size);
  drawFunctionPatterns(baseModules, isFunction, spec);
  placeDataCodewords(baseModules, isFunction, codewords);

  let bestMask = 0;
  let bestPenalty = Number.POSITIVE_INFINITY;
  let bestMatrix: QrMatrix = baseModules;
  for (let mask = 0; mask < 8; mask++) {
    const candidate = applyMask(baseModules, isFunction, mask);
    const p = evaluatePenalty(candidate);
    if (p < bestPenalty) {
      bestPenalty = p;
      bestMask = mask;
      bestMatrix = candidate;
    }
  }

  return {
    version: spec.version,
    size,
    mask: bestMask,
    matrix: bestMatrix,
    byteLength: bytes.length,
  };
}

/**
 * Builds a single compact SVG path `d` attribute for all dark QR modules.
 */
export function qrMatrixToSvgPath(matrix: QrMatrix, quietZone = 4): string {
  const parts: string[] = [];
  for (let y = 0; y < matrix.length; y++) {
    const row = matrix[y];
    let x = 0;
    while (x < row.length) {
      if (!row[x]) {
        x++;
        continue;
      }
      const start = x;
      while (x < row.length && row[x]) {
        x++;
      }
      const runLen = x - start;
      parts.push(`M${start + quietZone},${y + quietZone}h${runLen}v1h-${runLen}z`);
    }
  }
  return parts.join("");
}

function escapeXml(value: string): string {
  return value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

/**
 * Serializes a QR matrix to a crisp standalone SVG document string.
 */
export function qrMatrixToSvg(matrix: QrMatrix, options: QrSvgOptions = {}): string {
  const quietZone = Math.max(0, Math.floor(options.quietZone ?? 4));
  const moduleColor = options.moduleColor ?? "#1C211E";
  const backgroundColor = options.backgroundColor ?? "#FFFFFF";
  const dim = matrix.length + quietZone * 2;
  const sizeAttr = options.sizePx ? ` width="${options.sizePx}" height="${options.sizePx}"` : "";
  const rxAttr = options.radius ? ` rx="${options.radius}"` : "";
  const pathData = qrMatrixToSvgPath(matrix, quietZone);
  const titleEl = options.title ? `<title>${escapeXml(options.title)}</title>` : "";

  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${dim} ${dim}"${sizeAttr} shape-rendering="crispEdges">` +
    titleEl +
    `<rect width="${dim}" height="${dim}" fill="${backgroundColor}"${rxAttr}/>` +
    `<path d="${pathData}" fill="${moduleColor}"/>` +
    `</svg>`
  );
}
