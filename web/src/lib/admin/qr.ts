// A QR code of an invite link, drawn in the page (for the printable invite
// sheet), so that a parent's phone can
// scan the link from the administrator's screen or from paper.
//
// Written here rather than taken from a package: the link is a secret, the
// code is small, and the page's strict CSP allows no data: image. Only what
// an invite link needs (ISO/IEC 18004):
//
//   - byte mode (the link is ASCII; any UTF-8 text works);
//   - error correction level M (15 % of the code may be dirty or covered);
//   - versions 1 to 10 (up to 213 bytes; an invite link is about 72).
//
// The result is a matrix of dark (true) and light modules, without the
// quiet zone; `qrPath` turns it into one SVG path, which the page draws by
// DOM calls (no inline style, no image URL).

/** Error correction level M: its two bits in the format information. */
const ECL_M_BITS = 0;

/**
 * Level M, versions 1–10: error correction codewords per block, and the
 * number of blocks (ISO/IEC 18004, table 9).
 */
const EC_PER_BLOCK = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26];
const BLOCKS = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5];

/** Centres of the alignment patterns, versions 1–10 (table E.1). */
const ALIGNMENT: readonly (readonly number[])[] = [
  [],
  [6, 18],
  [6, 22],
  [6, 26],
  [6, 30],
  [6, 34],
  [6, 22, 38],
  [6, 24, 42],
  [6, 26, 46],
  [6, 28, 50],
];

export const MAX_VERSION = 10;

export interface QrCode {
  version: number;
  /** Modules per side: 17 + 4 × version. */
  size: number;
  /** The mask pattern chosen (0–7). */
  mask: number;
  /** modules[y][x]: true is dark. */
  modules: boolean[][];
}

/** Modules on a side of a version. */
function sizeOf(version: number): number {
  return version * 4 + 17;
}

/** Data and error correction modules of a version: everything but the function patterns. */
function rawModules(version: number): number {
  let result = (16 * version + 128) * version + 64;
  if (version >= 2) {
    const align = Math.floor(version / 7) + 2;
    result -= (25 * align - 10) * align - 55;
    if (version >= 7) result -= 36;
  }
  return result;
}

/** All codewords of a version (data and error correction). */
export function totalCodewords(version: number): number {
  return Math.floor(rawModules(version) / 8);
}

/** Data codewords of a version at level M. */
export function dataCodewords(version: number): number {
  const index = version - 1;
  return totalCodewords(version) - (EC_PER_BLOCK[index] ?? 0) * (BLOCKS[index] ?? 0);
}

// --- arithmetic in GF(2^8) with the polynomial x^8 + x^4 + x^3 + x^2 + 1 ----------

function multiply(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i -= 1) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z & 0xff;
}

/** The generator polynomial of `degree` error correction codewords (highest term left out). */
export function rsDivisor(degree: number): number[] {
  const result = new Array<number>(degree).fill(0);
  result[degree - 1] = 1;
  let root = 1;
  for (let i = 0; i < degree; i += 1) {
    for (let j = 0; j < result.length; j += 1) {
      result[j] = multiply(result[j] ?? 0, root);
      if (j + 1 < result.length) result[j] = (result[j] ?? 0) ^ (result[j + 1] ?? 0);
    }
    root = multiply(root, 0x02);
  }
  return result;
}

/** The error correction codewords of `data`. */
export function rsRemainder(data: readonly number[], divisor: readonly number[]): number[] {
  const result = new Array<number>(divisor.length).fill(0);
  for (const byte of data) {
    const factor = byte ^ (result.shift() ?? 0);
    result.push(0);
    for (let i = 0; i < divisor.length; i += 1) {
      result[i] = (result[i] ?? 0) ^ multiply(divisor[i] ?? 0, factor);
    }
  }
  return result;
}

// --- the bits of the text ------------------------------------------------------

function utf8(text: string): number[] {
  return [...new TextEncoder().encode(text)];
}

/** The data codewords: mode, length, the bytes, terminator, padding. */
export function dataBytes(bytes: readonly number[], version: number): number[] {
  const bits: number[] = [];
  const put = (value: number, length: number): void => {
    for (let i = length - 1; i >= 0; i -= 1) bits.push((value >>> i) & 1);
  };
  put(0b0100, 4);
  put(bytes.length, version <= 9 ? 8 : 16);
  for (const byte of bytes) put(byte, 8);
  const capacity = dataCodewords(version) * 8;
  if (bits.length > capacity) throw new RangeError('the text does not fit this version');
  put(0, Math.min(4, capacity - bits.length));
  put(0, (8 - (bits.length % 8)) % 8);
  const result: number[] = [];
  for (let i = 0; i < bits.length; i += 8) {
    let byte = 0;
    for (let j = 0; j < 8; j += 1) byte = (byte << 1) | (bits[i + j] ?? 0);
    result.push(byte);
  }
  for (let pad = 0xec; result.length < capacity / 8; pad ^= 0xec ^ 0x11) result.push(pad);
  return result;
}

/** The smallest version that holds `length` bytes at level M; 0 when none does. */
export function versionFor(length: number): number {
  for (let version = 1; version <= MAX_VERSION; version += 1) {
    const bits = 4 + (version <= 9 ? 8 : 16) + 8 * length;
    if (bits <= dataCodewords(version) * 8) return version;
  }
  return 0;
}

/** Data and error correction codewords in the order they are placed. */
export function interleave(data: readonly number[], version: number): number[] {
  const index = version - 1;
  const blocks = BLOCKS[index] ?? 1;
  const ecLength = EC_PER_BLOCK[index] ?? 0;
  const total = totalCodewords(version);
  const shortBlocks = blocks - (total % blocks);
  const shortLength = Math.floor(total / blocks);
  const divisor = rsDivisor(ecLength);
  const all: number[][] = [];
  for (let i = 0, k = 0; i < blocks; i += 1) {
    const length = shortLength - ecLength + (i < shortBlocks ? 0 : 1);
    const block = data.slice(k, k + length);
    k += length;
    const ec = rsRemainder(block, divisor);
    // A short block gets a placeholder so that all blocks line up.
    if (i < shortBlocks) block.push(0);
    all.push([...block, ...ec]);
  }
  const result: number[] = [];
  const width = all[0]?.length ?? 0;
  for (let i = 0; i < width; i += 1) {
    for (let j = 0; j < all.length; j += 1) {
      if (i !== shortLength - ecLength || j >= shortBlocks) result.push(all[j]?.[i] ?? 0);
    }
  }
  return result;
}

// --- the matrix ------------------------------------------------------------------

/** The 15 bits of the format information for level M and a mask. */
export function formatBits(mask: number): number {
  const data = (ECL_M_BITS << 3) | mask;
  let rem = data;
  for (let i = 0; i < 10; i += 1) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
  return ((data << 10) | rem) ^ 0x5412;
}

/** The 18 bits of the version information (versions 7 and up). */
export function versionBits(version: number): number {
  let rem = version;
  for (let i = 0; i < 12; i += 1) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
  return (version << 12) | rem;
}

const bit = (value: number, i: number): boolean => ((value >>> i) & 1) !== 0;

class Matrix {
  readonly modules: boolean[][];
  readonly fixed: boolean[][];

  constructor(readonly size: number) {
    this.modules = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
    this.fixed = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
  }

  set(x: number, y: number, dark: boolean): void {
    const row = this.modules[y];
    const fixedRow = this.fixed[y];
    if (row === undefined || fixedRow === undefined) return;
    row[x] = dark;
    fixedRow[x] = true;
  }

  finder(cx: number, cy: number): void {
    for (let dy = -4; dy <= 4; dy += 1) {
      for (let dx = -4; dx <= 4; dx += 1) {
        const x = cx + dx;
        const y = cy + dy;
        if (x < 0 || y < 0 || x >= this.size || y >= this.size) continue;
        const distance = Math.max(Math.abs(dx), Math.abs(dy));
        this.set(x, y, distance !== 2 && distance !== 4);
      }
    }
  }

  alignment(cx: number, cy: number): void {
    for (let dy = -2; dy <= 2; dy += 1) {
      for (let dx = -2; dx <= 2; dx += 1) {
        this.set(cx + dx, cy + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1);
      }
    }
  }

  format(mask: number): void {
    const bits = formatBits(mask);
    const size = this.size;
    for (let i = 0; i <= 5; i += 1) this.set(8, i, bit(bits, i));
    this.set(8, 7, bit(bits, 6));
    this.set(8, 8, bit(bits, 7));
    this.set(7, 8, bit(bits, 8));
    for (let i = 9; i < 15; i += 1) this.set(14 - i, 8, bit(bits, i));
    for (let i = 0; i < 8; i += 1) this.set(size - 1 - i, 8, bit(bits, i));
    for (let i = 8; i < 15; i += 1) this.set(8, size - 15 + i, bit(bits, i));
    // The dark module, always there.
    this.set(8, size - 8, true);
  }

  version(version: number): void {
    if (version < 7) return;
    const bits = versionBits(version);
    for (let i = 0; i < 18; i += 1) {
      const a = this.size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      this.set(a, b, bit(bits, i));
      this.set(b, a, bit(bits, i));
    }
  }
}

/** Whether mask `mask` turns the module at column x, row y. */
export function masked(mask: number, x: number, y: number): boolean {
  switch (mask) {
    case 0:
      return (x + y) % 2 === 0;
    case 1:
      return y % 2 === 0;
    case 2:
      return x % 3 === 0;
    case 3:
      return (x + y) % 3 === 0;
    case 4:
      return (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0;
    case 5:
      return ((x * y) % 2) + ((x * y) % 3) === 0;
    case 6:
      return (((x * y) % 2) + ((x * y) % 3)) % 2 === 0;
    default:
      return (((x + y) % 2) + ((x * y) % 3)) % 2 === 0;
  }
}

function applyMask(matrix: Matrix, mask: number): void {
  for (let y = 0; y < matrix.size; y += 1) {
    for (let x = 0; x < matrix.size; x += 1) {
      if (!matrix.fixed[y]?.[x] && masked(mask, x, y)) {
        const row = matrix.modules[y]!;
        row[x] = !row[x];
      }
    }
  }
}

/** How hard a matrix is to read (the four penalty rules of the standard); lower is better. */
export function penalty(modules: readonly (readonly boolean[])[]): number {
  const size = modules.length;
  const at = (x: number, y: number): boolean => modules[y]?.[x] ?? false;
  let score = 0;
  // 1: five or more of one colour in a row or column.
  for (const across of [true, false]) {
    for (let a = 0; a < size; a += 1) {
      let run = 1;
      for (let b = 1; b <= size; b += 1) {
        const same = b < size && (across ? at(b, a) === at(b - 1, a) : at(a, b) === at(a, b - 1));
        if (same) {
          run += 1;
        } else {
          if (run >= 5) score += 3 + (run - 5);
          run = 1;
        }
      }
    }
  }
  // 2: blocks of 2 × 2 of one colour.
  for (let y = 0; y + 1 < size; y += 1) {
    for (let x = 0; x + 1 < size; x += 1) {
      const c = at(x, y);
      if (c === at(x + 1, y) && c === at(x, y + 1) && c === at(x + 1, y + 1)) score += 3;
    }
  }
  // 3: something that looks like a finder pattern (1:1:3:1:1 beside four light modules).
  const patterns = [
    [true, false, true, true, true, false, true, false, false, false, false],
    [false, false, false, false, true, false, true, true, true, false, true],
  ];
  for (const across of [true, false]) {
    for (let a = 0; a < size; a += 1) {
      for (let b = 0; b + 11 <= size; b += 1) {
        for (const pattern of patterns) {
          if (pattern.every((dark, i) => (across ? at(b + i, a) : at(a, b + i)) === dark)) {
            score += 40;
          }
        }
      }
    }
  }
  // 4: dark and light out of balance.
  let dark = 0;
  for (const row of modules) for (const module of row) if (module) dark += 1;
  const total = size * size;
  score += (Math.ceil(Math.abs(dark * 20 - total * 10) / total) - 1) * 10;
  return score;
}

/**
 * The QR code of a text (UTF-8, byte mode, level M), with the best of the
 * eight masks unless `forceMask` names one. Throws a RangeError for a text
 * longer than version 10 holds (213 bytes).
 */
export function encodeQr(text: string, forceMask?: number): QrCode {
  const bytes = utf8(text);
  const version = versionFor(bytes.length);
  if (version === 0) throw new RangeError('the text is too long for a QR code of this page');
  const size = sizeOf(version);
  const codewords = interleave(dataBytes(bytes, version), version);

  const matrix = new Matrix(size);
  for (let i = 0; i < size; i += 1) {
    matrix.set(6, i, i % 2 === 0);
    matrix.set(i, 6, i % 2 === 0);
  }
  matrix.finder(3, 3);
  matrix.finder(size - 4, 3);
  matrix.finder(3, size - 4);
  const centres = ALIGNMENT[version - 1] ?? [];
  const last = centres.length - 1;
  centres.forEach((cy, i) => {
    centres.forEach((cx, j) => {
      const corner = (i === 0 && j === 0) || (i === 0 && j === last) || (i === last && j === 0);
      if (!corner) matrix.alignment(cx, cy);
    });
  });
  // Reserve the format areas (filled in for real once the mask is chosen).
  matrix.format(0);
  matrix.version(version);

  // The codewords in the zigzag of two-module columns, bottom right first.
  let i = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert += 1) {
      for (let j = 0; j < 2; j += 1) {
        const x = right - j;
        const upward = ((right + 1) & 2) === 0;
        const y = upward ? size - 1 - vert : vert;
        if (!matrix.fixed[y]?.[x] && i < codewords.length * 8) {
          matrix.modules[y]![x] = bit(codewords[i >>> 3] ?? 0, 7 - (i & 7));
          i += 1;
        }
      }
    }
  }

  let mask = forceMask ?? -1;
  if (mask < 0) {
    let best = Infinity;
    for (let candidate = 0; candidate < 8; candidate += 1) {
      applyMask(matrix, candidate);
      matrix.format(candidate);
      const score = penalty(matrix.modules);
      if (score < best) {
        best = score;
        mask = candidate;
      }
      applyMask(matrix, candidate);
    }
  }
  applyMask(matrix, mask);
  matrix.format(mask);
  return { version, size, mask, modules: matrix.modules };
}

/**
 * One SVG path of the dark modules, each a unit square, moved in by the
 * quiet zone (`margin` modules). The viewBox is `0 0 (size + 2 margin)`.
 */
export function qrPath(code: QrCode, margin = 4): string {
  const parts: string[] = [];
  code.modules.forEach((row, y) => {
    let x = 0;
    while (x < code.size) {
      if (!row[x]) {
        x += 1;
        continue;
      }
      const start = x;
      while (x < code.size && row[x]) x += 1;
      parts.push(`M${start + margin} ${y + margin}h${x - start}v1h${start - x}z`);
    }
  });
  return parts.join('');
}
