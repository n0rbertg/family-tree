// What a chosen file is, read from its first bytes, before anything is sent
// (docs/API.md, "POST /api/media/upload"): the page says at once, in words,
// what the server would refuse anyway, so that nobody waits for a 30 MB
// upload to hear that it was a PDF. The server stays the judge: anything
// that passes here may still be refused there, and nothing here is needed
// for safety.
//
// The kinds are the server's own (`photo-format`'s `kind`), so that one
// message per kind serves both: photo.error.<kind>.

/** The kinds of file the server names, plus the three it takes. */
export type PictureKind =
  'jpeg' | 'png' | 'webp' | 'heif' | 'avif' | 'gif' | 'tiff' | 'bmp' | 'svg' | 'pdf' | 'unknown';

/** The three kinds the server takes, with the type an upload is labelled with. */
export const UPLOAD_TYPES = {
  jpeg: 'image/jpeg',
  png: 'image/png',
  webp: 'image/webp',
} as const;
export type UploadKind = keyof typeof UPLOAD_TYPES;
export type UploadType = (typeof UPLOAD_TYPES)[UploadKind];

/** What the file input offers: exactly what the server takes (iOS then hands over a JPEG for a HEIC). */
export const ACCEPT = 'image/jpeg,image/png,image/webp';

/** The server's limit on a photo, and nginx's on the upload route: 32 MiB. */
export const MAX_UPLOAD = 32 * 1024 * 1024;

/**
 * The most pixels the page lets through to the server. The server's own
 * budget (about 200 MB decoded) allows some 100 million pixels for an
 * ordinary JPEG and fewer for some kinds; only what is surely over it is
 * refused here, the rest is left to the server.
 */
export const MAX_PIXELS = 100_000_000;
/** No side may be longer (the server's limit). */
export const MAX_SIDE = 65_535;

/**
 * Kinds the server does not take but a browser may be able to read (Safari
 * reads HEIC, Chromium AVIF and BMP): the page turns them into a JPEG first
 * when it can show them, rather than refusing a photo the phone took.
 */
export const CONVERTIBLE: readonly PictureKind[] = ['heif', 'avif', 'tiff', 'bmp'];

/** How many bytes of the start of a file the kind is read from. */
export const SNIFF_BYTES = 64;
/** How many bytes of the start of a file its size in pixels is looked for in (a JPEG's EXIF comes first). */
export const HEADER_BYTES = 512 * 1024;

const ascii = (bytes: Uint8Array, at: number, length: number): string =>
  String.fromCharCode(...bytes.subarray(at, at + length));

const HEIF_BRANDS = new Set(['heic', 'heix', 'hevc', 'hevx', 'heim', 'heis', 'mif1', 'msf1']);
const AVIF_BRANDS = new Set(['avif', 'avis']);

/** The brands of an ISO media file ('ftyp' box): the major one and the compatible ones. */
function brands(bytes: Uint8Array): string[] {
  if (bytes.length < 12 || ascii(bytes, 4, 4) !== 'ftyp') return [];
  const size =
    ((bytes[0] ?? 0) << 24) | ((bytes[1] ?? 0) << 16) | ((bytes[2] ?? 0) << 8) | (bytes[3] ?? 0);
  const end = Math.min(bytes.length, size > 0 ? size : bytes.length);
  const found = [ascii(bytes, 8, 4)];
  for (let at = 16; at + 4 <= end; at += 4) found.push(ascii(bytes, at, 4));
  return found;
}

/** The kind of a file from its first bytes (at least SNIFF_BYTES of them, when it has that many). */
export function sniffKind(bytes: Uint8Array): PictureKind {
  const b = (i: number): number => bytes[i] ?? -1;
  if (b(0) === 0xff && b(1) === 0xd8 && b(2) === 0xff) return 'jpeg';
  if (ascii(bytes, 0, 8) === '\x89PNG\r\n\x1a\n') return 'png';
  if (ascii(bytes, 0, 4) === 'RIFF' && ascii(bytes, 8, 4) === 'WEBP') return 'webp';
  const isobmff = brands(bytes);
  if (isobmff.length > 0) {
    // An AVIF says so among its brands, often behind the general "mif1".
    if (isobmff.some((brand) => AVIF_BRANDS.has(brand))) return 'avif';
    if (isobmff.some((brand) => HEIF_BRANDS.has(brand))) return 'heif';
    return 'unknown';
  }
  if (ascii(bytes, 0, 4) === 'GIF8') return 'gif';
  if (ascii(bytes, 0, 4) === 'II*\0' || ascii(bytes, 0, 4) === 'MM\0*') return 'tiff';
  if (ascii(bytes, 0, 2) === 'BM') return 'bmp';
  if (ascii(bytes, 0, 5) === '%PDF-') return 'pdf';
  // XML of any kind (an SVG drawing most often), after an optional byte
  // order mark and blanks: the server calls it "svg" too.
  let at = b(0) === 0xef && b(1) === 0xbb && b(2) === 0xbf ? 3 : 0;
  while (at < bytes.length && [0x20, 0x09, 0x0a, 0x0d].includes(b(at))) at += 1;
  if (b(at) === 0x3c /* < */) {
    const start = ascii(bytes, at, 5).toLowerCase();
    if (start === '<?xml' || start === '<svg ' || start === '<svg>' || start.startsWith('<!')) {
      return 'svg';
    }
  }
  return 'unknown';
}

export interface Size {
  width: number;
  height: number;
}

const u16be = (bytes: Uint8Array, at: number): number =>
  ((bytes[at] ?? 0) << 8) | (bytes[at + 1] ?? 0);
const u16le = (bytes: Uint8Array, at: number): number =>
  (bytes[at] ?? 0) | ((bytes[at + 1] ?? 0) << 8);
const u24le = (bytes: Uint8Array, at: number): number =>
  (bytes[at] ?? 0) | ((bytes[at + 1] ?? 0) << 8) | ((bytes[at + 2] ?? 0) << 16);
const u32be = (bytes: Uint8Array, at: number): number =>
  (((bytes[at] ?? 0) << 24) >>> 0) +
  (((bytes[at + 1] ?? 0) << 16) | ((bytes[at + 2] ?? 0) << 8) | (bytes[at + 3] ?? 0));

/**
 * The size in pixels a JPEG, PNG or WebP says it has, from its header; null
 * when it is not found in the bytes given (the server then decides).
 */
export function headerSize(bytes: Uint8Array, kind: PictureKind): Size | null {
  switch (kind) {
    case 'png':
      if (bytes.length < 24 || ascii(bytes, 12, 4) !== 'IHDR') return null;
      return { width: u32be(bytes, 16), height: u32be(bytes, 20) };
    case 'webp':
      return webpSize(bytes);
    case 'jpeg':
      return jpegSize(bytes);
    default:
      return null;
  }
}

function webpSize(bytes: Uint8Array): Size | null {
  if (bytes.length < 30) return null;
  switch (ascii(bytes, 12, 4)) {
    case 'VP8X':
      return { width: u24le(bytes, 24) + 1, height: u24le(bytes, 27) + 1 };
    case 'VP8L': {
      if (bytes[20] !== 0x2f) return null;
      const b1 = bytes[21] ?? 0;
      const b2 = bytes[22] ?? 0;
      const b3 = bytes[23] ?? 0;
      const b4 = bytes[24] ?? 0;
      return {
        width: 1 + (((b2 & 0x3f) << 8) | b1),
        height: 1 + (((b4 & 0x0f) << 10) | (b3 << 2) | ((b2 & 0xc0) >> 6)),
      };
    }
    case 'VP8 ':
      if (bytes[23] !== 0x9d || bytes[24] !== 0x01 || bytes[25] !== 0x2a) return null;
      return { width: u16le(bytes, 26) & 0x3fff, height: u16le(bytes, 28) & 0x3fff };
    default:
      return null;
  }
}

/** The frame header (SOFn) of a JPEG: its segments are walked from the start. */
function jpegSize(bytes: Uint8Array): Size | null {
  let at = 2;
  while (at + 4 <= bytes.length) {
    if (bytes[at] !== 0xff) return null;
    const marker = bytes[at + 1] ?? 0;
    if (marker === 0xff) {
      at += 1; // fill byte
      continue;
    }
    if (marker === 0xd8 || marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) {
      at += 2; // a marker without a length
      continue;
    }
    if (marker === 0xda || marker === 0xd9) return null; // the picture data begins: no frame header
    const length = u16be(bytes, at + 2);
    const sof = marker >= 0xc0 && marker <= 0xcf && ![0xc4, 0xc8, 0xcc].includes(marker);
    if (sof) {
      if (at + 9 > bytes.length) return null;
      return { width: u16be(bytes, at + 7), height: u16be(bytes, at + 5) };
    }
    if (length < 2) return null;
    at += 2 + length;
  }
  return null;
}

/** Why the page refuses a file before sending it: the server's codes, so that one message serves both. */
export type Refusal =
  | { code: 'photo-empty' }
  | { code: 'photo-too-large' }
  | { code: 'photo-format'; kind: PictureKind }
  | { code: 'photo-too-many-pixels'; width: number; height: number };

/** What the page found out about a chosen file. */
export type Checked =
  | {
      ok: true;
      kind: PictureKind;
      /**
       * The page must turn it into a JPEG before sending: a HEIC on Safari,
       * or a JPEG, PNG or WebP larger than the server takes (made smaller).
       */
      convert: boolean;
      /** The size its header gives, when found. */
      size: Size | null;
      /**
       * Larger than the server takes (more than 32 MB, or more pixels than
       * it can decode): sent only as the smaller JPEG the page makes of it.
       * The refusal is what the page says when this browser cannot open it
       * either.
       */
      shrink: Refusal | null;
    }
  | { ok: false; refusal: Refusal };

/**
 * Checks a file from its length and its first bytes (`start`: at least the
 * first HEADER_BYTES, or the whole file when it is shorter).
 */
export function checkFile(length: number, start: Uint8Array): Checked {
  if (length === 0) return { ok: false, refusal: { code: 'photo-empty' } };
  const kind = sniffKind(start.subarray(0, SNIFF_BYTES));
  if (kind === 'jpeg' || kind === 'png' || kind === 'webp') {
    const size = headerSize(start, kind);
    // A photo of a 108 or 200 megapixel phone camera, or a file over 32 MB:
    // not refused, but made smaller by the page when this browser can open
    // it, since the server would refuse it. The server stores at most 2560 px.
    let shrink: Refusal | null = null;
    if (size !== null && tooManyPixels(size)) shrink = { code: 'photo-too-many-pixels', ...size };
    else if (length > MAX_UPLOAD) shrink = { code: 'photo-too-large' };
    return { ok: true, kind, convert: shrink !== null, size, shrink };
  }
  if (CONVERTIBLE.includes(kind))
    return { ok: true, kind, convert: true, size: null, shrink: null };
  if (length > MAX_UPLOAD) return { ok: false, refusal: { code: 'photo-too-large' } };
  return { ok: false, refusal: { code: 'photo-format', kind } };
}

export function tooManyPixels(size: Size): boolean {
  return size.width > MAX_SIDE || size.height > MAX_SIDE || size.width * size.height > MAX_PIXELS;
}

/** Reads what checkFile needs from a chosen file. */
export async function readStart(file: Blob): Promise<Uint8Array> {
  return new Uint8Array(await file.slice(0, HEADER_BYTES).arrayBuffer());
}
