// The chosen picture in the browser: opened from a blob: address (the only
// kind the Content-Security-Policy lets an image come from besides the site,
// `img-src 'self' blob:`), drawn turned into the preview's canvas, and, for a
// kind the server does not take but this browser can read (a HEIC on
// Safari), drawn once more into a JPEG. The blob: address is given back as
// soon as the picture is decoded, so that the file is not held twice.
//
// The browser applies a camera's orientation mark when it draws (CSS
// `image-orientation: from-image`, the default), as the server does, so the
// preview shows what the server will store.
import { fitSize, turnedSize, turnTransform, type Rotation } from './rotation';

/** The longest side of the JPEG made of a picture the server does not take (the server stores at most 2560). */
export const CONVERT_LONGEST = 2560;

/** Opens a picture; null when this browser cannot read it. */
export function openPicture(file: Blob): Promise<HTMLImageElement | null> {
  return new Promise((resolve) => {
    const address = URL.createObjectURL(file);
    const image = new Image();
    image.decoding = 'async';
    const done = (ok: boolean): void => {
      URL.revokeObjectURL(address);
      resolve(ok && image.naturalWidth > 0 && image.naturalHeight > 0 ? image : null);
    };
    image.onload = () => {
      // Decoded before the address goes, so that drawing it later needs no file.
      image.decode().then(
        () => done(true),
        () => done(false),
      );
    };
    image.onerror = () => done(false);
    image.src = address;
  });
}

/** Draws the picture turned into the canvas, its longer side at most `longest` CSS pixels. */
export function drawTurned(
  canvas: HTMLCanvasElement,
  image: HTMLImageElement,
  rotation: Rotation,
  longest: number,
): void {
  const ratio = Math.min(2, Math.max(1, window.devicePixelRatio || 1));
  const drawn = fitSize(image.naturalWidth, image.naturalHeight, Math.round(longest * ratio));
  const turned = turnedSize(drawn.width, drawn.height, rotation);
  canvas.width = turned.width;
  canvas.height = turned.height;
  const context = canvas.getContext('2d');
  if (!context) return;
  context.setTransform(...turnTransform(rotation, drawn.width, drawn.height));
  context.drawImage(image, 0, 0, drawn.width, drawn.height);
  context.setTransform(1, 0, 0, 1, 0, 0);
  canvas.dataset['rotation'] = String(rotation);
}

/** A JPEG of the picture as it is (not turned: the turn goes with the upload); null if it cannot be made. */
export function toJpeg(image: HTMLImageElement): Promise<Blob | null> {
  const size = fitSize(image.naturalWidth, image.naturalHeight, CONVERT_LONGEST);
  const canvas = document.createElement('canvas');
  canvas.width = size.width;
  canvas.height = size.height;
  const context = canvas.getContext('2d');
  if (!context) return Promise.resolve(null);
  // A picture with transparent parts goes on white, as the server flattens it.
  context.fillStyle = '#ffffff';
  context.fillRect(0, 0, size.width, size.height);
  context.drawImage(image, 0, 0, size.width, size.height);
  return new Promise((resolve) => canvas.toBlob((blob) => resolve(blob), 'image/jpeg', 0.92));
}
