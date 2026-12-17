// Types of the whole-tree layout ("Mindenki a fán", everybody on one map).
// The view imports these as types only, so nothing of the layout chunk is
// pulled into the main bundle by them.

import type { CardSubject, Rect, Size, TreeLayout } from '../engine';

export interface WholeOptions {
  /** As for the standard engine: the size of a person's card or a reference card. */
  cardSize: (subject: CardSubject) => Size;
  /** 1 for the normal text size, 1.25 for A+; every gap grows with it. */
  textScale: number;
}

/** The heading over a separate branch of the family (a group of two or more people). */
export interface GroupLabel {
  key: string;
  /** Left end of the text's baseline, in layout coordinates. */
  x: number;
  y: number;
  /** Font size of the heading in layout px (18 at text scale 1). */
  fontPx: number;
  /** How many people the branch has (for "Külön családág ({n} személy)"). */
  count: number;
}

/** A transform from layout coordinates to the screen: screen = layout * k + (x, y). */
export interface ScreenTransform {
  x: number;
  y: number;
  k: number;
}

export interface HiddenCounts {
  left: number;
  right: number;
  up: number;
  down: number;
}

/**
 * Finds what is in a part of a whole-tree layout without looking at every
 * box: rows of boxes sorted by x, lines by row band and left end.
 */
export interface RowIndex {
  /**
   * The boxes (indices into `boxes`, in reading order) and the lines
   * (indices into `links`, ascending) whose rectangles touch `rect`, in
   * layout coordinates. The same test as `intersects` of viewport.ts.
   */
  query(rect: Rect): { boxes: number[]; links: number[] };
  /**
   * What is not completely in view: exactly `hiddenCards` of viewport.ts,
   * given the usable area of the window in screen px (the window less the
   * strips under the edge buttons and the margin).
   */
  hiddenCounts(transform: ScreenTransform, area: Rect): HiddenCounts;
  /** The index of the person's one card in `boxes`. */
  boxOf(personId: string): number | undefined;
}

/**
 * Everybody on one map. Unlike a standard layout the origin is not the
 * focus person (see `wholeLayout`), and `generation` of a box is its
 * absolute row, 0 at the top.
 */
export interface WholeLayout extends TreeLayout {
  kind: 'whole';
  /** How many rows (generations) the map has. */
  rows: number;
  /** How many people are on it (each one card). */
  people: number;
  labels: readonly GroupLabel[];
  rowIndex: RowIndex;
  /** Person id to the index of the person's card in `boxes`. */
  boxOf: ReadonlyMap<string, number>;
}
