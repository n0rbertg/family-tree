// The whole map's limit of movement (keep.ts, `limitAround`): the usual one, and wherever
// the middle of the centred card is in the window.
import { describe, expect, it } from 'vitest';
import { constrain, type Viewport } from '../viewport';
import { limitAround as keepInView } from './keep';

const viewport = (width: number, height: number): Viewport => ({
  width,
  height,
  inset: { top: 0, right: 0, bottom: 0, left: 0 },
});

describe('limitAround', () => {
  // A map 2,000 px tall whose top row is the centred card, in a window 290 px
  // high (a phone with "Nézet" open): the usual view had the card low in the
  // window (its ghost parents above), and the switch keeps it there (P1),
  // although less than 120 px of the map show below its top.
  const bounds = { x: 0, y: 0, width: 3000, height: 2000 };
  const card = { x: 100, y: 0, width: 160, height: 88 };
  const size = viewport(390, 290);

  it('keeps the card where it is while its middle is in the window', () => {
    const kept = { x: 20, y: 200, k: 1 };
    expect(constrain(kept, bounds, size).y).toBe(170);
    expect(keepInView(kept, bounds, size, card)).toEqual(kept);
  });

  it('stops where the middle of the card would leave the window', () => {
    expect(keepInView({ x: 20, y: 260, k: 1 }, bounds, size, card).y).toBe(246);
  });

  it('is the usual limit everywhere else', () => {
    for (const wanted of [
      { x: 20, y: -5000, k: 1 },
      { x: 5000, y: 0, k: 1 },
      { x: -9000, y: 100, k: 0.9 },
    ]) {
      expect(keepInView(wanted, bounds, size, card)).toEqual(constrain(wanted, bounds, size));
    }
  });
});
