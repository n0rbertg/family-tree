// Tests only: reads a whole layout the way a person looks at it, from the
// drawing alone, and compares what it shows with the data. It finds cards on
// top of each other, lines through cards, lines drawn on top of each other,
// a child's line that starts on two families' lines at once, and a drawn
// parent-child relation that is not in the data (or one in the data that is
// not drawn). The layout's own promises are checked by `audit` (testing.ts);
// this check is independent of how the layout is built.

import type { Box, Link, Point } from '../engine';
import type { TreeIndex } from '../model';
import type { WholeLayout } from './types';

type Rect = { x: number; y: number; width: number; height: number };
const E = 0.51;

function onTop(b: Rect, p: Point): boolean {
  return Math.abs(p.y - b.y) < E && p.x >= b.x - E && p.x <= b.x + b.width + E;
}

function onBottom(b: Rect, p: Point): boolean {
  return Math.abs(p.y - (b.y + b.height)) < E && p.x >= b.x - E && p.x <= b.x + b.width + E;
}

/** An axis-parallel piece of line through the inside of a card. */
function through(b: Rect, x0: number, y0: number, x1: number, y1: number): boolean {
  if (y0 === y1) {
    return y0 > b.y + E && y0 < b.y + b.height - E && x1 > b.x + E && x0 < b.x + b.width - E;
  }
  if (x0 === x1) {
    return x0 > b.x + E && x0 < b.x + b.width - E && y1 > b.y + E && y0 < b.y + b.height - E;
  }
  return true;
}

const personOf = (b: Box): string =>
  b.kind === 'person' || b.kind === 'reference' ? b.personId : '?';

function push<K, V>(map: Map<K, V[]>, key: K, value: V): void {
  const list = map.get(key);
  if (list) list.push(value);
  else map.set(key, [value]);
}

interface Piece {
  key: string;
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

/**
 * Everything wrong with the drawing, as text (empty when nothing is).
 * `textScale` sets the smallest gap between two cards of a row (16 px at 1).
 */
export function geometryErrors(index: TreeIndex, layout: WholeLayout, textScale = 1): string[] {
  const errors: string[] = [];
  const err = (message: string): void => {
    if (errors.length < 60) errors.push(message);
  };
  const people = new Map<string, Box>();
  for (const b of layout.boxes) {
    if (b.kind === 'person') {
      if (people.has(b.personId)) err(`twice:${b.personId}`);
      people.set(b.personId, b);
    } else if (b.kind === 'reference') {
      const person = index.persons.get(b.personId);
      if (!person || !person.famc.includes(b.familyId)) err(`reference-not-a-parent:${b.key}`);
    } else {
      err(`unexpected-box:${b.key}`);
    }
  }
  for (const id of index.persons.keys()) if (!people.has(id)) err(`missing:${id}`);

  // Rows: one y per row, rows below each other.
  const rowY = new Map<number, number>();
  for (const b of layout.boxes) {
    const y = rowY.get(b.generation);
    if (y === undefined) rowY.set(b.generation, b.y);
    else if (y !== b.y) err(`row-y:${b.key}`);
  }

  // Cards on top of each other, or too close in a row.
  const sorted = [...layout.boxes].sort((a, b) => a.x - b.x);
  for (let i = 0; i < sorted.length; i++) {
    const a = sorted[i]!;
    for (let j = i + 1; j < sorted.length; j++) {
      const b = sorted[j]!;
      if (b.x >= a.x + a.width + 16 * textScale - 1) break;
      if (!(b.y < a.y + a.height && a.y < b.y + b.height)) continue;
      const gap = b.x - (a.x + a.width);
      if (gap < 0) err(`overlap:${a.key}/${b.key} gap ${gap}`);
      else if (gap < 16 * textScale - 1) err(`tight:${a.key}/${b.key} gap ${gap}`);
    }
  }

  // Straight pieces of the lines.
  const pieces: Piece[] = [];
  for (const l of layout.links) {
    for (let i = 1; i < l.points.length; i++) {
      const a = l.points[i - 1]!;
      const b = l.points[i]!;
      if (a.x === b.x && a.y === b.y) continue;
      if (a.x !== b.x && a.y !== b.y) err(`diagonal:${l.key}`);
      pieces.push({
        key: l.key,
        x0: Math.min(a.x, b.x),
        y0: Math.min(a.y, b.y),
        x1: Math.max(a.x, b.x),
        y1: Math.max(a.y, b.y),
      });
    }
  }
  const byRow = new Map<number, Box[]>();
  for (const b of layout.boxes) push(byRow, b.generation, b);
  const rowSpan = new Map<number, { top: number; bottom: number }>();
  for (const [g, row] of byRow) {
    rowSpan.set(g, {
      top: Math.min(...row.map((b) => b.y)),
      bottom: Math.max(...row.map((b) => b.y + b.height)),
    });
  }
  for (const p of pieces) {
    for (const [g, row] of byRow) {
      const span = rowSpan.get(g)!;
      if (p.y1 < span.top || p.y0 > span.bottom) continue;
      for (const b of row) {
        if (through(b, p.x0, p.y0, p.x1, p.y1)) err(`through:${p.key} x ${b.key}`);
      }
    }
  }

  // Two families' lines on top of each other.
  const family = (key: string): string => key.split('|')[1] ?? key;
  {
    const hs = pieces.filter((g) => g.y0 === g.y1).sort((a, b) => a.y0 - b.y0 || a.x0 - b.x0);
    for (let i = 0; i < hs.length; i++) {
      for (let j = i + 1; j < hs.length && hs[j]!.y0 === hs[i]!.y0; j++) {
        const a = hs[i]!;
        const b = hs[j]!;
        // One family's lines may run together: they all come from its parents.
        if (a.key === b.key || family(a.key) === family(b.key)) continue;
        if (Math.min(a.x1, b.x1) - Math.max(a.x0, b.x0) > 1) {
          err(`along-h:${a.key}/${b.key}@y${a.y0}`);
        }
      }
    }
    const vs = pieces.filter((g) => g.x0 === g.x1).sort((a, b) => a.x0 - b.x0 || a.y0 - b.y0);
    for (let i = 0; i < vs.length; i++) {
      for (let j = i + 1; j < vs.length && vs[j]!.x0 === vs[i]!.x0; j++) {
        const a = vs[i]!;
        const b = vs[j]!;
        if (a.key === b.key || family(a.key) === family(b.key)) continue;
        if (Math.min(a.y1, b.y1) - Math.max(a.y0, b.y0) > 1) {
          err(`along-v:${a.key}/${b.key}@x${a.x0}`);
        }
      }
    }
  }

  // What the drawing says about who is whose child.
  const cards = layout.boxes;
  const atTop = (p: Point): Box[] => cards.filter((b) => onTop(b, p));
  const atBottom = (p: Point): Box[] => cards.filter((b) => b.kind === 'person' && onBottom(b, p));
  const couples = new Set<string>();
  const coupleLines: { y: number; x0: number; x1: number; a: string; b: string }[] = [];
  const arcs = new Map<string, Set<string>>();
  const pair = (a: string, b: string): string => [a, b].sort().join('+');
  for (const l of layout.links) {
    const p0 = l.points[0]!;
    const p1 = l.points[l.points.length - 1]!;
    if (l.kind === 'couple') {
      const left = cards.filter(
        (b) =>
          b.kind === 'person' &&
          Math.abs(b.x + b.width - p0.x) < E &&
          p0.y > b.y &&
          p0.y < b.y + b.height,
      );
      const right = cards.filter(
        (b) =>
          b.kind === 'person' && Math.abs(b.x - p1.x) < E && p1.y > b.y && p1.y < b.y + b.height,
      );
      if (left.length !== 1 || right.length !== 1) {
        err(`couple-ends:${l.key}`);
        continue;
      }
      const a = personOf(left[0]!);
      const b = personOf(right[0]!);
      couples.add(pair(a, b));
      coupleLines.push({ y: p0.y, x0: p0.x, x1: p1.x, a, b });
    } else if (l.kind === 'remarriage') {
      const from = cards.filter((b) => b.kind === 'person' && onTop(b, p0));
      const to = cards.filter((b) => b.kind === 'person' && onTop(b, p1));
      if (from.length !== 1 || to.length !== 1) {
        err(`arc-ends:${l.key}`);
        continue;
      }
      const a = personOf(from[0]!);
      const b = personOf(to[0]!);
      couples.add(pair(a, b));
      if (!arcs.has(a)) arcs.set(a, new Set());
      if (!arcs.has(b)) arcs.set(b, new Set());
      arcs.get(a)!.add(b);
      arcs.get(b)!.add(a);
    }
  }
  const expectedCouples = new Set<string>();
  for (const f of index.families.values()) {
    const ps = f.partners.filter((x): x is string => !!x && index.persons.has(x));
    if (ps.length === 2 && ps[0] !== ps[1]) expectedCouples.add(pair(ps[0]!, ps[1]!));
  }
  for (const c of expectedCouples) if (!couples.has(c)) err(`couple-missing:${c}`);
  for (const c of couples) if (!expectedCouples.has(c)) err(`couple-extra:${c}`);

  /** Who a line starting at `p` comes from: a couple line, or the bottom of one card. */
  const parentsAt = (p: Point): string[] | null => {
    const on = coupleLines.filter(
      (c) => Math.abs(c.y - p.y) < E && p.x > c.x0 - E && p.x < c.x1 + E,
    );
    if (on.length === 1) return [on[0]!.a, on[0]!.b].sort();
    if (on.length > 1) return null;
    const under = atBottom(p);
    if (under.length === 1) return [`card:${personOf(under[0]!)}`];
    return null;
  };
  interface Bus {
    key: string;
    parents: string[] | null;
    y: number;
    x0: number;
    x1: number;
  }
  const buses: Bus[] = [];
  const toChild: { l: Link; end: Box }[] = [];
  const drawn: string[] = [];
  for (const l of layout.links) {
    if (l.kind !== 'descent' && l.kind !== 'sibling') continue;
    const first = l.points[0]!;
    const last = l.points[l.points.length - 1]!;
    if (l.points.every((q) => q.y === first.y)) {
      // The line of a family without parents: the children's line only.
      buses.push({
        key: l.key,
        parents: [],
        y: first.y,
        x0: Math.min(...l.points.map((q) => q.x)),
        x1: Math.max(...l.points.map((q) => q.x)),
      });
      continue;
    }
    const ends = atTop(last);
    if (ends.length === 1 && l.points.length >= 2 && l.points[l.points.length - 2]!.x === last.x) {
      const from = parentsAt(first);
      if (from && first.y < last.y) {
        // A line straight from the parents (a second parent family).
        drawn.push(`${personOf(ends[0]!)}<=${from.join(',')}`);
      } else {
        toChild.push({ l, end: ends[0]! });
      }
      continue;
    }
    if (ends.length > 1) err(`ambiguous-end:${l.key}`);
    const from = parentsAt(first);
    if (!from) err(`bus-without-parents:${l.key}`);
    const y = last.y;
    const xs = l.points.filter((q) => q.y === y).map((q) => q.x);
    buses.push({ key: l.key, parents: from, y, x0: Math.min(...xs), x1: Math.max(...xs) });
  }
  for (const { l, end } of toChild) {
    const top = l.points[0]!;
    const on = buses.filter(
      (b) => Math.abs(b.y - top.y) < E && top.x >= b.x0 - E && top.x <= b.x1 + E,
    );
    if (on.length !== 1) {
      err(`descent-bus:${l.key} matches ${on.map((b) => b.key).join(',') || 'none'}`);
      continue;
    }
    const parents = on[0]!.parents;
    drawn.push(`${personOf(end)}<=${parents ? parents.join(',') : '?'}`);
    if (top.y >= end.y) err(`upward-line:${l.key}`);
  }
  const dropped = new Set(
    layout.problems.filter((p) => p.startsWith('cycle:')).map((p) => p.slice(6)),
  );
  const expected: string[] = [];
  for (const p of index.persons.values()) {
    for (const familyId of new Set(p.famc)) {
      const f = index.families.get(familyId);
      if (!f) continue;
      const ps = [
        ...new Set(f.partners.filter((x): x is string => !!x && index.persons.has(x))),
      ].sort();
      expected.push(`${p.id}<=${ps.join(',')}`);
    }
  }
  const pool = [...expected];
  const fromCards: string[] = [];
  for (const d of drawn) {
    const k = pool.indexOf(d);
    if (k >= 0) pool.splice(k, 1);
    else if (d.split('<=')[1]!.startsWith('card:')) fromCards.push(d);
    else err(`drawn-not-in-data:${d}`);
  }
  // From one partner's card: the other partner is joined to that card by an
  // arc. A child of two families of one person (both lines from cards) can
  // match either: the line that can mean fewer families is matched first,
  // so that one reading of the drawing is found whenever there is one.
  const parentsOf = (e: string): string[] => {
    const ps = e.split('<=')[1]!;
    return ps ? ps.split(',') : [];
  };
  const candidates = (d: string): string[] => {
    const [child, from] = d.split('<=') as [string, string];
    const parent = from.slice(5);
    return pool
      .filter((e) => {
        if (e.split('<=')[0] !== child) return false;
        const list = parentsOf(e);
        return (
          list.includes(parent) &&
          list.filter((x) => x !== parent).every((o) => arcs.get(parent)?.has(o))
        );
      })
      .sort((a, b) => parentsOf(a).length - parentsOf(b).length);
  };
  // Lines of children with one candidate need no choice; only those of a
  // child of two families of one person are matched fewest choices first.
  let pending = fromCards.map((d) => ({ d, options: candidates(d) }));
  while (pending.length > 0) {
    pending.sort((a, b) => a.options.length - b.options.length);
    const { d, options } = pending.shift()!;
    if (options.length === 0) {
      err(`drawn-not-in-data:${d}`);
      continue;
    }
    const taken = options[0]!;
    pool.splice(pool.indexOf(taken), 1);
    pending = pending.map((p) =>
      p.options.includes(taken) ? { d: p.d, options: candidates(p.d) } : p,
    );
  }
  for (const e of pool) {
    if (!dropped.has(e.split('<=')[0]!)) err(`data-not-drawn:${e}`);
  }
  return errors;
}
