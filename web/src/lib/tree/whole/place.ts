// Step 6 of the whole-tree layout: x positions by contour packing.
//
// Rows of cards and the channels between them are "slots": card row r is
// slot 2r, the channel below it slot 2r+1. A subtree's contour holds, for
// every slot it reaches, its leftmost and rightmost extent. The contour of a
// unit includes its cards, the horizontal lines to its children ("buses")
// and the drop points of its families, so packing subtrees by their contours
// keeps cards apart and keeps every bus off every other bus and drop.

import { SPACING, type Size } from '../engine';
import type { Forest } from './forest';
import type { UnitGraph } from './units';

/** Where the line to the children of a family starts. */
export interface Drop {
  /** Relative to the centre of the unit. */
  x: number;
  /**
   * `line`: from the line between two neighbouring partners; `card`: from
   * the bottom of a card (one partner, or partners with others between
   * them); `none`: a family without partners (no cards, only a bus).
   */
  from: 'line' | 'card' | 'none';
  /** The member whose card it starts under (`card`), or the left one of the couple (`line`). */
  member: number;
}

/** The cards of a unit side by side, relative to its centre. */
export interface UnitShape {
  width: number;
  /** Left edge of each member's card. */
  left: number[];
  sizes: Size[];
  drops: Map<string, Drop>;
}

export function unitShapes(
  graph: UnitGraph,
  sizeOf: (personId: string) => Size,
  textScale: number,
): UnitShape[] {
  const gap = SPACING.couple * textScale;
  return graph.units.map((unit) => {
    const sizes = unit.members.map(sizeOf);
    const width =
      sizes.reduce((sum, size) => sum + size.width, 0) + gap * Math.max(0, sizes.length - 1);
    const left: number[] = [];
    let x = -width / 2;
    for (const size of sizes) {
      left.push(x);
      x += size.width + gap;
    }
    const drops = new Map<string, Drop>();
    if (unit.phantom) {
      for (const familyId of unit.families) drops.set(familyId, { x: 0, from: 'none', member: -1 });
      return { width: 0, left, sizes, drops };
    }
    const at = new Map(unit.members.map((id, i) => [id, i]));
    // Families that start at the same place are spread a little, so that two
    // lines never run on top of each other.
    const byPlace = new Map<string, string[]>();
    const base = new Map<string, Drop>();
    for (const familyId of unit.families) {
      const positions = (graph.partners.get(familyId) ?? []).map((id) => at.get(id) ?? 0);
      const [a = 0, b] = positions;
      let drop: Drop;
      if (b === undefined) {
        drop = { x: left[a]! + sizes[a]!.width / 2, from: 'card', member: a };
      } else if (Math.abs(a - b) === 1) {
        const l = Math.min(a, b);
        drop = { x: left[l]! + sizes[l]!.width + gap / 2, from: 'line', member: l };
      } else {
        const outer = unit.outer.get(familyId);
        const m = outer !== undefined ? (at.get(outer) ?? Math.max(a, b)) : Math.max(a, b);
        drop = { x: left[m]! + sizes[m]!.width / 2, from: 'card', member: m };
      }
      base.set(familyId, drop);
      const place = `${drop.from}|${drop.member}`;
      const list = byPlace.get(place);
      if (list) list.push(familyId);
      else byPlace.set(place, [familyId]);
    }
    for (const familyId of unit.families) {
      const drop = base.get(familyId)!;
      const list = byPlace.get(`${drop.from}|${drop.member}`)!;
      const k = list.indexOf(familyId);
      const count = list.length;
      let x = drop.x;
      if (count > 1) {
        x =
          drop.from === 'line'
            ? drop.x - gap / 2 + (gap * (k + 1)) / (count + 1)
            : drop.x + (k - (count - 1) / 2) * 12 * textScale;
      }
      drops.set(familyId, { ...drop, x });
    }
    return { width, left, sizes, drops };
  });
}

/** Centre x of a member's card, relative to the unit's centre. */
export function memberCentre(shape: UnitShape, member: number): number {
  return shape.left[member]! + shape.sizes[member]!.width / 2;
}

/** Left and right extent per slot; slots before `top` or past the arrays are empty. */
interface Contour {
  top: number;
  l: number[];
  r: number[];
}

function widen(contour: Contour, slot: number, lo: number, hi: number): void {
  if (contour.l.length === 0) {
    contour.top = slot;
  } else if (slot < contour.top) {
    const pad = contour.top - slot;
    contour.l.unshift(...new Array<number>(pad).fill(NaN));
    contour.r.unshift(...new Array<number>(pad).fill(NaN));
    contour.top = slot;
  }
  const i = slot - contour.top;
  while (contour.l.length <= i) {
    contour.l.push(NaN);
    contour.r.push(NaN);
  }
  const l = contour.l[i]!;
  const r = contour.r[i]!;
  contour.l[i] = Number.isNaN(l) ? lo : Math.min(l, lo);
  contour.r[i] = Number.isNaN(r) ? hi : Math.max(r, hi);
}

function mergeInto(target: Contour, source: Contour, offset: number): void {
  source.l.forEach((lo, i) => {
    if (!Number.isNaN(lo)) widen(target, source.top + i, lo + offset, source.r[i]! + offset);
  });
}

/** How far right `item` must go to clear `acc` by the gaps; undefined if they share no slot. */
function clearance(
  acc: Contour,
  item: Contour,
  cardGap: number,
  channelGap: number,
): number | undefined {
  let need: number | undefined;
  item.l.forEach((lo, i) => {
    if (Number.isNaN(lo)) return;
    const slot = item.top + i;
    const right = acc.r[slot - acc.top];
    if (right === undefined || Number.isNaN(right)) return;
    const shift = right + (slot % 2 === 0 ? cardGap : channelGap) - lo;
    if (need === undefined || shift > need) need = shift;
  });
  return need;
}

function extent(contour: Contour): { lo: number; hi: number } {
  let lo = Infinity;
  let hi = -Infinity;
  contour.l.forEach((l, i) => {
    if (Number.isNaN(l)) return;
    lo = Math.min(lo, l);
    hi = Math.max(hi, contour.r[i]!);
  });
  return { lo, hi };
}

export interface PlaceInput {
  graph: UnitGraph;
  rank: Int32Array;
  forest: Forest;
  shapes: UnitShape[];
  /** Size of the reference card of a link's child. */
  referenceSize: (linkIndex: number) => Size;
  textScale: number;
}

export interface Placement {
  /** Centre x of every unit. */
  unitX: Float64Array;
  /** Centre x of every reference card, by link index. */
  referenceX: Map<number, number>;
  /** Per group: left and right end of everything in it. */
  groupExtent: { lo: number; hi: number }[];
  /**
   * `under-row:<unit id>`: something placed under a unit reaches up into its
   * row or its lines (forest.ts must never let that happen; tests check).
   */
  problems: string[];
}

type Item =
  | { kind: 'unit'; unit: number; family: string; link: number }
  | { kind: 'reference'; link: number; family: string }
  | { kind: 'guest'; unit: number };

/**
 * Places every unit and reference card. `references` are the links drawn as
 * reference cards; every other cross link is a line and takes no room.
 */
export function place(input: PlaceInput, references: ReadonlySet<number>): Placement {
  const { graph, rank, forest, shapes, textScale: s } = input;
  const { units, links } = graph;
  const unitX = new Float64Array(units.length);
  const referenceX = new Map<number, number>();
  const problems: string[] = [];
  /** Offsets of a unit's items from its centre, for the second (absolute) pass. */
  const placedItems: { item: Item; offset: number }[][] = units.map(() => []);

  const cardGap = SPACING.sibling * s;
  const familyGap = 2 * SPACING.sibling * s;
  const channelGap = SPACING.couple * s;

  const itemsOf = (u: number): Item[] => {
    const items: Item[] = [];
    for (const familyId of units[u]!.families) {
      for (const linkIndex of forest.entries.get(familyId) ?? []) {
        const child = links[linkIndex]!.childUnit;
        if (forest.home[child] === linkIndex) {
          items.push({ kind: 'unit', unit: child, family: familyId, link: linkIndex });
          for (const guest of forest.guestsAfter.get(child) ?? []) {
            items.push({ kind: 'guest', unit: guest });
          }
        } else if (references.has(linkIndex)) {
          items.push({ kind: 'reference', link: linkIndex, family: familyId });
        }
      }
      for (const guest of forest.guestsAtEnd.get(familyId) ?? []) {
        items.push({ kind: 'guest', unit: guest });
      }
    }
    return items;
  };

  const gapBetween = (before: Item, item: Item): number => {
    if (before.kind === 'guest' || item.kind === 'guest') return familyGap;
    return before.family === item.family ? cardGap : familyGap;
  };

  /**
   * Packs items left to right, each as close to the ones before as the
   * contours allow. Returns the offsets of the items' reference points (the
   * first at 0) and the merged contour.
   */
  const pack = (
    items: readonly Item[],
    contours: readonly Contour[],
    gap: (before: Item, item: Item) => number,
  ): { offsets: number[]; contour: Contour } => {
    const acc: Contour = { top: 0, l: [], r: [] };
    const offsets: number[] = [];
    items.forEach((item, k) => {
      const contour = contours[k]!;
      let offset = 0;
      if (k > 0) {
        const g = gap(items[k - 1]!, item);
        const need = clearance(acc, contour, g, channelGap);
        if (need !== undefined) {
          offset = need;
        } else {
          const a = extent(acc);
          const c = extent(contour);
          offset = a.hi + g - c.lo;
        }
      }
      offsets.push(offset);
      mergeInto(acc, contour, offset);
    });
    return { offsets, contour: acc };
  };

  const referenceContour = (linkIndex: number): Contour => {
    const size = input.referenceSize(linkIndex);
    const row = rank[links[linkIndex]!.parentUnit]! + 1;
    return { top: 2 * row, l: [-size.width / 2], r: [size.width / 2] };
  };

  /** Where each unit's centre is, relative to its subtree's reference point. */
  const centreOf = new Float64Array(units.length);
  /**
   * The contour of a unit with everything below it, relative to the
   * subtree's reference point: the reference point of its first item, or
   * the unit's own centre if it has no items.
   */
  const subtree = (u: number): Contour => {
    const unit = units[u]!;
    const shape = shapes[u]!;
    const items = itemsOf(u);
    const contours = items.map((item) =>
      item.kind === 'reference' ? referenceContour(item.link) : subtree(item.unit),
    );
    const { offsets, contour: packed } = pack(items, contours, gapBetween);

    // The unit stands over its children: the middle of its drop points over
    // the middle of the children it is joined to.
    const attach = new Map<string, number[]>();
    items.forEach((item, k) => {
      if (item.kind === 'guest') return;
      const x =
        item.kind === 'unit'
          ? offsets[k]! +
            centreOf[item.unit]! +
            memberCentre(
              shapes[item.unit]!,
              units[item.unit]!.members.indexOf(links[item.link]!.child),
            )
          : offsets[k]!;
      const list = attach.get(item.family);
      if (list) list.push(x);
      else attach.set(item.family, [x]);
    });
    let centre = 0;
    if (attach.size > 0) {
      let aLo = Infinity;
      let aHi = -Infinity;
      let dLo = Infinity;
      let dHi = -Infinity;
      for (const [familyId, xs] of attach) {
        for (const x of xs) {
          aLo = Math.min(aLo, x);
          aHi = Math.max(aHi, x);
        }
        const drop = shape.drops.get(familyId)!.x;
        dLo = Math.min(dLo, drop);
        dHi = Math.max(dHi, drop);
      }
      centre = (aLo + aHi) / 2 - (dLo + dHi) / 2;
    }
    centreOf[u] = centre;
    placedItems[u] = items.map((item, k) => ({ item, offset: offsets[k]! }));

    const contour: Contour = { top: 0, l: [], r: [] };
    const row = 2 * rank[u]!;
    // Everything below a unit starts in the row under its lines.
    if (packed.l.length > 0 && packed.top < row + 2) problems.push(`under-row:${unit.id}`);
    if (shape.width > 0) widen(contour, row, centre - shape.width / 2, centre + shape.width / 2);
    // The channel below: the buses, and the drop of every family with children.
    for (const familyId of unit.families) {
      if (!forest.entries.has(familyId)) continue;
      const drop = centre + shape.drops.get(familyId)!.x;
      let lo = drop;
      let hi = drop;
      for (const x of attach.get(familyId) ?? []) {
        lo = Math.min(lo, x);
        hi = Math.max(hi, x);
      }
      widen(contour, row + 1, lo, hi);
    }
    mergeInto(contour, packed, 0);
    return contour;
  };

  /** How many people each subtree holds, guests included. */
  const weightOf = new Float64Array(units.length).fill(NaN);
  const weight = (u: number): number => {
    let w = weightOf[u]!;
    if (Number.isNaN(w)) {
      w = units[u]!.members.length;
      for (const { item } of placedItems[u]!) if (item.kind !== 'reference') w += weight(item.unit);
      weightOf[u] = w;
    }
    return w;
  };

  /**
   * Where the first group stands: its anchor is at x = 0. The anchor is
   * found from the top down: of the trees (then of the items under a unit)
   * take the one that holds the middle person, counted left to right, until
   * a unit with nothing below it; its centre is the anchor. Packing is
   * rigid, so a change moves, apart from the units above it that centre
   * again, only what lies on its far side from the anchor: at most about
   * half the group, and less the further out the change is (so a change
   * moves few cards sideways). The obvious origin, the first root's centre,
   * moves with every change below that root and would move nearly every
   * card.
   * Returns the anchor's x relative to the first root's reference point.
   */
  const anchorOf = (roots: readonly number[], offsets: readonly number[]): number => {
    const middle = <T>(list: readonly T[], weightOfItem: (item: T) => number): number => {
      const weights = list.map(weightOfItem);
      const total = weights.reduce((sum, w) => sum + w, 0);
      let sum = 0;
      for (let k = 0; k < list.length; k++) {
        sum += weights[k]!;
        // An exact half picks the item on the left.
        if (2 * sum >= total) return k;
      }
      return 0;
    };
    const k = middle(roots, weight);
    let u = roots[k]!;
    let x = offsets[k]!;
    for (;;) {
      const below = placedItems[u]!.filter(({ item }) => item.kind !== 'reference');
      if (below.length === 0) return x + centreOf[u]!;
      const pick = below[middle(below, ({ item }) => weight((item as { unit: number }).unit))]!;
      x += pick.offset;
      u = (pick.item as { unit: number }).unit;
    }
  };

  /** Reference point of every subtree, absolute. */
  const referenceOf = new Float64Array(units.length);
  const groupExtent: { lo: number; hi: number }[] = [];
  let right = 0;
  forest.topOrder.forEach((roots, g) => {
    const items: Item[] = roots.map((unit) => ({ kind: 'guest', unit }));
    const contours = roots.map(subtree);
    const { offsets, contour } = pack(items, contours, () => familyGap);
    const { lo, hi } = extent(contour);
    // The first group is placed by its anchor (below); every further group
    // stands to its right.
    const origin = g === 0 ? -anchorOf(roots, offsets) : right + 2 * 150 * s - lo;
    roots.forEach((root, k) => (referenceOf[root] = origin + offsets[k]!));
    groupExtent.push({ lo: origin + lo, hi: origin + hi });
    right = origin + hi;
  });

  // Absolute positions, from the roots down.
  const stack: number[] = forest.topOrder.flat();
  while (stack.length > 0) {
    const u = stack.pop()!;
    unitX[u] = referenceOf[u]! + centreOf[u]!;
    for (const { item, offset } of placedItems[u]!) {
      if (item.kind === 'reference') {
        referenceX.set(item.link, referenceOf[u]! + offset);
      } else {
        referenceOf[item.unit] = referenceOf[u]! + offset;
        stack.push(item.unit);
      }
    }
  }
  return { unitX, referenceX, groupExtent, problems };
}
