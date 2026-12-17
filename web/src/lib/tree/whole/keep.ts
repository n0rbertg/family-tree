// Where the whole map is shown: the view that keeps a card in its place (`anchorTransform`), and how far the map may be
// moved (`keepInView`, `limitAround`). Both are only needed while the switch is on, so they
// are in the chunk, not in the main file. The usual
// limit of viewport.ts (`constrain`: at least 120 px of the tree stay in the
// window) and, as well, wherever the middle of the centred card is in the
// window: the map is not lost while that card shows. So the switch keeps the
// centred card exactly where the usual view had it, also in a short window
// (a phone with "Nézet" open) where the usual view had ghost parents above
// it and less than 120 px of the map would show below its top.

import type { Rect } from '../engine';
import { constrain, type Transform, type Viewport } from '../viewport';
import type { WholeLayout } from './types';

/** `limitAround` for the centred person's card of the map (the usual limit if it has none). */
export function keepInView(
  transform: Transform,
  whole: WholeLayout,
  focusId: string,
  viewport: Viewport,
): Transform {
  const at = whole.boxOf.get(focusId);
  const card = at === undefined ? undefined : whole.boxes[at];
  return card
    ? limitAround(transform, whole.bounds, viewport, card)
    : constrain(transform, whole.bounds, viewport);
}

export function limitAround(
  transform: Transform,
  bounds: Rect,
  viewport: Viewport,
  card: Rect,
  keep = 120,
): Transform {
  const { k } = transform;
  const axis = (
    translate: number,
    start: number,
    size: number,
    windowSize: number,
    cardStart: number,
    cardSize: number,
  ): number => {
    // The usual limit, as `constrain` has it.
    const margin = Math.min(keep, size * k, windowSize);
    let min = margin - (start + size) * k;
    let max = windowSize - margin - start * k;
    if (min > max) min = max = (min + max) / 2;
    // Where the middle of the card is in the window; joined to the above
    // where the two meet, so that a drag never jumps.
    const middle = (cardStart + cardSize / 2) * k;
    if (-middle <= max && windowSize - middle >= min) {
      min = Math.min(min, -middle);
      max = Math.max(max, windowSize - middle);
    }
    return Math.min(max, Math.max(min, translate));
  };
  return {
    k,
    x: axis(transform.x, bounds.x, bounds.width, viewport.width, card.x, card.width),
    y: axis(transform.y, bounds.y, bounds.height, viewport.height, card.y, card.height),
  };
}

/**
 * The view that keeps a card where it is on the screen (and at its size)
 * when the card stands at `to` in a new layout and stood at `from` in the
 * one shown now: turning "Mindenki a fán" on or off, or a new whole-tree
 * layout after an edit.
 */
export function anchorTransform(view: Transform, from: Rect, to: Rect): Transform {
  const { x, y, k } = view;
  return {
    k,
    x: x + (from.x + from.width / 2 - (to.x + to.width / 2)) * k,
    y: y + (from.y + from.height / 2 - (to.y + to.height / 2)) * k,
  };
}
