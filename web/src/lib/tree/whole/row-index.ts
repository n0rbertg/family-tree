// What a window shows of a whole-tree layout, found without looking at every
// box: the boxes are in reading order (row, then x), so every row is one run
// of them sorted by x; the lines are kept per row band, sorted by left end.

import type { Box, Link, Rect } from '../engine';
import type { HiddenCounts, RowIndex, ScreenTransform } from './types';

/** Half a pixel of tolerance, as in viewport.ts. */
const SLACK = 0.5;

interface Row {
  start: number;
  end: number;
  top: number;
  /** Lowest bottom edge of the row's boxes. */
  bottom: number;
  /** Whether all boxes of the row have the same height (the usual case). */
  even: boolean;
}

interface Band {
  /** Link indices sorted by their left end. */
  links: number[];
  minX: Float64Array;
  /** The widest line of the band. */
  span: number;
  /** The lowest point of any line of the band. */
  bottom: number;
  top: number;
}

function bbox(link: Link): { x0: number; y0: number; x1: number; y1: number } {
  let x0 = Infinity;
  let y0 = Infinity;
  let x1 = -Infinity;
  let y1 = -Infinity;
  for (const p of link.points) {
    x0 = Math.min(x0, p.x);
    y0 = Math.min(y0, p.y);
    x1 = Math.max(x1, p.x);
    y1 = Math.max(y1, p.y);
  }
  return { x0, y0, x1, y1 };
}

/** First index in [lo, hi) for which `test` holds, given that it holds for a suffix. */
function firstTrue(lo: number, hi: number, test: (i: number) => boolean): number {
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (test(mid)) hi = mid;
    else lo = mid + 1;
  }
  return lo;
}

/**
 * The index of a layout whose boxes are in reading order (by `generation`,
 * then x) and do not overlap within a row.
 */
export function buildRowIndex(layout: { boxes: readonly Box[]; links: readonly Link[] }): RowIndex {
  const { boxes, links } = layout;
  const rows: Row[] = [];
  const boxOf = new Map<string, number>();
  boxes.forEach((box, i) => {
    if (box.kind === 'person') boxOf.set(box.personId, i);
    const last = rows[rows.length - 1];
    const before = boxes[i - 1];
    if (last && before && before.generation === box.generation) {
      last.end = i + 1;
      last.top = Math.min(last.top, box.y);
      last.bottom = Math.max(last.bottom, box.y + box.height);
      if (box.height !== before.height || box.y !== before.y) last.even = false;
    } else {
      rows.push({ start: i, end: i + 1, top: box.y, bottom: box.y + box.height, even: true });
    }
  });

  // Lines by the row band their top is in (the band of a row runs from its
  // top to the next row's top; lines above the first row go with it).
  const tops = rows.map((row) => row.top);
  const bandOf = (y: number): number =>
    Math.max(0, firstTrue(0, tops.length, (i) => tops[i]! > y) - 1);
  const boxesOfLinks = links.map(bbox);
  const grouped: number[][] = rows.map(() => []);
  if (grouped.length === 0 && links.length > 0) grouped.push([]);
  links.forEach((_, i) => grouped[bandOf(boxesOfLinks[i]!.y0)]!.push(i));
  const bands: Band[] = grouped.map((list, b) => {
    list.sort((a, c) => boxesOfLinks[a]!.x0 - boxesOfLinks[c]!.x0 || a - c);
    let span = 0;
    let bottom = -Infinity;
    for (const i of list) {
      const box = boxesOfLinks[i]!;
      span = Math.max(span, box.x1 - box.x0);
      bottom = Math.max(bottom, box.y1);
    }
    return {
      links: list,
      minX: Float64Array.from(list, (i) => boxesOfLinks[i]!.x0),
      span,
      bottom,
      top: b === 0 ? -Infinity : (tops[b] ?? -Infinity),
    };
  });

  const intersects = (a: Rect, x0: number, y0: number, x1: number, y1: number): boolean =>
    a.x <= x1 && x0 <= a.x + a.width && a.y <= y1 && y0 <= a.y + a.height;

  return {
    query(rect) {
      const found: number[] = [];
      for (const row of rows) {
        if (row.top > rect.y + rect.height) break;
        if (row.bottom < rect.y) continue;
        // Boxes of a row do not overlap, so their right edges are sorted too.
        const from = firstTrue(row.start, row.end, (i) => {
          const box = boxes[i]!;
          return box.x + box.width >= rect.x;
        });
        for (let i = from; i < row.end; i++) {
          const box = boxes[i]!;
          if (box.x > rect.x + rect.width) break;
          if (intersects(rect, box.x, box.y, box.x + box.width, box.y + box.height)) found.push(i);
        }
      }
      const lines: number[] = [];
      for (const band of bands) {
        if (band.top > rect.y + rect.height) break;
        if (band.bottom < rect.y) continue;
        const from = firstTrue(0, band.links.length, (k) => band.minX[k]! >= rect.x - band.span);
        for (let k = from; k < band.links.length; k++) {
          if (band.minX[k]! > rect.x + rect.width) break;
          const i = band.links[k]!;
          const box = boxesOfLinks[i]!;
          if (intersects(rect, box.x0, box.y0, box.x1, box.y1)) lines.push(i);
        }
      }
      lines.sort((a, b) => a - b);
      return { boxes: found, links: lines };
    },

    hiddenCounts(transform: ScreenTransform, area: Rect): HiddenCounts {
      // The same arithmetic as hiddenCards in viewport.ts, a row at a time.
      const { x, y, k } = transform;
      let up = 0;
      let down = 0;
      let left = 0;
      let right = 0;
      const areaBottom = area.y + area.height;
      const areaRight = area.x + area.width;
      for (const row of rows) {
        const start = row.top * k + y;
        if (row.even) {
          const end = row.bottom * k + y;
          if (start < area.y - SLACK) up++;
          else if (end > areaBottom + SLACK) down++;
          if (end <= area.y || start >= areaBottom) continue;
          const notLeft = firstTrue(
            row.start,
            row.end,
            (i) => !(boxes[i]!.x * k + x < area.x - SLACK),
          );
          left += notLeft - row.start;
          const beyond = firstTrue(
            notLeft,
            row.end,
            (i) => (boxes[i]!.x + boxes[i]!.width) * k + x > areaRight + SLACK,
          );
          right += row.end - beyond;
          continue;
        }
        let isUp = false;
        let isDown = false;
        for (let i = row.start; i < row.end; i++) {
          const box = boxes[i]!;
          const top = box.y * k + y;
          const bottom = (box.y + box.height) * k + y;
          if (top < area.y - SLACK) isUp = true;
          else if (bottom > areaBottom + SLACK) isDown = true;
          if (bottom <= area.y || top >= areaBottom) continue;
          if (box.x * k + x < area.x - SLACK) left++;
          else if ((box.x + box.width) * k + x > areaRight + SLACK) right++;
        }
        if (isUp) up++;
        if (isDown) down++;
      }
      return { left, right, up, down };
    },

    boxOf(personId) {
      return boxOf.get(personId);
    },
  };
}
