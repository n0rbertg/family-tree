import { describe, expect, it } from 'vitest';
import { ACCEPT, MAX_UPLOAD, checkFile, headerSize, sniffKind, tooManyPixels } from './sniff';

const bytes = (...parts: (string | number[] | Uint8Array)[]): Uint8Array => {
  const out: number[] = [];
  for (const part of parts) {
    if (typeof part === 'string') for (const c of part) out.push(c.charCodeAt(0));
    else out.push(...part);
  }
  return new Uint8Array(out);
};

/** A JPEG start: SOI, an APP1 (EXIF) segment of `exif` bytes, then a frame header. */
function jpeg(width: number, height: number, { exif = 20, marker = 0xc0 } = {}): Uint8Array {
  const app1 = [0xff, 0xe1, (exif + 2) >> 8, (exif + 2) & 0xff, ...new Array<number>(exif).fill(0)];
  const sof = [0xff, marker, 0, 17, 8, height >> 8, height & 0xff, width >> 8, width & 0xff, 3];
  return bytes([0xff, 0xd8], app1, sof, new Array<number>(20).fill(0));
}

function png(width: number, height: number): Uint8Array {
  const u32 = (n: number) => [(n >>> 24) & 0xff, (n >>> 16) & 0xff, (n >>> 8) & 0xff, n & 0xff];
  return bytes(
    '\x89PNG\r\n\x1a\n',
    [0, 0, 0, 13],
    'IHDR',
    u32(width),
    u32(height),
    [8, 2, 0, 0, 0],
  );
}

/** An ISO media file (HEIC, AVIF) with its brands. */
function ftyp(major: string, ...compatible: string[]): Uint8Array {
  const size = 16 + 4 * compatible.length;
  return bytes(
    [0, 0, 0, size],
    'ftyp',
    major,
    [0, 0, 0, 0],
    ...compatible,
    new Array<number>(16).fill(0),
  );
}

describe('sniffKind', () => {
  it('knows the three kinds the server takes', () => {
    expect(sniffKind(jpeg(10, 10))).toBe('jpeg');
    expect(sniffKind(png(10, 10))).toBe('png');
    expect(sniffKind(bytes('RIFF', [0, 0, 0, 0], 'WEBPVP8 '))).toBe('webp');
  });

  it('names the kinds the server refuses, as the server does', () => {
    expect(sniffKind(ftyp('heic', 'mif1', 'heic'))).toBe('heif');
    expect(sniffKind(ftyp('mif1', 'mif1', 'heic'))).toBe('heif');
    // An AVIF often says "mif1" first: AVIF is told apart from HEIF.
    expect(sniffKind(ftyp('mif1', 'mif1', 'avif'))).toBe('avif');
    expect(sniffKind(ftyp('avif', 'mif1'))).toBe('avif');
    expect(sniffKind(ftyp('isom', 'mp41'))).toBe('unknown'); // a video
    expect(sniffKind(bytes('GIF89a'))).toBe('gif');
    expect(sniffKind(bytes('II*\0'))).toBe('tiff');
    expect(sniffKind(bytes('MM\0*'))).toBe('tiff');
    expect(sniffKind(bytes('BM', [0, 0, 0, 0]))).toBe('bmp');
    expect(sniffKind(bytes('%PDF-1.7'))).toBe('pdf');
    expect(sniffKind(bytes('<svg xmlns="http://www.w3.org/2000/svg">'))).toBe('svg');
    expect(sniffKind(bytes([0xef, 0xbb, 0xbf], '  \n<?xml version="1.0"?>'))).toBe('svg');
    expect(sniffKind(bytes('Kedves Mária, ez nem kép.'))).toBe('unknown');
    expect(sniffKind(new Uint8Array())).toBe('unknown');
  });
});

describe('headerSize', () => {
  it('reads a JPEG frame header behind its EXIF segment, also a progressive one', () => {
    expect(headerSize(jpeg(4032, 3024, { exif: 3000 }), 'jpeg')).toEqual({
      width: 4032,
      height: 3024,
    });
    expect(headerSize(jpeg(640, 480, { marker: 0xc2 }), 'jpeg')).toEqual({
      width: 640,
      height: 480,
    });
  });

  it('skips the Huffman table marker that sits among the frame headers', () => {
    const table = [0xff, 0xc4, 0, 4, 0, 0];
    const start = bytes([0xff, 0xd8], table, jpeg(300, 200).subarray(2));
    expect(headerSize(start, 'jpeg')).toEqual({ width: 300, height: 200 });
  });

  it('gives up where a JPEG does not say (its data begins first, or the bytes end)', () => {
    expect(headerSize(bytes([0xff, 0xd8, 0xff, 0xda, 0, 2]), 'jpeg')).toBeNull();
    expect(headerSize(jpeg(10, 10, { exif: 2000 }).subarray(0, 100), 'jpeg')).toBeNull();
    expect(headerSize(bytes([0xff, 0xd8, 0x00, 0x00]), 'jpeg')).toBeNull();
  });

  it('reads a PNG and the three WebP headers', () => {
    expect(headerSize(png(1200, 900), 'png')).toEqual({ width: 1200, height: 900 });
    const vp8x = bytes(
      'RIFF',
      [0, 0, 0, 0],
      'WEBPVP8X',
      [10, 0, 0, 0],
      [0, 0, 0, 0],
      [0x7f, 0x07, 0],
      [0x37, 0x04, 0],
    );
    expect(headerSize(vp8x, 'webp')).toEqual({ width: 1920, height: 1080 });
    // Lossless: 14 bits each, minus one, packed after the 0x2f signature.
    const w = 800 - 1;
    const h = 600 - 1;
    const vp8l = bytes(
      'RIFF',
      [0, 0, 0, 0],
      'WEBPVP8L',
      [0, 0, 0, 0],
      [0x2f, w & 0xff, ((w >> 8) & 0x3f) | ((h & 0x3) << 6), (h >> 2) & 0xff, (h >> 10) & 0xf],
      [0, 0, 0, 0, 0],
    );
    expect(headerSize(vp8l, 'webp')).toEqual({ width: 800, height: 600 });
    const vp8 = bytes(
      'RIFF',
      [0, 0, 0, 0],
      'WEBPVP8 ',
      [0, 0, 0, 0],
      [0, 0, 0],
      [0x9d, 0x01, 0x2a],
      [0x20, 0x03, 0x58, 0x02],
    );
    expect(headerSize(vp8, 'webp')).toEqual({ width: 800, height: 600 });
  });
});

describe('checkFile', () => {
  it('refuses an empty file, and one over 32 MiB that is not a picture', () => {
    expect(checkFile(0, new Uint8Array())).toEqual({ ok: false, refusal: { code: 'photo-empty' } });
    expect(checkFile(MAX_UPLOAD + 1, bytes('Kedves Mária, ez nem kép.'))).toEqual({
      ok: false,
      refusal: { code: 'photo-too-large' },
    });
    expect(checkFile(MAX_UPLOAD, jpeg(10, 10))).toMatchObject({ ok: true, convert: false });
  });

  it('makes a picture over 32 MiB smaller instead of refusing it', () => {
    expect(checkFile(MAX_UPLOAD + 1, jpeg(4000, 3000))).toEqual({
      ok: true,
      kind: 'jpeg',
      convert: true,
      size: { width: 4000, height: 3000 },
      shrink: { code: 'photo-too-large' },
    });
  });

  it('refuses what is not a picture, by its bytes and not by its name', () => {
    expect(checkFile(25, bytes('Kedves Mária, ez nem kép.'))).toEqual({
      ok: false,
      refusal: { code: 'photo-format', kind: 'unknown' },
    });
    expect(checkFile(8, bytes('%PDF-1.7'))).toEqual({
      ok: false,
      refusal: { code: 'photo-format', kind: 'pdf' },
    });
    expect(checkFile(10, bytes('GIF89a', [0, 0, 0, 0]))).toEqual({
      ok: false,
      refusal: { code: 'photo-format', kind: 'gif' },
    });
  });

  it('lets a HEIC through to be turned into a JPEG by a browser that can read it', () => {
    expect(checkFile(2000, ftyp('heic', 'mif1', 'heic'))).toEqual({
      ok: true,
      kind: 'heif',
      convert: true,
      size: null,
      shrink: null,
    });
  });

  it('makes a picture over the pixel limit smaller (a 108 MP phone photo), and leaves the rest to the server', () => {
    expect(checkFile(5000, jpeg(12000, 9000))).toEqual({
      ok: true,
      kind: 'jpeg',
      convert: true,
      size: { width: 12000, height: 9000 },
      shrink: { code: 'photo-too-many-pixels', width: 12000, height: 9000 },
    });
    expect(checkFile(5000, png(70000, 10))).toMatchObject({
      ok: true,
      convert: true,
      shrink: { code: 'photo-too-many-pixels' },
    });
    expect(checkFile(5000, jpeg(4032, 3024))).toEqual({
      ok: true,
      kind: 'jpeg',
      convert: false,
      size: { width: 4032, height: 3024 },
      shrink: null,
    });
  });

  it('counts pixels and sides as the server does', () => {
    expect(tooManyPixels({ width: 10000, height: 10000 })).toBe(false);
    expect(tooManyPixels({ width: 10001, height: 10000 })).toBe(true);
    expect(tooManyPixels({ width: 65536, height: 1 })).toBe(true);
  });

  it('offers in the file input exactly what the server takes', () => {
    expect(ACCEPT.split(',')).toEqual(['image/jpeg', 'image/png', 'image/webp']);
  });
});
