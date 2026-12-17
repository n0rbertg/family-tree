// Reads which characters a WOFF2 font file has a glyph for: enough of the
// format to get at the character map (cmap), which WOFF2 stores unchanged
// inside one Brotli stream. For tests/fonts.test.ts; no dependency.
import { brotliDecompressSync } from 'node:zlib';

/** The table tags WOFF2 abbreviates to a number (W3C WOFF2, "Known Table Tags"). */
const KNOWN_TAGS = [
  'cmap',
  'head',
  'hhea',
  'hmtx',
  'maxp',
  'name',
  'OS/2',
  'post',
  'cvt ',
  'fpgm',
  'glyf',
  'loca',
  'prep',
  'CFF ',
  'VORG',
  'EBDT',
  'EBLC',
  'gasp',
  'hdmx',
  'kern',
  'LTSH',
  'PCLT',
  'VDMX',
  'vhea',
  'vmtx',
  'BASE',
  'GDEF',
  'GPOS',
  'GSUB',
  'EBSC',
  'JSTF',
  'MATH',
  'CBDT',
  'CBLC',
  'COLR',
  'CPAL',
  'SVG ',
  'sbix',
  'acnt',
  'avar',
  'bdat',
  'bloc',
  'bsln',
  'cvar',
  'fdsc',
  'feat',
  'fmtx',
  'fvar',
  'gvar',
  'hsty',
  'just',
  'lcar',
  'mort',
  'morx',
  'opbd',
  'prop',
  'trak',
  'Zapf',
  'Silf',
  'Glat',
  'Gloc',
  'Feat',
  'Sill',
];

/** The tables of a WOFF2 file by tag (glyf and loca in their transformed form). */
export function woff2Tables(file: Buffer): Map<string, Buffer> {
  if (file.toString('latin1', 0, 4) !== 'wOF2') throw new Error('not a WOFF2 file');
  const count = file.readUInt16BE(12);
  const compressedLength = file.readUInt32BE(20);
  let at = 48;
  const base128 = (): number => {
    let value = 0;
    for (let i = 0; i < 5; i++) {
      const byte = file.readUInt8(at++);
      value = value * 128 + (byte & 0x7f);
      if ((byte & 0x80) === 0) return value;
    }
    throw new Error('bad UIntBase128 in the table directory');
  };
  const directory: { tag: string; length: number }[] = [];
  for (let i = 0; i < count; i++) {
    const flags = file.readUInt8(at++);
    let tag = KNOWN_TAGS[flags & 0x3f];
    if ((flags & 0x3f) === 0x3f) {
      tag = file.toString('latin1', at, at + 4);
      at += 4;
    }
    if (tag === undefined) throw new Error('unknown table tag');
    const version = flags >> 6;
    const originalLength = base128();
    // glyf and loca are transformed unless their version is 3; every other
    // table only when its version is not 0.
    const transformed = tag === 'glyf' || tag === 'loca' ? version !== 3 : version !== 0;
    directory.push({ tag, length: transformed ? base128() : originalLength });
  }
  const data = brotliDecompressSync(file.subarray(at, at + compressedLength));
  const tables = new Map<string, Buffer>();
  let offset = 0;
  for (const { tag, length } of directory) {
    tables.set(tag, data.subarray(offset, offset + length));
    offset += length;
  }
  return tables;
}

/** The code points a cmap table maps to a glyph (Unicode subtables, formats 4 and 12). */
export function cmapCodePoints(cmap: Buffer): Set<number> {
  const found = new Set<number>();
  const subtables = cmap.readUInt16BE(2);
  for (let i = 0; i < subtables; i++) {
    const platform = cmap.readUInt16BE(4 + i * 8);
    const encoding = cmap.readUInt16BE(6 + i * 8);
    const start = cmap.readUInt32BE(8 + i * 8);
    if (!(platform === 0 || (platform === 3 && (encoding === 1 || encoding === 10)))) continue;
    const format = cmap.readUInt16BE(start);
    if (format === 4) {
      const segments = cmap.readUInt16BE(start + 6); // segCountX2
      const ends = start + 14;
      const starts = ends + segments + 2;
      const deltas = starts + segments;
      const offsets = deltas + segments;
      for (let s = 0; s < segments; s += 2) {
        const last = cmap.readUInt16BE(ends + s);
        const first = cmap.readUInt16BE(starts + s);
        const delta = cmap.readUInt16BE(deltas + s);
        const rangeOffset = cmap.readUInt16BE(offsets + s);
        for (let code = first; code <= last && code !== 0xffff; code++) {
          let glyph = (code + delta) & 0xffff;
          if (rangeOffset !== 0) {
            glyph = cmap.readUInt16BE(offsets + s + rangeOffset + (code - first) * 2);
            if (glyph !== 0) glyph = (glyph + delta) & 0xffff;
          }
          if (glyph !== 0) found.add(code);
        }
      }
    } else if (format === 12) {
      const groups = cmap.readUInt32BE(start + 12);
      for (let g = 0; g < groups; g++) {
        const first = cmap.readUInt32BE(start + 16 + g * 12);
        const last = cmap.readUInt32BE(start + 20 + g * 12);
        const glyph = cmap.readUInt32BE(start + 24 + g * 12);
        for (let code = first; code <= last; code++) {
          if (glyph + (code - first) !== 0) found.add(code);
        }
      }
    }
  }
  return found;
}

/** The code points of a WOFF2 font file. */
export function woff2CodePoints(file: Buffer): Set<number> {
  const cmap = woff2Tables(file).get('cmap');
  if (!cmap) throw new Error('the font has no cmap table');
  return cmapCodePoints(cmap);
}

/** Whether a CSS unicode-range ("U+0000-00FF, U+0131, …") contains a code point. */
export function inUnicodeRange(range: string, code: number): boolean {
  return range.split(',').some((part) => {
    const match = /^U\+([0-9A-F]+)(?:-([0-9A-F]+))?$/i.exec(part.trim());
    if (!match) throw new Error(`cannot read the unicode-range part "${part}"`);
    const first = parseInt(match[1] ?? '', 16);
    const last = match[2] === undefined ? first : parseInt(match[2], 16);
    return code >= first && code <= last;
  });
}
