// Step 7 of the whole-tree layout: rows and channels in y, and the lines.
//
// Lines run only in the channels between rows and in the drop under their
// own couple, so no line passes through a card:
// - couple: between two neighbouring partners, at half the card height;
// - remarriage: from a person over the cards in between to a further partner;
// - bus: from the couple (or a single parent's card) down to the family's
//   horizontal line in the channel below;
// - descent: from the bus down to each child's card (or reference card);
// - cross: a second parent family's line, from its drop down to an extra
//   track below the buses, across, and down to the child.

import { SPACING, type Box, type Link, type Point, type ReferenceBox } from '../engine';
import type { Forest } from './forest';
import { idCmp } from './order';
import { memberCentre, type Placement, type UnitShape } from './place';
import type { UnitGraph } from './units';

/** The longest a cross line may run sideways, in layout px at text scale 1 (about two windows). */
export const SPAN_LIMIT = 1800;
/** Gap between extra tracks below the buses, at text scale 1. */
export const TRACK_STEP = 10;

/** Where on the child's card a cross line ends: a quarter in from the middle, alternating sides. */
const CROSS_ENDS = [0.25, -0.25, 0.375, -0.375, 0.125, -0.125];

export interface RouteInput {
  graph: UnitGraph;
  rank: Int32Array;
  rows: number;
  forest: Forest;
  shapes: UnitShape[];
  textScale: number;
}

export interface CrossLine {
  link: number;
  /** x of the drop of the parent family, and of the end on the child's card. */
  from: number;
  to: number;
}

/** The cross links that are drawn as lines (not reference cards), with their ends in x. */
export function crossLines(
  input: RouteInput,
  placement: Placement,
  references: ReadonlySet<number>,
): CrossLine[] {
  const { graph, rank, forest, shapes } = input;
  const { units, links } = graph;
  const lines: CrossLine[] = [];
  forest.crossOf.forEach((list, u) => {
    const endsOf = new Map<string, number>();
    for (const linkIndex of list) {
      if (references.has(linkIndex)) continue;
      const link = links[linkIndex]!;
      if (rank[link.parentUnit] !== rank[u]! - 1) continue;
      const member = units[u]!.members.indexOf(link.child);
      const k = endsOf.get(link.child) ?? 0;
      endsOf.set(link.child, k + 1);
      const shape = shapes[u]!;
      const width = shape.sizes[member]!.width;
      const from =
        placement.unitX[link.parentUnit]! + shapes[link.parentUnit]!.drops.get(link.family)!.x;
      const to =
        placement.unitX[u]! +
        memberCentre(shape, member) +
        (CROSS_ENDS[k % CROSS_ENDS.length] ?? 0) * width;
      lines.push({ link: linkIndex, from, to });
    }
  });
  return lines;
}

/**
 * Levels of the buses of one unit's families in their channel, as steps
 * from the middle: a family whose children are all left of its drop goes
 * left, and of those the leftmost drop runs highest; to the right the
 * mirror image; families that stand over their children run lowest. With
 * the families in the order of their drops (and their children in the same
 * order), no bus crosses another family's drop or lines.
 */
export function busLevels(
  families: readonly ({ start: number; min: number; max: number } | undefined)[],
): { levels: number[]; count: number } {
  const left: number[] = [];
  const right: number[] = [];
  const over: number[] = [];
  families.forEach((family, i) => {
    if (!family) return;
    if (family.start > family.max) left.push(i);
    else if (family.start < family.min) right.push(i);
    else over.push(i);
  });
  const levels = families.map(() => 0);
  left.forEach((family, level) => (levels[family] = level));
  [...right].reverse().forEach((family, level) => (levels[family] = level));
  const sideways = Math.max(left.length, right.length);
  for (const family of over) levels[family] = sideways;
  return { levels, count: sideways + (over.length > 0 ? 1 : 0) };
}

/** Greedy interval colouring: the lowest free track for each line, left end first. */
export function assignTracks(
  lines: readonly { lo: number; hi: number; key: string }[],
  gap: number,
): { track: number[]; count: number } {
  const order = lines
    .map((_, i) => i)
    .sort((a, b) => lines[a]!.lo - lines[b]!.lo || idCmp(lines[a]!.key, lines[b]!.key));
  const ends: number[] = [];
  const track = new Array<number>(lines.length).fill(0);
  for (const i of order) {
    const line = lines[i]!;
    let t = ends.findIndex((end) => end + gap < line.lo);
    if (t < 0) {
      t = ends.length;
      ends.push(line.hi);
    } else {
      ends[t] = line.hi;
    }
    track[i] = t;
  }
  return { track, count: ends.length };
}

export interface Drawing {
  boxes: Box[];
  links: Link[];
  /** Top of every row. */
  rowTop: number[];
  /** Height of the cards of every row. */
  rowHeight: number[];
}

/** Everything in its final place: cards, reference cards and lines. */
export function draw(
  input: RouteInput,
  placement: Placement,
  references: ReadonlySet<number>,
  lines: readonly CrossLine[],
  referenceSize: (linkIndex: number) => { width: number; height: number },
  origin: number,
): Drawing {
  const { graph, rank, rows, forest, shapes, textScale: s } = input;
  const { units, links } = graph;
  const boxes: Box[] = [];

  // --- cards, rounded to whole pixels; drops move with their cards --------
  const shift = new Float64Array(units.length);
  const cardOf = new Map<string, Box>();
  units.forEach((unit, u) => {
    const shape = shapes[u]!;
    const exact = placement.unitX[u]! - origin + (shape.left[0] ?? 0);
    shift[u] = Math.round(exact) - exact - origin;
    unit.members.forEach((id, i) => {
      const box: Box = {
        kind: 'person',
        key: `person|${id}`,
        personId: id,
        focus: false,
        copies: 1,
        generation: rank[u]!,
        x: placement.unitX[u]! + shift[u]! + shape.left[i]!,
        y: 0,
        width: shape.sizes[i]!.width,
        height: shape.sizes[i]!.height,
      };
      boxes.push(box);
      cardOf.set(id, box);
    });
  });
  const referenceOf = new Map<number, ReferenceBox>();
  for (const linkIndex of references) {
    const link = links[linkIndex]!;
    const size = referenceSize(linkIndex);
    const box: ReferenceBox = {
      kind: 'reference',
      key: `ref|${link.family}|${link.child}`,
      personId: link.child,
      familyId: link.family,
      generation: rank[link.parentUnit]! + 1,
      x: Math.round(placement.referenceX.get(linkIndex)! - origin - size.width / 2),
      y: 0,
      width: size.width,
      height: size.height,
    };
    boxes.push(box);
    referenceOf.set(linkIndex, box);
  }

  // --- rows and channels in y -----------------------------------------------
  const rowHeight = new Array<number>(rows).fill(0);
  for (const box of boxes) {
    rowHeight[box.generation] = Math.max(rowHeight[box.generation]!, box.height);
  }
  const unitAbs = (u: number): number => placement.unitX[u]! + shift[u]!;
  const dropAbs = (u: number, familyId: string): number =>
    unitAbs(u) + shapes[u]!.drops.get(familyId)!.x;
  const crossEnds = lines.map((line) => {
    const link = links[line.link]!;
    const u = link.childUnit;
    const card = cardOf.get(link.child)!;
    const centre =
      placement.unitX[u]! + memberCentre(shapes[u]!, units[u]!.members.indexOf(link.child));
    return {
      from: dropAbs(link.parentUnit, link.family),
      to: card.x + card.width / 2 + (line.to - centre),
    };
  });
  const trackOf = new Array<number>(lines.length).fill(0);
  const tracks = new Array<number>(rows).fill(0);
  {
    const byChannel = new Map<number, number[]>();
    lines.forEach((line, i) => {
      const r = rank[links[line.link]!.parentUnit]!;
      const list = byChannel.get(r);
      if (list) list.push(i);
      else byChannel.set(r, [i]);
    });
    for (const [r, list] of byChannel) {
      const { track, count } = assignTracks(
        list.map((i) => {
          const { from, to } = crossEnds[i]!;
          const link = links[lines[i]!.link]!;
          return {
            lo: Math.min(from, to),
            hi: Math.max(from, to),
            key: `${link.child}|${link.family}`,
          };
        }),
        8 * s,
      );
      list.forEach((i, k) => (trackOf[i] = track[k]!));
      tracks[r] = count;
    }
  }
  // Partners who do not stand side by side: a dashed line over the cards in
  // between ("remarriage"). Lines of one unit that share some width stand
  // at different heights, a wider one over a narrower one (greedy, the
  // narrowest first), so that no two run on top of each other.
  interface Arc {
    key: string;
    unit: number;
    /** Where it leaves the partner who was there first, and where it lands. */
    start: number;
    end: number;
    level: number;
  }
  const arcs: Arc[] = [];
  const arcLevels = new Array<number>(rows).fill(0);
  units.forEach((unit, u) => {
    const own: (Omit<Arc, 'start' | 'end' | 'level'> & {
      inner: Box;
      target: Box;
      lo: number;
      hi: number;
      family: string;
    })[] = [];
    for (const familyId of unit.families) {
      const partners = graph.partners.get(familyId) ?? [];
      if (partners.length !== 2) continue;
      const [i, j] = partners.map((id) => unit.members.indexOf(id)).sort((a, b) => a - b) as [
        number,
        number,
      ];
      if (j - i === 1) continue;
      const a = cardOf.get(unit.members[i]!)!;
      const b = cardOf.get(unit.members[j]!)!;
      const outer = unit.outer.get(familyId) ?? unit.members[j]!;
      const outerAt = unit.members.indexOf(outer);
      const inner = outerAt === j ? a : b;
      const target = outerAt === j ? b : a;
      own.push({
        key: `couple|${familyId}|${unit.members[i]!}|${unit.members[j]!}`,
        unit: u,
        inner,
        target,
        lo: a.x,
        hi: b.x + b.width,
        family: familyId,
      });
    }
    own.sort((p, q) => p.hi - p.lo - (q.hi - q.lo) || p.lo - q.lo || idCmp(p.family, q.family));
    const placed: { lo: number; hi: number; level: number }[] = [];
    for (const arc of own) {
      let level = 1;
      for (const other of placed) {
        if (other.lo < arc.hi && arc.lo < other.hi) level = Math.max(level, other.level + 1);
      }
      placed.push({ lo: arc.lo, hi: arc.hi, level });
      // Both ends a little in from the edge that faces the other partner, so
      // that the line meets neither the line from the partner's parents
      // (at the middle of the card) nor another such line.
      const inset = 12 * s * (level - 1);
      const rightward = arc.inner.x < arc.target.x;
      arcs.push({
        key: arc.key,
        unit: u,
        level,
        start: rightward ? arc.inner.x + arc.inner.width - inset : arc.inner.x + inset,
        end: rightward ? arc.target.x + inset : arc.target.x + arc.target.width - inset,
      });
      arcLevels[rank[u]!] = Math.max(arcLevels[rank[u]!]!, level);
    }
  });

  const rowTop = new Array<number>(rows).fill(0);
  for (let r = 1; r < rows; r++) {
    // Room for the remarriage lines of row r above it, under the lines of
    // the channel.
    rowTop[r] = Math.round(
      rowTop[r - 1]! +
        rowHeight[r - 1]! +
        SPACING.generation * s +
        TRACK_STEP * s * tracks[r - 1]! +
        TRACK_STEP * s * Math.max(0, arcLevels[r]! - 1),
    );
  }
  const channelTop = (r: number): number => rowTop[r]! + rowHeight[r]!;
  // The first tree's root card is centred on y = 0.
  const first = forest.topOrder[0]?.[0];
  const firstRow = first === undefined ? 0 : rank[first]!;
  const top0 = -Math.round(rowTop[firstRow]! + rowHeight[firstRow]! / 2);
  for (let r = 0; r < rows; r++) rowTop[r] = rowTop[r]! + top0;
  for (const box of boxes) box.y = rowTop[box.generation]!;

  // --- lines ----------------------------------------------------------------
  const result: Link[] = [];
  const busY = new Map<string, number>();
  const dropTop = (u: number, familyId: string): number => {
    const drop = shapes[u]!.drops.get(familyId)!;
    const r = rank[u]!;
    if (drop.from === 'line') {
      const a = shapes[u]!.sizes[drop.member]!;
      const b = shapes[u]!.sizes[drop.member + 1] ?? a;
      return rowTop[r]! + Math.min(a.height, b.height) / 2;
    }
    if (drop.from === 'card') return rowTop[r]! + shapes[u]!.sizes[drop.member]!.height;
    return busY.get(familyId) ?? channelTop(r);
  };

  /** Per channel (by the row above it): where the lines down to the children are. */
  const descentsBelow = new Map<number, number[]>();
  units.forEach((unit, u) => {
    const r = rank[u]!;
    // Couples and further partners.
    const pairs = new Set<string>();
    for (const familyId of unit.families) {
      const own = graph.partners.get(familyId) ?? [];
      if (own.length !== 2) continue;
      const [i, j] = own.map((id) => unit.members.indexOf(id)).sort((a, b) => a - b) as [
        number,
        number,
      ];
      const a = cardOf.get(unit.members[i]!)!;
      const b = cardOf.get(unit.members[j]!)!;
      const key = `couple|${familyId}|${a.kind === 'person' ? a.personId : ''}|${b.kind === 'person' ? b.personId : ''}`;
      if (j - i === 1) {
        if (pairs.has(`${i}`)) continue;
        pairs.add(`${i}`);
        const y = rowTop[r]! + Math.min(a.height, b.height) / 2;
        result.push({
          key,
          kind: 'couple',
          points: [
            { x: a.x + a.width, y },
            { x: b.x, y },
          ],
          tentative: false,
        });
      }
    }

    // Buses and lines to the children (and to reference cards).
    const hanging = unit.families.map((familyId) => {
      const xs: { x: number; id: string; top: number }[] = [];
      for (const linkIndex of forest.entries.get(familyId) ?? []) {
        const link = links[linkIndex]!;
        if (forest.home[link.childUnit] === linkIndex) {
          const card = cardOf.get(link.child)!;
          xs.push({ x: card.x + card.width / 2, id: link.child, top: card.y });
        } else {
          const box = referenceOf.get(linkIndex);
          if (box) xs.push({ x: box.x + box.width / 2, id: link.child, top: box.y });
        }
      }
      return xs;
    });
    const spans = unit.families.map((familyId, k) => {
      const xs = hanging[k]!;
      if (xs.length === 0) return undefined;
      return {
        start: dropAbs(u, familyId),
        min: Math.min(...xs.map((c) => c.x)),
        max: Math.max(...xs.map((c) => c.x)),
      };
    });
    const { levels, count } = busLevels(spans);
    const step = count > 1 ? Math.min(8, 24 / (count - 1)) * s : 0;
    unit.families.forEach((familyId, k) => {
      const span = spans[k];
      if (!span) return;
      const y =
        channelTop(r) + (SPACING.generation / 2) * s + ((levels[k] ?? 0) - (count - 1) / 2) * step;
      busY.set(familyId, y);
      const points: Point[] = [];
      if (unit.phantom) {
        points.push({ x: span.min, y }, { x: span.max, y });
      } else {
        const x = span.start;
        points.push({ x, y: dropTop(u, familyId) }, { x, y });
        if (span.min < x) points.push({ x: span.min, y });
        if (span.max > x) points.push({ x: span.max, y });
      }
      result.push({
        key: `bus|${familyId}`,
        kind: unit.phantom ? 'sibling' : 'descent',
        points,
        tentative: false,
      });
      for (const child of hanging[k]!) {
        const list = descentsBelow.get(r);
        if (list) list.push(child.x);
        else descentsBelow.set(r, [child.x]);
        result.push({
          key: `descent|${familyId}|${child.id}`,
          kind: unit.phantom ? 'sibling' : 'descent',
          points: [
            { x: child.x, y },
            { x: child.x, y: child.top },
          ],
          tentative: false,
        });
      }
    });
  });

  for (const arc of arcs) {
    const y = rowTop[rank[arc.unit]!]!;
    const top = y - TRACK_STEP * s * arc.level;
    result.push({
      key: arc.key,
      kind: 'remarriage',
      points: [
        { x: arc.start, y },
        { x: arc.start, y: top },
        { x: arc.end, y: top },
        { x: arc.end, y },
      ],
      tentative: false,
    });
  }

  // Cross lines, on their tracks.
  lines.forEach((line, i) => {
    const link = links[line.link]!;
    const card = cardOf.get(link.child)!;
    const { from, to } = crossEnds[i]!;
    const r = rank[link.parentUnit]!;
    const y = channelTop(r) + (SPACING.generation - 6) * s + TRACK_STEP * s * trackOf[i]!;
    const start = { x: from, y: dropTop(link.parentUnit, link.family) };
    // The line goes down from the drop, past the buses of the channel. Where
    // a line to another family's child comes down at that very place, it
    // leaves the drop a few pixels aside, so that the two are not one line
    // (which would make that child look like a child of this family too).
    const taken = (x: number): boolean =>
      (descentsBelow.get(r) ?? []).some((d) => Math.abs(d - x) < 1);
    let down = from;
    if (taken(from)) {
      const way = to < from ? -1 : 1;
      for (let k = 1; k <= 8 && taken(down); k++) down = from + way * 8 * s * k;
    }
    const points: Point[] = [start];
    if (down !== from) {
      // Aside first: just under the cards, above the buses.
      const aside = busY.get(link.family) ?? channelTop(r) + 8 * s;
      points.push({ x: from, y: aside }, { x: down, y: aside });
    }
    if (down === to) points.push({ x: to, y: card.y });
    else points.push({ x: down, y }, { x: to, y }, { x: to, y: card.y });
    result.push({
      key: `cross|${link.family}|${link.child}`,
      kind: 'descent',
      points,
      tentative: false,
    });
  });

  return { boxes, links: result, rowTop, rowHeight };
}
