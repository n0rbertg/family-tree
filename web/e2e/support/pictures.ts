// Pictures for the photo tests, made by the test itself: never a photograph
// of anybody. The good ones are drawn on a canvas in the page (two coloured
// halves, so "upright" can be checked by pixel); the bad ones are built byte
// by byte here (a header that claims 100 megapixels, a 16-bit PNG, the start
// of a HEIC file, an SVG, a JPEG that is also a web page and a ZIP): the
// kinds of upload abuse the server must turn away.
import { deflateSync } from 'node:zlib';
import type { Page } from '@playwright/test';

/**
 * A picture of two halves, red and blue: "upright" has red at the top.
 * Sideways (red left, blue right) is what a picture taken with the phone on
 * its side looks like before it is turned a quarter clockwise. `noise`
 * sprinkles dots over it, so that a JPEG of it is large (a slow upload).
 */
export async function drawn(
  page: Page,
  look: 'upright' | 'sideways',
  type: 'image/jpeg' | 'image/png',
  width: number,
  height: number,
  noise = false,
): Promise<Buffer> {
  const bytes = await page.evaluate(
    async ({ look, type, width, height, noise }) => {
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const context = canvas.getContext('2d');
      if (!context) throw new Error('no 2d context');
      context.fillStyle = '#1040e0';
      context.fillRect(0, 0, width, height);
      context.fillStyle = '#e01010';
      if (look === 'upright') context.fillRect(0, 0, width, height / 2);
      else context.fillRect(0, 0, width / 2, height);
      if (noise) {
        // Small grey dots everywhere: JPEG cannot squeeze them, the colours
        // of the halves stay what they are on average.
        const image = context.getImageData(0, 0, width, height);
        let seed = 7;
        for (let i = 0; i < image.data.length; i += 4) {
          seed = (seed * 1103515245 + 12345) & 0x7fffffff;
          const shift = (seed % 61) - 30;
          image.data[i] = Math.max(0, Math.min(255, (image.data[i] ?? 0) + shift));
          image.data[i + 1] = Math.max(0, Math.min(255, (image.data[i + 1] ?? 0) + shift));
          image.data[i + 2] = Math.max(0, Math.min(255, (image.data[i + 2] ?? 0) + shift));
        }
        context.putImageData(image, 0, 0);
      }
      const blob = await new Promise<Blob | null>((resolve) =>
        canvas.toBlob(resolve, type, noise ? 0.98 : 0.92),
      );
      if (!blob) throw new Error('no picture');
      return [...new Uint8Array(await blob.arrayBuffer())];
    },
    { look, type, width, height, noise },
  );
  return Buffer.from(bytes);
}

/**
 * The JPEG with an EXIF segment right after its start that says
 * "orientation 6": shown turned a quarter clockwise, as phones write it.
 */
export function withOrientation6(jpeg: Buffer): Buffer {
  const tiff = Buffer.from(
    [
      '4d4d002a00000008', // big-endian TIFF, its first IFD at 8
      '0001', // one entry
      '0112000300000001' + '00060000', // Orientation (SHORT, one) = 6
      '00000000', // no next IFD
    ].join(''),
    'hex',
  );
  const payload = Buffer.concat([Buffer.from('Exif\0\0', 'latin1'), tiff]);
  const length = payload.length + 2;
  const app1 = Buffer.concat([Buffer.from([0xff, 0xe1, length >> 8, length & 0xff]), payload]);
  return Buffer.concat([jpeg.subarray(0, 2), app1, jpeg.subarray(2)]);
}

/**
 * The start of a JPEG whose frame header claims `width` x `height` pixels,
 * and nothing after it: what the size checks read (a JFIF header, then the
 * frame). `progressive`: SOF2; `sampling`: of the colour parts.
 */
export function jpegFrame(
  width: number,
  height: number,
  progressive = false,
  sampling: '4:2:0' | '4:4:4' = '4:2:0',
): Buffer {
  const hex = (n: number) => n.toString(16).padStart(4, '0');
  return Buffer.from(
    [
      'ffd8', // start of image
      'ffe0' + '0010' + '4a46494600' + '0101' + '00' + '0001' + '0001' + '0000', // JFIF
      (progressive ? 'ffc2' : 'ffc0') + '0011' + '08' + hex(height) + hex(width) + '03',
      (sampling === '4:2:0' ? '012200' : '011100') + '021101' + '031101', // the three parts
      'ffd9', // end of image
    ].join(''),
    'hex',
  );
}

const CRC_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let n = 0; n < 256; n += 1) {
    let c = n;
    for (let k = 0; k < 8; k += 1) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[n] = c >>> 0;
  }
  return table;
})();

function crc32(bytes: Buffer): number {
  let c = 0xffffffff;
  for (const byte of bytes) c = (CRC_TABLE[(c ^ byte) & 0xff] ?? 0) ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function pngChunk(type: string, data: Buffer): Buffer {
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type, 'latin1'), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, crc]);
}

/** A real PNG of 16 bits per channel (RGB): red above, blue below. */
export function png16(width: number, height: number): Buffer {
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header[8] = 16; // bits per channel
  header[9] = 2; // RGB
  const rows: Buffer[] = [];
  for (let y = 0; y < height; y += 1) {
    const row = Buffer.alloc(1 + width * 6);
    const red = y < height / 2;
    for (let x = 0; x < width; x += 1) {
      row.writeUInt16BE(red ? 0xe0e0 : 0x1010, 1 + x * 6);
      row.writeUInt16BE(0x1010, 3 + x * 6);
      row.writeUInt16BE(red ? 0x1010 : 0xe0e0, 5 + x * 6);
    }
    rows.push(row);
  }
  return Buffer.concat([
    Buffer.from('89504e470d0a1a0a', 'hex'),
    pngChunk('IHDR', header),
    pngChunk('IDAT', deflateSync(Buffer.concat(rows))),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

/** The first bytes of an iPhone's HEIC photo (an ISO box "ftyp" of brand heic), and some more. */
export function heic(): Buffer {
  const ftyp = Buffer.from(
    '00000018' + '66747970' + '68656963' + '00000000' + '6d696631' + '68656963',
    'hex',
  );
  return Buffer.concat([ftyp, Buffer.alloc(2048, 0x11)]);
}

/** A drawing in SVG, with a script in it. */
export function svg(): Buffer {
  return Buffer.from(
    '<?xml version="1.0"?>\n<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200">' +
      '<script>alert(1)</script><rect width="200" height="200" fill="red"/></svg>\n',
    'utf8',
  );
}

/** What a polyglot carries after the picture: a web page with a script, then a ZIP. */
export const POLYGLOT_TAIL = Buffer.concat([
  Buffer.from('<html><body><script>alert("csaladfa")</script></body></html>', 'utf8'),
  Buffer.from('504b0304', 'hex'),
  Buffer.from('payload.txt titok', 'utf8'),
]);

/** A real JPEG with a comment segment holding a script, a web page and a ZIP after its end. */
export function polyglot(jpeg: Buffer): Buffer {
  const comment = Buffer.from('<script>alert("csaladfa")</script>', 'utf8');
  const length = comment.length + 2;
  const com = Buffer.concat([Buffer.from([0xff, 0xfe, length >> 8, length & 0xff]), comment]);
  return Buffer.concat([jpeg.subarray(0, 2), com, jpeg.subarray(2), POLYGLOT_TAIL]);
}

/**
 * Where a picture the site serves is red and blue: the colour of the middle
 * column near the top and near the bottom, and its size. Read in the page
 * (its cookie, its decoder, EXIF applied as the browser shows it).
 */
export async function look(page: Page, url: string) {
  return page.evaluate(async (address) => {
    const response = await fetch(address);
    if (!response.ok) throw new Error(`${address}: ${response.status}`);
    const bitmap = await createImageBitmap(await response.blob());
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    const context = canvas.getContext('2d');
    if (!context) throw new Error('no 2d context');
    context.drawImage(bitmap, 0, 0);
    const colour = (y: number) => {
      const [r = 0, , b = 0] = context.getImageData(
        Math.floor(bitmap.width / 2),
        Math.floor(y),
        1,
        1,
      ).data;
      return r > 150 && b < 110 ? 'red' : b > 150 && r < 110 ? 'blue' : `rgb ${r} ${b}`;
    };
    return {
      top: colour(bitmap.height * 0.1),
      bottom: colour(bitmap.height * 0.9),
      width: bitmap.width,
      height: bitmap.height,
    };
  }, url);
}

export const UPRIGHT = { top: 'red', bottom: 'blue' };

/**
 * An old-photo-like drawing, for screens that should look real: a sepia
 * portrait (a head and shoulders, nobody's) on a warm background.
 * `sideways`: as a phone held on its side would store it (to be turned a
 * quarter clockwise).
 */
export async function portrait(
  page: Page,
  width: number,
  height: number,
  sideways = false,
): Promise<Buffer> {
  const bytes = await page.evaluate(
    async ({ width, height, sideways }) => {
      const canvas = document.createElement('canvas');
      canvas.width = sideways ? height : width;
      canvas.height = sideways ? width : height;
      const g = canvas.getContext('2d');
      if (!g) throw new Error('no 2d context');
      if (sideways) {
        // Stored lying down: turned a quarter anticlockwise.
        g.translate(0, canvas.height);
        g.rotate(-Math.PI / 2);
      }
      const sky = g.createLinearGradient(0, 0, 0, height);
      sky.addColorStop(0, '#d9c3a0');
      sky.addColorStop(1, '#9c7f5a');
      g.fillStyle = sky;
      g.fillRect(0, 0, width, height);
      g.fillStyle = '#4a3726';
      g.beginPath();
      g.ellipse(width / 2, height * 1.02, width * 0.42, height * 0.36, 0, 0, Math.PI * 2);
      g.fill();
      g.fillStyle = '#e6d2b4';
      g.beginPath();
      g.ellipse(width / 2, height * 0.42, width * 0.17, height * 0.17, 0, 0, Math.PI * 2);
      g.fill();
      g.fillStyle = '#3b2a1c';
      g.beginPath();
      g.ellipse(width / 2, height * 0.32, width * 0.19, height * 0.1, 0, Math.PI, Math.PI * 2);
      g.fill();
      g.strokeStyle = '#f4ead8';
      g.lineWidth = Math.max(4, width * 0.03);
      g.strokeRect(g.lineWidth / 2, g.lineWidth / 2, width - g.lineWidth, height - g.lineWidth);
      const blob = await new Promise<Blob | null>((resolve) =>
        canvas.toBlob(resolve, 'image/jpeg', 0.9),
      );
      if (!blob) throw new Error('no picture');
      return [...new Uint8Array(await blob.arrayBuffer())];
    },
    { width, height, sideways },
  );
  return Buffer.from(bytes);
}
