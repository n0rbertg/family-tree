// The layout engine adapter: the ONE interface between the tree view and
// whatever computes the positions (Topola today, see topola-engine.ts).
//
// An engine gets the view-model, the person in focus and a few options, and
// returns boxes and lines in one flat coordinate system. It draws nothing,
// measures no text and knows no language: the view tells it how big every
// card is (`cardSize`). Replacing the engine means writing one function with
// this signature; nothing else in the app imports an engine's own types.

import type { Person, TreeIndex } from './model';

export interface Size {
  width: number;
  height: number;
}

export interface Point {
  x: number;
  y: number;
}

export interface Rect extends Point, Size {}

/** Which parent a dashed "+ add" card stands for. */
export type GhostKind = 'father' | 'mother' | 'parent';

/** What a card shows, for `LayoutOptions.cardSize`. */
export type CardSubject =
  | { kind: 'person'; person: Person }
  | { kind: 'ghost'; ghost: GhostKind }
  /** A partner nobody has recorded, in a second or later family of a person. */
  | { kind: 'unknown' }
  /**
   * A "→ máshol a fán" card of the whole-tree view: a person who stands
   * elsewhere on the tree, shown again under a second parent family.
   */
  | { kind: 'reference'; person: Person };

export interface LayoutOptions {
  /** Generations of ancestors above the focus person; 0 for none. */
  generationsUp: number;
  /** Generations of descendants below the focus person; 0 for none. */
  generationsDown: number;
  /**
   * The size of the card of a person, a ghost or an unknown partner, in the
   * units of the layout (CSS px at zoom 1). The view measures its text here,
   * at the current text size.
   */
  cardSize: (subject: CardSubject) => Size;
  /**
   * Scales the gaps between cards and rows together with the text: 1 for the
   * normal size, 1.25 for A+.
   */
  textScale: number;
  /** Dashed "+ add" cards for the missing father and mother of the focus person. */
  ghostParents: boolean;
  /** Also climb the ancestors of the focus person's partner (the in-laws). */
  partnerAncestors: boolean;
  /**
   * The brothers and sisters of the focus person (the other children of the
   * parent family that is shown) in the focus person's row, each alone.
   * Only with at least one generation up.
   */
  siblings: boolean;
}

interface BoxBase extends Rect {
  /**
   * Identifies the box among the boxes of its layout, and the same card in
   * the layout of another focus person where the engine can tell (for keyed
   * rendering and transitions). Its text has no meaning.
   */
  key: string;
  /**
   * 0 for the row of the focus person, -1 for the parents, 1 for the
   * children. In a whole-tree layout (`whole/layout.ts`) it is the absolute
   * row instead: 0 for the top row, counting down, whoever is in focus.
   */
  generation: number;
}

export interface PersonBox extends BoxBase {
  kind: 'person';
  personId: string;
  focus: boolean;
  /**
   * How many boxes of this layout show this person: 1 normally, 2 or more
   * for somebody who is related along several lines. The view marks every
   * box whose count is above 1.
   */
  copies: number;
  /**
   * A brother or sister of the focus person: a child of the focus person's
   * parents, shown alone (without partner or children) in the focus
   * person's row. Absent for everybody else.
   */
  sibling?: true;
}

export interface GhostBox extends BoxBase {
  kind: 'ghost';
  ghost: GhostKind;
  /** The person whose parent is missing. */
  childId: string;
  /** The parent family that has a free place, or null if there is none yet. */
  familyId: string | null;
}

export interface UnknownBox extends BoxBase {
  kind: 'unknown';
  /** The family whose other partner is not recorded. */
  familyId: string;
}

/**
 * Whole-tree view only: a person who is related along a second line whose
 * line would be too long, shown under that line's parents as a card that
 * leads to the person's one real card. The standard engine never makes one.
 */
export interface ReferenceBox extends BoxBase {
  kind: 'reference';
  /** The person the card stands for (their real card is elsewhere). */
  personId: string;
  /** The parent family the card hangs from. */
  familyId: string;
}

export type Box = PersonBox | GhostBox | UnknownBox | ReferenceBox;

export interface Link {
  key: string;
  /**
   * `descent` joins parents and a child, `couple` the two partners of a
   * family, `remarriage` a person and a further partner, `sibling` the focus
   * person and a brother or sister whose parents are not on record (a
   * family without parents: the line runs over the row, as it would under
   * parents).
   */
  kind: 'descent' | 'couple' | 'remarriage' | 'sibling';
  /** Corner points of the line. */
  points: Point[];
  /** Whether one end is a ghost or unknown card. */
  tentative: boolean;
}

export interface TreeLayout {
  /** The id of the engine that made the layout. */
  engine: string;
  /** Boxes in drawing order. The centre of the focus person's box is (0, 0). */
  boxes: Box[];
  links: Link[];
  /** The smallest rectangle around all boxes and links; zero-sized if empty. */
  bounds: Rect;
  /**
   * What the engine could not use and left out (a cycle, a reference to a
   * missing person), as short codes for logs and tests. Empty normally.
   */
  problems: string[];
}

export interface TreeEngine {
  /** Short name, e.g. `topola`. */
  readonly id: string;
  /**
   * Lays out the hourglass of the focus person: ancestors above, descendants
   * below, partners beside, and the brothers and sisters (the other children
   * of the parent family that is shown) in the focus person's row, as long
   * as at least one generation up is asked for. Pure: the same input gives
   * the same layout, and nothing is drawn or kept. An unknown focus id gives
   * an empty layout.
   */
  layout(index: TreeIndex, focusId: string, options: LayoutOptions): TreeLayout;
}

/** Gaps of the layout at text scale 1, in CSS px. */
export const SPACING = {
  /** Between the two partners of a couple. */
  couple: 16,
  /** Between neighbouring couples or single people of one row. */
  sibling: 28,
  /** Between the rows of two generations. */
  generation: 56,
} as const;

export function rectOf(boxes: readonly Rect[]): Rect {
  if (boxes.length === 0) return { x: 0, y: 0, width: 0, height: 0 };
  let x0 = Infinity;
  let y0 = Infinity;
  let x1 = -Infinity;
  let y1 = -Infinity;
  for (const box of boxes) {
    x0 = Math.min(x0, box.x);
    y0 = Math.min(y0, box.y);
    x1 = Math.max(x1, box.x + box.width);
    y1 = Math.max(y1, box.y + box.height);
  }
  return { x: x0, y: y0, width: x1 - x0, height: y1 - y0 };
}
