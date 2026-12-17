// A small QR reader for the tests of lib/admin/qr.ts and the browser test of
// the share sheet: it reads a matrix of modules back into its text, the way a
// phone's camera app does once it has found the code. Written apart from the
// encoder (its own tables, its own field arithmetic, a check of the error
// correction by syndromes rather than by dividing again), so that a mistake
// in the encoder does not cancel out. Level M, byte mode, versions 1–10 only:
// what the page makes. Never part of the page (tests/build-policy.test.ts).

/** Level M: error correction codewords per block, and the blocks as [count, data codewords]. */
const M_BLOCKS: Record<number, [number, [number, number][]]> = {
  1: [10, [[1, 16]]],
  2: [16, [[1, 28]]],
  3: [26, [[1, 44]]],
  4: [18, [[2, 32]]],
  5: [24, [[2, 43]]],
  6: [16, [[4, 27]]],
  7: [18, [[4, 31]]],
  8: [
    22,
    [
      [2, 38],
      [2, 39],
    ],
  ],
  9: [
    22,
    [
      [3, 36],
      [2, 37],
    ],
  ],
  10: [
    26,
    [
      [4, 43],
      [1, 44],
    ],
  ],
};

/** The format information of level M with masks 0–7, as printed in the standard's table. */
export const M_FORMAT = [
  '101010000010010',
  '101000100100101',
  '101111001111100',
  '101101101001011',
  '100010111111001',
  '100000011001110',
  '100111110010111',
  '100101010100000',
];

const ALIGN: Record<number, number[]> = {
  2: [6, 18],
  3: [6, 22],
  4: [6, 26],
  5: [6, 30],
  6: [6, 34],
  7: [6, 22, 38],
  8: [6, 24, 42],
  9: [6, 26, 46],
  10: [6, 28, 50],
};

// GF(256) by logarithms.
const EXP: number[] = [];
const LOG: number[] = new Array<number>(256).fill(0);
for (let i = 0, x = 1; i < 255; i += 1) {
  EXP[i] = x;
  LOG[x] = i;
  x <<= 1;
  if (x & 0x100) x ^= 0x11d;
}
const times = (a: number, b: number): number =>
  a === 0 || b === 0 ? 0 : (EXP[((LOG[a] ?? 0) + (LOG[b] ?? 0)) % 255] ?? 0);

/** Whether a block (data then error correction, highest power first) has no errors. */
export function blockIsClean(block: readonly number[], ecLength: number): boolean {
  for (let k = 0; k < ecLength; k += 1) {
    const root = EXP[k] ?? 1;
    let value = 0;
    for (const c of block) value = times(value, root) ^ c;
    if (value !== 0) return false;
  }
  return true;
}

function functionModules(size: number, version: number): boolean[][] {
  const map = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
  const mark = (x0: number, y0: number, w: number, h: number) => {
    for (let y = y0; y < y0 + h; y += 1) {
      for (let x = x0; x < x0 + w; x += 1) {
        if (x >= 0 && y >= 0 && x < size && y < size) map[y]![x] = true;
      }
    }
  };
  mark(0, 0, 9, 9);
  mark(size - 8, 0, 8, 9);
  mark(0, size - 8, 9, 8);
  mark(6, 0, 1, size);
  mark(0, 6, size, 1);
  const centres = ALIGN[version] ?? [];
  for (const cy of centres) {
    for (const cx of centres) {
      // An alignment pattern that would lie on a finder is left out.
      if ((cx < 9 && cy < 9) || (cx > size - 9 && cy < 9) || (cx < 9 && cy > size - 9)) continue;
      mark(cx - 2, cy - 2, 5, 5);
    }
  }
  if (version >= 7) {
    mark(size - 11, 0, 3, 6);
    mark(0, size - 11, 6, 3);
  }
  return map;
}

function maskAt(mask: number, x: number, y: number): boolean {
  const formulas = [
    () => (y + x) % 2 === 0,
    () => y % 2 === 0,
    () => x % 3 === 0,
    () => (y + x) % 3 === 0,
    () => (Math.floor(y / 2) + Math.floor(x / 3)) % 2 === 0,
    () => ((y * x) % 2) + ((y * x) % 3) === 0,
    () => (((y * x) % 2) + ((y * x) % 3)) % 2 === 0,
    () => (((y + x) % 2) + ((y * x) % 3)) % 2 === 0,
  ];
  return formulas[mask]!();
}

/** Reads the format information next to the top-left finder; the mask whose code is nearest. */
function readMask(modules: readonly (readonly boolean[])[]): number {
  const at = (x: number, y: number) => (modules[y]?.[x] ? '1' : '0');
  // Bits 14 … 0 of the copy around the top-left finder.
  const positions: [number, number][] = [
    [0, 8],
    [1, 8],
    [2, 8],
    [3, 8],
    [4, 8],
    [5, 8],
    [7, 8],
    [8, 8],
    [8, 7],
    [8, 5],
    [8, 4],
    [8, 3],
    [8, 2],
    [8, 1],
    [8, 0],
  ];
  const read = positions.map(([x, y]) => at(x, y)).join('');
  let best = -1;
  let bestDistance = 99;
  M_FORMAT.forEach((code, mask) => {
    let distance = 0;
    for (let i = 0; i < 15; i += 1) if (code[i] !== read[i]) distance += 1;
    if (distance < bestDistance) {
      bestDistance = distance;
      best = mask;
    }
  });
  if (bestDistance > 3) throw new Error(`no level M format information (read ${read})`);
  return best;
}

/** The text of a QR code (level M, byte mode); throws when it cannot be read cleanly. */
export function readQr(modules: readonly (readonly boolean[])[]): string {
  const size = modules.length;
  const version = (size - 17) / 4;
  const table = M_BLOCKS[version];
  if (!Number.isInteger(version) || table === undefined) throw new Error(`size ${size}?`);
  const mask = readMask(modules);
  const fixed = functionModules(size, version);

  const bits: number[] = [];
  let upward = true;
  for (let right = size - 1; right > 0; right -= 2) {
    if (right === 6) right -= 1;
    for (let step = 0; step < size; step += 1) {
      const y = upward ? size - 1 - step : step;
      for (const x of [right, right - 1]) {
        if (fixed[y]![x]) continue;
        const dark = modules[y]![x]! !== maskAt(mask, x, y);
        bits.push(dark ? 1 : 0);
      }
    }
    upward = !upward;
  }
  const codewords: number[] = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) {
    codewords.push(bits.slice(i, i + 8).reduce((byte, b) => (byte << 1) | b, 0));
  }

  const [ecLength, groups] = table;
  const lengths = groups.flatMap(([count, length]) => new Array<number>(count).fill(length));
  const blocks = lengths.map(() => [] as number[]);
  let next = 0;
  const longest = Math.max(...lengths);
  for (let i = 0; i < longest; i += 1) {
    lengths.forEach((length, j) => {
      if (i < length) blocks[j]!.push(codewords[next++]!);
    });
  }
  for (let i = 0; i < ecLength; i += 1) {
    for (const block of blocks) block.push(codewords[next++]!);
  }
  const data: number[] = [];
  blocks.forEach((block, j) => {
    if (!blockIsClean(block, ecLength)) throw new Error(`block ${j} does not check`);
    data.push(...block.slice(0, lengths[j]));
  });

  let position = 0;
  const take = (n: number): number => {
    let value = 0;
    for (let i = 0; i < n; i += 1) {
      const byte = data[(position + i) >> 3] ?? 0;
      value = (value << 1) | ((byte >> (7 - ((position + i) & 7))) & 1);
    }
    position += n;
    return value;
  };
  const mode = take(4);
  if (mode !== 0b0100) throw new Error(`mode ${mode} is not byte mode`);
  const count = take(version <= 9 ? 8 : 16);
  const bytes = Array.from({ length: count }, () => take(8));
  return new TextDecoder('utf-8', { fatal: true }).decode(new Uint8Array(bytes));
}

/** The modules of an SVG path as `qrPath` writes it (unit-high runs), quiet zone removed. */
export function modulesFromPath(d: string, viewSize: number, margin = 4): boolean[][] {
  const size = viewSize - 2 * margin;
  const modules = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
  for (const match of d.matchAll(/M(\d+) (\d+)h(\d+)v1h-\d+z/g)) {
    const x = Number(match[1]) - margin;
    const y = Number(match[2]) - margin;
    const width = Number(match[3]);
    for (let i = 0; i < width; i += 1) modules[y]![x + i] = true;
  }
  return modules;
}
