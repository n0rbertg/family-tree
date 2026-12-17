import { describe, expect, it } from 'vitest';
import {
  MAX_VERSION,
  dataBytes,
  dataCodewords,
  encodeQr,
  formatBits,
  interleave,
  penalty,
  qrPath,
  rsDivisor,
  rsRemainder,
  totalCodewords,
  versionBits,
  versionFor,
} from './qr';
import { M_FORMAT, blockIsClean, modulesFromPath, readQr } from './testing';

/** What an invite link looks like: the site, /join#, a 43-character token. */
const LINK = 'https://csaladfa.example.org/join#Example_Token-0123456789abcdefghijklmnopqrs';

describe('QR code: the known numbers of the standard', () => {
  it('has the codeword counts of level M, versions 1–10', () => {
    expect(Array.from({ length: 10 }, (_, i) => totalCodewords(i + 1))).toEqual([
      26, 44, 70, 100, 134, 172, 196, 242, 292, 346,
    ]);
    expect(Array.from({ length: 10 }, (_, i) => dataCodewords(i + 1))).toEqual([
      16, 28, 44, 64, 86, 108, 124, 154, 182, 216,
    ]);
  });

  it('computes the error correction of the textbook example (HELLO WORLD, 1-M)', () => {
    // thonky.com, "Error Correction Coding": the data codewords of HELLO
    // WORLD at 1-M and their ten error correction codewords.
    const data = [32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17];
    expect(rsRemainder(data, rsDivisor(10))).toEqual([
      196, 35, 39, 119, 235, 215, 231, 226, 93, 23,
    ]);
    expect(blockIsClean([...data, ...rsRemainder(data, rsDivisor(10))], 10)).toBe(true);
  });

  it('writes the format information of the standard table (level M, masks 0–7)', () => {
    for (let mask = 0; mask < 8; mask += 1) {
      expect(formatBits(mask).toString(2).padStart(15, '0')).toBe(M_FORMAT[mask]);
    }
  });

  it('writes the version information of the standard table', () => {
    expect(versionBits(7).toString(2).padStart(18, '0')).toBe('000111110010010100');
    expect(versionBits(8).toString(2).padStart(18, '0')).toBe('001000010110111100');
    expect(versionBits(9).toString(2).padStart(18, '0')).toBe('001001101010011001');
    expect(versionBits(10).toString(2).padStart(18, '0')).toBe('001010010011010011');
  });

  it('pads the data the way the standard does (mode, length, terminator, EC 11)', () => {
    // "hi" in byte mode at 1-M: 0100 | 00000010 | 01101000 01101001 | 0000,
    // then 0xEC and 0x11 by turns.
    expect(dataBytes([0x68, 0x69], 1)).toEqual([
      0x40, 0x26, 0x86, 0x90, 0xec, 0x11, 0xec, 0x11, 0xec, 0x11, 0xec, 0x11, 0xec, 0x11, 0xec,
      0x11,
    ]);
  });

  it('places short blocks before long ones when interleaving (version 8: 2 × 38 + 2 × 39)', () => {
    const data = Array.from({ length: dataCodewords(8) }, (_, i) => i & 0xff);
    const placed = interleave(data, 8);
    expect(placed).toHaveLength(totalCodewords(8));
    // The first codewords of the four blocks, then the second ones …
    expect(placed.slice(0, 4)).toEqual([0, 38, 76, 115]);
    // … the 38th of all four, and then the 39th of the two long blocks only.
    expect(placed.slice(148, 154)).toEqual([37, 75, 113, 152, 114, 153]);
  });
});

describe('QR code of an invite link', () => {
  it('picks the smallest version that holds the text', () => {
    expect(versionFor(14)).toBe(1);
    expect(versionFor(15)).toBe(2);
    expect(versionFor(LINK.length)).toBe(5);
    expect(versionFor(213)).toBe(10);
    expect(versionFor(214)).toBe(0);
    expect(() => encodeQr('x'.repeat(214))).toThrow(RangeError);
    expect(MAX_VERSION).toBe(10);
  });

  it('reads back as the link, with every mask', () => {
    for (let mask = 0; mask < 8; mask += 1) {
      const code = encodeQr(LINK, mask);
      expect(code.size).toBe(37);
      expect(readQr(code.modules)).toBe(LINK);
    }
  });

  it('reads back for every version, short and long texts and accented letters', () => {
    const texts = [
      'a',
      'https://csaladfa.example.org/',
      LINK,
      `${LINK}?x=${'y'.repeat(60)}`,
      'Kedves Mama! Ő a családfa: ű, ő, Á.',
      'z'.repeat(200),
      'q'.repeat(213),
    ];
    const seen = new Set<number>();
    for (const text of texts) {
      const code = encodeQr(text);
      seen.add(code.version);
      expect(readQr(code.modules)).toBe(text);
    }
    for (let length = 1; length <= 213; length += 7) {
      const text = 'k'.repeat(length);
      const code = encodeQr(text);
      seen.add(code.version);
      expect(readQr(code.modules), `${length} bytes`).toBe(text);
    }
    expect([...seen].sort((a, b) => a - b)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10]);
  });

  it('keeps the fixed patterns: finders, timing, the dark module', () => {
    const { modules, size } = encodeQr(LINK);
    const row = (y: number, from: number, to: number) =>
      modules[y]!.slice(from, to)
        .map((dark) => (dark ? 1 : 0))
        .join('');
    for (const [x, y] of [
      [0, 0],
      [size - 7, 0],
      [0, size - 7],
    ] as const) {
      expect(row(y, x, x + 7)).toBe('1111111');
      expect(row(y + 1, x, x + 7)).toBe('1000001');
      expect(row(y + 3, x, x + 7)).toBe('1011101');
    }
    expect(row(6, 8, size - 8)).toMatch(/^(10)+1$/);
    expect(modules[size - 8]![8]).toBe(true);
  });

  it('chooses the mask with the lowest penalty', () => {
    const chosen = encodeQr(LINK);
    const scores = Array.from({ length: 8 }, (_, mask) => penalty(encodeQr(LINK, mask).modules));
    expect(penalty(chosen.modules)).toBe(Math.min(...scores));
  });

  it('is refused by the reader when a module is wrong (the check is real)', () => {
    const code = encodeQr(LINK);
    const spoiled = code.modules.map((row) => [...row]);
    // A data module far from every fixed pattern.
    spoiled[20]![20] = !spoiled[20]![20];
    expect(() => readQr(spoiled)).toThrow();
  });

  it('draws as one SVG path that gives the same modules back', () => {
    const code = encodeQr(LINK);
    const d = qrPath(code);
    expect(d).toMatch(/^(M\d+ \d+h\d+v1h-\d+z)+$/);
    const back = modulesFromPath(d, code.size + 8);
    expect(back).toEqual(code.modules);
    expect(readQr(back)).toBe(LINK);
  });
});
