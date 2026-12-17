// The whole-tree view's part of TreeView.svelte that is needed only once the
// chunk is in: where the view goes when a layout arrives (`arrive`), and the whole map itself, made once per
// tree, language, text size and card width (`wholeMaps`). Kept here, not in
// the main file, so that the usual view's bundle does not grow by it.

import { format, t, type Lang } from '../../i18n';
import type { CardFits } from '../card-fits';
import type { CardMetrics, MeasureText } from '../card-metrics';
import type { Box, Link, Rect, TreeLayout } from '../engine';
import type { TreeIndex } from '../model';
import {
  intersects,
  shownRect,
  usableArea,
  type Side,
  type Transform,
  type Viewport,
} from '../viewport';
import { anchorTransform } from './keep';
import { wholeLayout } from './layout';
import { referenceSizes, type ReferenceSizes } from './reference-fit';
import type { HiddenCounts, WholeLayout } from './types';

export function isWhole(layout: TreeLayout): layout is WholeLayout {
  return 'rowIndex' in layout;
}

function personBox(of: TreeLayout, id: string): Box | undefined {
  return of.boxes.find((box) => box.kind === 'person' && box.personId === id);
}

/** What the view showed last (TreeView's `shown`). */
export interface Shown {
  layout: TreeLayout;
  focusId: string;
  /**
   * Shown where the card was before (the switch turned on or off, a new
   * whole map), so that a window of another size does not move it either.
   */
  anchored: boolean;
  /** At its "Középre" place, and nobody has moved it since. */
  home: boolean;
}

export interface Arrival {
  layout: TreeLayout;
  start: Transform;
  target: Transform;
  glide: boolean;
  anchored?: boolean;
  home?: boolean;
}

export interface ArrivalInput {
  next: TreeLayout;
  before: Shown | undefined;
  focusId: string;
  /** Where the view is now. */
  view: Transform;
  area: Viewport;
  /** The "Középre" view of `next`. */
  target: Transform;
  /** A glide (or drag) is under way. */
  moving: boolean;
  /** The switch was on when the tree was shown: the first whole map is an arrival. */
  fromStart: boolean;
  /** How far the view may be moved. */
  limit: (wanted: Transform, of: TreeLayout, area: Viewport) => Transform;
}

/**
 * Where the view goes when a layout arrives, for every case the whole map
 * has a part in; undefined for the usual view's own cases, which TreeView
 * handles as it always has.
 */
export function arrive(input: ArrivalInput): Arrival | undefined {
  const { next, before, focusId, view, area, target, limit } = input;
  const nextWhole = isWhole(next);
  // The same layout in a window of another size. On the whole map, and
  // after the switch, the view stays where it is: opening "Nézet" or a
  // taller bar must not move the card.
  if (before && before.layout === next && before.focusId === focusId) {
    if (!(before.anchored || nextWhole) || input.moving) return undefined;
    // Still at its "Középre" place (the bar below the map took its height
    // after the map arrived, or nobody has moved it since): on to the new
    // one, without a glide, so that "Középre", Keresés and the panel's
    // relatives end where "Középre" would put the card.
    if (before.home) return { layout: next, start: target, target, glide: false, home: true };
    const stay = limit(view, next, area);
    return { layout: next, start: stay, target: stay, glide: false, anchored: true };
  }
  // "Mindenki a fán" turned on or off, or a new whole map (an edit, the text
  // size, the language): the centred card stays exactly where it is on the
  // screen, and nothing glides.
  const beforeWhole = before !== undefined && isWhole(before.layout);
  const firstWhole = input.fromStart && nextWhole && !beforeWhole;
  if (before && before.focusId === focusId && !firstWhole && (nextWhole || beforeWhole)) {
    const from = personBox(before.layout, focusId);
    const to = personBox(next, focusId);
    if (from && to) {
      const start = limit(anchorTransform(view, from, to), next, area);
      return { layout: next, start, target: start, glide: false, anchored: true };
    }
  }
  if (!nextWhole) return undefined;
  // The map shown for the first time (a new page, back from Keresés or the
  // person page): until somebody moves it, a bar that takes its height
  // afterwards moves it on to its new "Középre" place (above).
  const jump: Arrival = { layout: next, start: target, target, glide: false, home: !beforeWhole };
  const old = before && before.focusId !== focusId ? personBox(before.layout, focusId) : undefined;
  // Only from where it could be seen (as in the usual view).
  if (!old || !intersects(old, shownRect(view, area))) return jump;
  // The card has the same place on both maps: the view glides from where it is.
  const fresh = personBox(next, focusId);
  if (!fresh) return jump;
  return { layout: next, start: anchorTransform(view, old, fresh), target, glide: true };
}

export interface WholeMap {
  layout: WholeLayout;
  sizes: ReferenceSizes;
  /** How many whole layouts were made (the page shows it for the tests). */
  run: number;
}

/**
 * The whole map, made anew only when what it depends on changes. A window
 * of another width gives the same cards on a desktop (and a new `metrics`
 * object): no new map for that. Throws if the layout fails.
 */
export function wholeMaps(): (
  index: TreeIndex,
  lang: Lang,
  textScale: number,
  measure: MeasureText,
  metrics: CardMetrics,
  fits: CardFits,
) => WholeMap {
  let key: unknown[] = [];
  let last: WholeMap | null = null;
  let runs = 0;
  return (index, lang, textScale, measure, metrics, fits) => {
    const next = [index, lang, textScale, measure, ...Object.values(metrics)];
    if (last && next.length === key.length && next.every((v, i) => v === key[i])) return last;
    const sizes = referenceSizes(fits, lang, metrics, measure);
    const layout = wholeLayout(index, { cardSize: sizes.size, textScale });
    key = next;
    last = { layout, sizes, run: ++runs };
    return last;
  };
}

// --- what the view draws and says on the whole map ---------------------------

/** The edges' words ("← Balra"): see EdgeWord.svelte. */
export const EDGE_WORDS = {
  left: 'tree.edge.left',
  right: 'tree.edge.right',
  up: 'tree.edge.up',
  down: 'tree.edge.down',
} as const;

const EDGE_LABELS = {
  left: 'tree.more.leftLabel',
  right: 'tree.more.rightLabel',
  up: 'tree.more.upLabel',
  down: 'tree.more.downLabel',
} as const;

/** The same for one ("1 more generation", not "1 more generations"). */
const EDGE_LABELS_ONE = {
  left: 'tree.more.leftLabel.one',
  right: 'tree.more.rightLabel.one',
  up: 'tree.more.upLabel.one',
  down: 'tree.more.downLabel.one',
} as const;

/** An edge button's label on the whole map: its word, then the exact count. */
export function edgeLabel(lang: Lang, side: Side, count: number): string {
  const labels = count === 1 ? EDGE_LABELS_ONE : EDGE_LABELS;
  return `${t(lang, EDGE_WORDS[side])}: ${format(lang, labels[side], { n: count })}`;
}

/** The boxes and lines near the window (`drawn`, in layout px), found with the row index. */
export function cull(whole: WholeLayout, drawn: Rect): { boxes: Box[]; links: Link[] } {
  const found = whole.rowIndex.query(drawn);
  return {
    boxes: found.boxes.map((i) => whole.boxes[i]!),
    links: found.links.map((i) => whole.links[i]!),
  };
}

/** How many people are beyond each edge of the window. */
export function hidden(whole: WholeLayout, view: Transform, viewport: Viewport): HiddenCounts {
  return whole.rowIndex.hiddenCounts(view, usableArea(viewport));
}

/** What the live region says when the whole map has come (`shown` is it) or gone. */
export function announce(lang: Lang, shown: TreeLayout): string {
  return isWhole(shown)
    ? format(lang, 'tree.everyone.shown', { n: shown.people })
    : t(lang, 'tree.everyone.hidden');
}

/** The map's name for screen readers. */
export function summary(lang: Lang, whole: WholeLayout): string {
  return format(lang, 'tree.everyone.summary', { n: whole.people, g: whole.rows });
}

/**
 * Keeps the bar as it was in the usual view while the whole map is shown
 * (the switch must not move under the finger that ticked it). Called just
 * before the map is shown, while the bar still has the usual view's edges: on a wide bar the edges keep their widths
 * (`--edge-width`), whose words are narrower than "még 3"; on a narrow one
 * the sheet's generations row, which the map hides, leaves its height
 * (`--generations-row`) to the edges' words (see TreeView's CSS).
 */
export function freezeBar(bar: HTMLElement): void {
  const keep = (element: HTMLElement, property: string, px: number | undefined): void => {
    if (px) element.style.setProperty(property, `${px}px`);
    else element.style.removeProperty(property);
  };
  for (const button of bar.querySelectorAll<HTMLElement>('.more')) {
    keep(button, '--edge-width', button.getBoundingClientRect().width);
  }
  keep(bar, '--generations-row', bar.querySelector('.generations')?.getBoundingClientRect().height);
}
