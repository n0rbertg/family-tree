import { describe, expect, it } from 'vitest';
import { apply, fitSize, turn, turnTransform, turnedSize, type Rotation } from './rotation';
import { moved, neighbours, isPhotoId } from './order';

describe('Forgatás', () => {
  it('turns a quarter clockwise each press, and round to the start after four', () => {
    const seen: Rotation[] = [];
    let rotation: Rotation = 0;
    for (let i = 0; i < 5; i += 1) {
      rotation = turn(rotation);
      seen.push(rotation);
    }
    expect(seen).toEqual([90, 180, 270, 0, 90]);
  });

  it('swaps the sides of a picture turned a quarter', () => {
    expect(turnedSize(4000, 3000, 0)).toEqual({ width: 4000, height: 3000 });
    expect(turnedSize(4000, 3000, 90)).toEqual({ width: 3000, height: 4000 });
    expect(turnedSize(4000, 3000, 180)).toEqual({ width: 4000, height: 3000 });
    expect(turnedSize(4000, 3000, 270)).toEqual({ width: 3000, height: 4000 });
  });

  it('draws the whole picture into the turned canvas, its top edge where the turn puts it', () => {
    const width = 400;
    const height = 300;
    const corners = (rotation: Rotation) => {
      const m = turnTransform(rotation, width, height);
      return {
        topLeft: apply(m, 0, 0),
        topRight: apply(m, width, 0),
        bottomLeft: apply(m, 0, height),
        bottomRight: apply(m, width, height),
      };
    };
    expect(corners(0)).toEqual({
      topLeft: [0, 0],
      topRight: [400, 0],
      bottomLeft: [0, 300],
      bottomRight: [400, 300],
    });
    // A quarter clockwise in a 300 x 400 canvas: the top edge is now the right edge.
    expect(corners(90)).toEqual({
      topLeft: [300, 0],
      topRight: [300, 400],
      bottomLeft: [0, 0],
      bottomRight: [0, 400],
    });
    expect(corners(180)).toEqual({
      topLeft: [400, 300],
      topRight: [0, 300],
      bottomLeft: [400, 0],
      bottomRight: [0, 0],
    });
    // Three quarters: the top edge is the left edge, read from the bottom up.
    expect(corners(270)).toEqual({
      topLeft: [0, 400],
      topRight: [0, 0],
      bottomLeft: [300, 400],
      bottomRight: [300, 0],
    });
    // Every corner inside the turned canvas.
    for (const rotation of [0, 90, 180, 270] as Rotation[]) {
      const size = turnedSize(width, height, rotation);
      for (const [x, y] of Object.values(corners(rotation))) {
        expect(x === 0 || x === size.width, `${rotation}: x ${x}`).toBe(true);
        expect(y === 0 || y === size.height, `${rotation}: y ${y}`).toBe(true);
      }
    }
  });

  it('fits a preview inside its longest side and never enlarges', () => {
    expect(fitSize(4000, 3000, 480)).toEqual({ width: 480, height: 360 });
    expect(fitSize(3000, 4000, 480)).toEqual({ width: 360, height: 480 });
    expect(fitSize(200, 100, 480)).toEqual({ width: 200, height: 100 });
    expect(fitSize(10000, 1, 480)).toEqual({ width: 480, height: 1 });
  });
});

describe('the order of the photos', () => {
  const a = 'a'.repeat(64);
  const b = 'b'.repeat(64);
  const c = 'c'.repeat(64);

  it('moves a photo one place earlier or later, and nowhere past either end', () => {
    expect(moved([a, b, c], b, -1)).toEqual([b, a, c]);
    expect(moved([a, b, c], b, 1)).toEqual([a, c, b]);
    expect(moved([a, b, c], a, -1)).toBeNull();
    expect(moved([a, b, c], c, 1)).toBeNull();
    expect(moved([a, b, c], 'd'.repeat(64), 1)).toBeNull();
  });

  it('keeps every photo exactly once (the server refuses anything else)', () => {
    const list = [a, b, c];
    const next = moved(list, c, -1) ?? [];
    expect([...next].sort()).toEqual([...list].sort());
    expect(list).toEqual([a, b, c]); // the list given is left as it was
  });

  it('names the photo before and after one, for "Előző fénykép" and "Következő fénykép"', () => {
    expect(neighbours([a, b, c], a)).toEqual({ previous: null, next: b, at: 0 });
    expect(neighbours([a, b, c], b)).toEqual({ previous: a, next: c, at: 1 });
    expect(neighbours([a, b, c], c)).toEqual({ previous: b, next: null, at: 2 });
    expect(neighbours([a], a)).toEqual({ previous: null, next: null, at: 0 });
    expect(neighbours([a, b], c)).toEqual({ previous: null, next: null, at: -1 });
  });

  it('knows a photo id when it sees one', () => {
    expect(isPhotoId(a)).toBe(true);
    expect(isPhotoId(a.toUpperCase())).toBe(false);
    expect(isPhotoId(a.slice(1))).toBe(false);
  });
});
