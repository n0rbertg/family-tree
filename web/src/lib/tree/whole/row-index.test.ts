// The row index of a whole-tree layout finds exactly what a look at every box
// and every line finds: in 500 random windows at both text sizes.
import { describe, expect, it } from 'vitest';
import { hiddenCards, intersects, VIEW_MARGIN, type Transform, type Viewport } from '../viewport';
import { wholeLayout } from './layout';
import { cardSizes, fixture } from './testing';

function random(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return state / 2 ** 32;
  };
}

describe('row index', () => {
  for (const textScale of [1, 1.25]) {
    it(`matches a brute-force search in 500 windows at text scale ${textScale}`, () => {
      const layout = wholeLayout(fixture('big'), {
        cardSize: cardSizes({ textScale, viewportWidth: 1280 }),
        textScale,
      });
      const { bounds } = layout;
      const next = random(textScale * 1000);
      for (let n = 0; n < 500; n++) {
        const k = 0.6 + next() * 1.4;
        const viewport: Viewport = {
          width: 320 + Math.round(next() * 1600),
          height: 400 + Math.round(next() * 700),
          inset: { top: 56, right: 72, bottom: 64, left: 72 },
        };
        // Somewhere over the map, a little beyond its edges too.
        const cx = bounds.x - 500 + next() * (bounds.width + 1000);
        const cy = bounds.y - 300 + next() * (bounds.height + 600);
        const transform: Transform = {
          k,
          x: viewport.width / 2 - cx * k,
          y: viewport.height / 2 - cy * k,
        };
        const rect = {
          x: -transform.x / k,
          y: -transform.y / k,
          width: viewport.width / k,
          height: viewport.height / k,
        };
        const found = layout.rowIndex.query(rect);
        const boxes = layout.boxes.flatMap((box, i) => (intersects(rect, box) ? [i] : []));
        const links = layout.links.flatMap((link, i) => {
          const xs = link.points.map((p) => p.x);
          const ys = link.points.map((p) => p.y);
          const box = {
            x: Math.min(...xs),
            y: Math.min(...ys),
            width: Math.max(...xs) - Math.min(...xs),
            height: Math.max(...ys) - Math.min(...ys),
          };
          return intersects(rect, box) ? [i] : [];
        });
        expect(found.boxes, `window ${n}`).toEqual(boxes);
        expect(found.links, `window ${n}`).toEqual(links);

        const area = {
          x: viewport.inset.left + VIEW_MARGIN,
          y: viewport.inset.top + VIEW_MARGIN,
          width: viewport.width - viewport.inset.left - viewport.inset.right - 2 * VIEW_MARGIN,
          height: viewport.height - viewport.inset.top - viewport.inset.bottom - 2 * VIEW_MARGIN,
        };
        expect(layout.rowIndex.hiddenCounts(transform, area), `window ${n}`).toEqual(
          hiddenCards(layout, transform, viewport),
        );
      }
    });
  }

  it('finds every person’s card', () => {
    const layout = wholeLayout(fixture('small'), {
      cardSize: cardSizes({ textScale: 1, viewportWidth: 1280 }),
      textScale: 1,
    });
    layout.boxes.forEach((box, i) => {
      if (box.kind === 'person') expect(layout.rowIndex.boxOf(box.personId)).toBe(i);
    });
    expect(layout.rowIndex.boxOf('NOBODY')).toBeUndefined();
  });
});
