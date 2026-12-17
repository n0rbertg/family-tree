// Where the tree sits in its window: pure arithmetic for "Centre", "Fit",
// the limits of panning, the "N more" edges and which part has to be drawn. A transform maps layout
// coordinates to the screen: screen = layout * k + (x, y).

import { rectOf, type Box, type Rect, type TreeLayout } from './engine';
import { BASE_FONT_PX, MIN_NAME_PX } from './card-metrics';

export interface Transform {
  x: number;
  y: number;
  k: number;
}

export interface Viewport {
  width: number;
  height: number;
  /** Strips along the edges that are covered by buttons. */
  inset: { top: number; right: number; bottom: number; left: number };
}

/** Space kept free between the tree and the edge of the usable area. */
export const VIEW_MARGIN = 8;
export const MAX_SCALE = 2;

/** The smallest zoom: names stay at least 16 px tall on the screen. */
export function minScale(textScale: number): number {
  return Math.min(1, MIN_NAME_PX / (BASE_FONT_PX * textScale));
}

interface Area {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** The window less the strips under the edge buttons and the margin, in screen px. */
export function usableArea(viewport: Viewport): Area {
  const { inset } = viewport;
  return {
    x: inset.left + VIEW_MARGIN,
    y: inset.top + VIEW_MARGIN,
    width: Math.max(0, viewport.width - inset.left - inset.right - 2 * VIEW_MARGIN),
    height: Math.max(0, viewport.height - inset.top - inset.bottom - 2 * VIEW_MARGIN),
  };
}

function centred(rect: Rect, area: Area, k: number): Transform {
  return {
    k,
    x: area.x + area.width / 2 - (rect.x + rect.width / 2) * k,
    y: area.y + area.height / 2 - (rect.y + rect.height / 2) * k,
  };
}

/**
 * Moves the view as little as possible so that the rectangle is inside the
 * usable area. One that is larger than the area is centred in it.
 */
export function ensureVisible(transform: Transform, rect: Rect, viewport: Viewport): Transform {
  const area = usableArea(viewport);
  const { k } = transform;
  const shift = (start: number, size: number, areaStart: number, areaSize: number): number => {
    if (size > areaSize) return areaStart + (areaSize - size) / 2 - start;
    if (start < areaStart) return areaStart - start;
    if (start + size > areaStart + areaSize) return areaStart + areaSize - (start + size);
    return 0;
  };
  return {
    k,
    x: transform.x + shift(rect.x * k + transform.x, rect.width * k, area.x, area.width),
    y: transform.y + shift(rect.y * k + transform.y, rect.height * k, area.y, area.height),
  };
}

function focusBox(layout: TreeLayout): Box | undefined {
  return layout.boxes.find((box) => box.kind === 'person' && box.focus);
}

/** The boxes of every generation, and the generations from the focus person outwards. */
function rowsOutwards(
  layout: TreeLayout,
  focus: Box,
): { rows: Map<number, Box[]>; order: number[] } {
  const rows = new Map<number, Box[]>();
  for (const box of layout.boxes) {
    const row = rows.get(box.generation);
    if (row) row.push(box);
    else rows.set(box.generation, [box]);
  }
  const order = [...rows.keys()].sort(
    (a, b) =>
      Math.abs(a - focus.generation) - Math.abs(b - focus.generation) ||
      // Parents before children.
      a - b,
  );
  return { rows, order };
}

/**
 * "Centre": full size (names at their real size), with the focus person and
 * as many of the nearest relatives as fit.
 *
 * Up and down, the rows nearest to the focus person are kept, parents before
 * children, as long as they fit in the height. Sideways, the cards of those
 * rows are taken one by one: the parents, then the partners, the children,
 * the brothers and sisters, the grandparents, …, each row from the focus
 * person outwards; a card that no longer fits beside what is already in view
 * is left to be panned to. So a family with twelve children (or a person
 * with eleven brothers and sisters) does not push the focus person, the
 * partner or the parents out of sight, and a later partner far away does
 * not cost the first partner the place.
 */
export function homeTransform(layout: TreeLayout, viewport: Viewport): Transform {
  const area = usableArea(viewport);
  const focus = focusBox(layout);
  if (!focus) return centred(layout.bounds, area, 1);
  const { rows, order } = rowsOutwards(layout, focus);

  let top = focus.y;
  let bottom = focus.y + focus.height;
  const keptRows: number[] = [];
  for (const generation of order) {
    const row = rectOf(rows.get(generation) ?? []);
    const nextTop = Math.min(top, row.y);
    const nextBottom = Math.max(bottom, row.y + row.height);
    if (generation !== focus.generation && nextBottom - nextTop > area.height) continue;
    top = nextTop;
    bottom = nextBottom;
    keptRows.push(generation);
  }

  // Across, card by card. The parents come first: on a phone two cards fit
  // side by side, and somebody with a partner on either side would otherwise
  // have one partner whole and one parent cut. Then the partners, then the
  // other rows from the nearest outwards.
  const middle = focus.x + focus.width / 2;
  let left = focus.x;
  let right = focus.x + focus.width;
  const parents = focus.generation - 1;
  const acrossOrder = keptRows.includes(parents)
    ? [parents, ...keptRows.filter((generation) => generation !== parents)]
    : keptRows;
  // The brothers and sisters are taken after the focus person's own children
  // (and after the partners, even where a sister stands nearer than a second
  // partner), before the grandparents: a brother must not cost the view one
  // of the person's own children.
  const isSibling = (box: Box): boolean => box.kind === 'person' && box.sibling === true;
  const nearest = (boxes: readonly Box[]): Box[] =>
    [...boxes].sort(
      (a, b) => Math.abs(a.x + a.width / 2 - middle) - Math.abs(b.x + b.width / 2 - middle),
    );
  const ownRow = rows.get(focus.generation) ?? [];
  const siblings = nearest(ownRow.filter(isSibling));
  const passes: Box[][] = [];
  for (const generation of acrossOrder) {
    passes.push(nearest((rows.get(generation) ?? []).filter((box) => !isSibling(box))));
    const after = keptRows.includes(focus.generation + 1) ? focus.generation + 1 : focus.generation;
    if (generation === after) passes.push(siblings);
  }
  for (const row of passes) {
    for (const box of row) {
      const nextLeft = Math.min(left, box.x);
      const nextRight = Math.max(right, box.x + box.width);
      if (nextRight - nextLeft > area.width) continue;
      left = nextLeft;
      right = nextRight;
    }
  }

  // A tree that fits as a whole is centred as a whole, lines included.
  const { bounds } = layout;
  const across = bounds.width <= area.width ? bounds : { x: left, width: right - left };
  const along = bounds.height <= area.height ? bounds : { y: top, height: bottom - top };
  const target: Rect = { x: across.x, width: across.width, y: along.y, height: along.height };
  return ensureVisible(centred(target, area, 1), focus, viewport);
}

/**
 * "Fit": the whole tree in view, but never zoomed out so far that names
 * drop below 16 px; a tree that is too big for that is shown at that limit
 * with the focus person in view.
 */
export function fitTransform(layout: TreeLayout, viewport: Viewport, textScale: number): Transform {
  const area = usableArea(viewport);
  const { bounds } = layout;
  if (bounds.width === 0 || bounds.height === 0) return centred(bounds, area, 1);
  const wanted = Math.min(area.width / bounds.width, area.height / bounds.height);
  const k = Math.min(1, Math.max(minScale(textScale), wanted));
  const transform = centred(bounds, area, k);
  const focus = focusBox(layout);
  return focus ? ensureVisible(transform, focus, viewport) : transform;
}

/**
 * Limits panning: at least `keep` px of the tree (or all of it, if it is
 * smaller) stay inside the window on every side, so it cannot be lost.
 */
export function constrain(
  transform: Transform,
  bounds: Rect,
  viewport: Viewport,
  keep = 120,
): Transform {
  const { k } = transform;
  const clampAxis = (
    translate: number,
    start: number,
    size: number,
    windowSize: number,
  ): number => {
    const margin = Math.min(keep, size * k, windowSize);
    // The far edge of the tree stays right of `margin`, the near edge left
    // of `windowSize - margin`.
    const min = margin - (start + size) * k;
    const max = windowSize - margin - start * k;
    return min > max ? (min + max) / 2 : Math.min(max, Math.max(min, translate));
  };
  return {
    k,
    x: clampAxis(transform.x, bounds.x, bounds.width, viewport.width),
    y: clampAxis(transform.y, bounds.y, bounds.height, viewport.height),
  };
}

export type Side = 'left' | 'right' | 'up' | 'down';

/** A box on the screen, along one axis. */
interface Span {
  start: number;
  end: number;
}

function onScreen(box: Rect, transform: Transform): { across: Span; along: Span } {
  const { x, y, k } = transform;
  return {
    across: { start: box.x * k + x, end: (box.x + box.width) * k + x },
    along: { start: box.y * k + y, end: (box.y + box.height) * k + y },
  };
}

/** Half a pixel of tolerance: positions are fractions. */
const SLACK = 0.5;

/**
 * What is not completely in view.
 *
 * `up` and `down` count generations: rows that are cut by the upper or lower
 * edge, or lie beyond it. `left` and `right` count cards (people, "+ add"
 * cards and unknown partners alike) of the rows that are on the screen at
 * least in part: a row that is out of sight is brought in with `up` or
 * `down` first, and its cards are counted then.
 */
export function hiddenCards(
  layout: TreeLayout,
  transform: Transform,
  viewport: Viewport,
): Record<Side, number> {
  const area = usableArea(viewport);
  const up = new Set<number>();
  const down = new Set<number>();
  let left = 0;
  let right = 0;
  for (const box of layout.boxes) {
    const { across, along } = onScreen(box, transform);
    if (along.start < area.y - SLACK) up.add(box.generation);
    else if (along.end > area.y + area.height + SLACK) down.add(box.generation);
    if (along.end <= area.y || along.start >= area.y + area.height) continue;
    if (across.start < area.x - SLACK) left++;
    else if (across.end > area.x + area.width + SLACK) right++;
  }
  return { left, right, up: up.size, down: down.size };
}

/**
 * Up or down by whole generations. The first row that was not completely
 * in view comes in, with as many rows beyond it as fit; where three or more
 * fit, the last row that was in view stays as well, so that one sees where
 * one came from. The rows brought in are complete and stand in the middle
 * (a strip of the row before or after may show at the edge).
 * Returns how far the tree has to move on the screen.
 */
function pageRows(rows: readonly Span[], window: Span, forwards: boolean): number {
  const size = window.end - window.start;
  const count = rows.length;
  const fits = (from: number, to: number): boolean => {
    const first = rows[from];
    const last = rows[to];
    return first !== undefined && last !== undefined && last.end - first.start <= size + SLACK;
  };
  let from: number;
  let to: number;
  if (forwards) {
    const hidden = rows.findIndex((row) => row.end > window.end + SLACK);
    if (hidden < 0) return 0;
    from = hidden > 0 && fits(hidden - 1, hidden + 1) ? hidden - 1 : hidden;
    to = from;
    while (to + 1 < count && fits(from, to + 1)) to++;
    while (from > 0 && fits(from - 1, to)) from--;
  } else {
    const hidden = rows.findLastIndex((row) => row.start < window.start - SLACK);
    if (hidden < 0) return 0;
    to = hidden < count - 1 && fits(hidden - 1, hidden + 1) ? hidden + 1 : hidden;
    from = to;
    while (from > 0 && fits(from - 1, to)) from--;
    while (to + 1 < count && fits(from, to + 1)) to++;
  }
  const first = rows[from];
  const last = rows[to];
  if (!first || !last) return 0;
  const spare = Math.max(0, size - (last.end - first.start));
  return window.start + spare / 2 - first.start;
}

/**
 * The view after one press of an edge button. Sideways: about a window
 * further, but never so far that the nearest card that was not completely
 * in view is skipped, nor past the last card. Up and down: by whole rows
 * (see `pageRows`). So pressing the same edge again and again shows
 * everything on that side, completely, one after the other, and no part of
 * the tree is reached by dragging only.
 */
export function revealTransform(
  layout: TreeLayout,
  transform: Transform,
  viewport: Viewport,
  side: Side,
): Transform {
  const area = usableArea(viewport);
  const forwards = side === 'right' || side === 'down';
  if (side === 'up' || side === 'down') {
    const byGeneration = new Map<number, Span>();
    for (const box of layout.boxes) {
      const { along } = onScreen(box, transform);
      const row = byGeneration.get(box.generation);
      if (row) {
        row.start = Math.min(row.start, along.start);
        row.end = Math.max(row.end, along.end);
      } else {
        byGeneration.set(box.generation, { ...along });
      }
    }
    const rows = [...byGeneration.values()].sort((a, b) => a.start - b.start);
    const shift = pageRows(rows, { start: area.y, end: area.y + area.height }, forwards);
    return { k: transform.k, x: transform.x, y: transform.y + shift };
  }
  const window: Span = { start: area.x, end: area.x + area.width };
  // The hidden card nearest to the window decides: going forwards the one
  // that starts first, going back the one that ends last.
  let nearest: Span | undefined;
  let furthest: Span | undefined;
  for (const box of layout.boxes) {
    const { across, along } = onScreen(box, transform);
    if (along.end <= area.y || along.start >= area.y + area.height) continue;
    if (forwards) {
      if (across.end <= window.end + SLACK) continue;
      if (!nearest || across.start < nearest.start) nearest = across;
      if (!furthest || across.end > furthest.end) furthest = across;
    } else {
      if (across.start >= window.start - SLACK) continue;
      if (!nearest || across.end > nearest.end) nearest = across;
      if (!furthest || across.start < furthest.start) furthest = across;
    }
  }
  if (!nearest || !furthest) return transform;
  const step = (window.end - window.start) * 0.8;
  // `needed` brings the far edge of the card in, `allowed` keeps its near
  // edge in, `rest` is what there is on that side at all.
  const needed = forwards ? nearest.end - window.end : window.start - nearest.start;
  const allowed = forwards ? nearest.start - window.start : window.end - nearest.end;
  const rest = forwards ? furthest.end - window.end : window.start - furthest.start;
  const shift = Math.max(needed, Math.min(step, allowed, rest)) * (forwards ? -1 : 1);
  return { k: transform.k, x: transform.x + shift, y: transform.y };
}

/** The part of the layout a window shows, in the coordinates of the layout. */
export function shownRect(transform: Transform, viewport: Viewport): Rect {
  const { x, y, k } = transform;
  return { x: -x / k, y: -y / k, width: viewport.width / k, height: viewport.height / k };
}

/**
 * What has to be drawn for a view that rests at `from` or moves from there
 * to `to`: everything both windows show and what lies between them, and
 * `margin` px (on the screen) around that.
 */
export function drawnRect(
  from: Transform,
  to: Transform,
  viewport: Viewport,
  margin: number,
): Rect {
  const a = shownRect(from, viewport);
  const b = shownRect(to, viewport);
  const pad = margin / Math.min(from.k, to.k);
  const x = Math.min(a.x, b.x) - pad;
  const y = Math.min(a.y, b.y) - pad;
  return {
    x,
    y,
    width: Math.max(a.x + a.width, b.x + b.width) + pad - x,
    height: Math.max(a.y + a.height, b.y + b.height) + pad - y,
  };
}

export function contains(outer: Rect, inner: Rect): boolean {
  return (
    inner.x >= outer.x &&
    inner.y >= outer.y &&
    inner.x + inner.width <= outer.x + outer.width &&
    inner.y + inner.height <= outer.y + outer.height
  );
}

export function intersects(a: Rect, b: Rect): boolean {
  return (
    a.x <= b.x + b.width && b.x <= a.x + a.width && a.y <= b.y + b.height && b.y <= a.y + a.height
  );
}
