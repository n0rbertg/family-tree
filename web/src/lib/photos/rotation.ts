// "Forgatás": quarter turns clockwise, shown in the preview and sent with the
// upload as `?rotate=` (docs/API.md: on top of what the camera's own
// orientation mark says, which the server always applies, as the browser
// does when it draws the preview).

export type Rotation = 0 | 90 | 180 | 270;

/** One press of Forgatás: a quarter turn clockwise, round to the start after four. */
export function turn(rotation: Rotation): Rotation {
  return ((rotation + 90) % 360) as Rotation;
}

/** The size of a picture after the turn: a quarter turn swaps its sides. */
export function turnedSize(width: number, height: number, rotation: Rotation) {
  return rotation === 90 || rotation === 270 ? { width: height, height: width } : { width, height };
}

/**
 * The size a preview of a picture is drawn at: the whole picture, its longer
 * side at most `longest`, never larger than the picture itself; at least 1.
 */
export function fitSize(width: number, height: number, longest: number) {
  const scale = Math.min(1, longest / Math.max(width, height, 1));
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  };
}

/**
 * The transform (as `CanvasRenderingContext2D.setTransform(a, b, c, d, e,
 * f)`) that draws a picture of `width` x `height` (as it is to be drawn,
 * before the turn) into a canvas of the turned size, turned clockwise.
 */
export function turnTransform(
  rotation: Rotation,
  width: number,
  height: number,
): [number, number, number, number, number, number] {
  switch (rotation) {
    case 90:
      // The top edge becomes the right edge: (x, y) → (height − y, x).
      return [0, 1, -1, 0, height, 0];
    case 180:
      return [-1, 0, 0, -1, width, height];
    case 270:
      // The top edge becomes the left edge: (x, y) → (y, width − x).
      return [0, -1, 1, 0, 0, width];
    default:
      return [1, 0, 0, 1, 0, 0];
  }
}

/** Where a point of the picture lands under a transform (for the tests and for checking by eye). */
export function apply(
  [a, b, c, d, e, f]: [number, number, number, number, number, number],
  x: number,
  y: number,
): [number, number] {
  return [a * x + c * y + e, b * x + d * y + f];
}
