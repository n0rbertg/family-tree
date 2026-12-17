// "Mindenki a fán": everybody of the family tree on one map. This module is
// the entry of a chunk of its own that the app loads only when the switch is
// turned on.
// Pure functions: no DOM, no Topola, no text measuring (the view gives the
// card sizes). It imports only types, SPACING and card-metrics constants.
//
// The steps, each in its own file:
//  1. units.ts   couples and their partners as units of cards side by side;
//  2. rows.ts    one row per generation;
//  3-5. forest.ts  one home parent family per unit, children in order, and the
//                trees of married-in partners' parents placed beside them;
//  6. place.ts   x by contour packing;
//  7. route.ts   y, the lines, and second parent links as short lines or as
//                "máshol a fán" reference cards;
//  8. here       the result, and the focus applied outside of it (withFocus).
//
// The layout does not depend on who is in focus, so the view computes it once
// per tree revision, text size, language and card width, and a press on a
// card only moves the view.

import { rectOf, type Box, type CardSubject, type Rect, type Size } from '../engine';
import type { TreeIndex } from '../model';
import { buildForest } from './forest';
import { place, unitShapes } from './place';
import { crossLines, draw, SPAN_LIMIT, type RouteInput } from './route';
import { buildRowIndex } from './row-index';
import { assignRows } from './rows';
import type { GroupLabel, WholeLayout, WholeOptions } from './types';
import { buildUnits } from './units';

export type { GroupLabel, RowIndex, WholeLayout, WholeOptions } from './types';

/** Font size of a branch heading at text scale 1. */
const LABEL_FONT_PX = 18;
/** At most this many packings: each turns too long lines into reference cards. */
const PACKINGS = 3;

export function wholeLayout(index: TreeIndex, opts: WholeOptions): WholeLayout {
  const s = opts.textScale;
  const graph = buildUnits(index);
  const rows = assignRows(graph, index);
  const forest = buildForest(graph, rows.rank, rows.dropped);
  const { links } = graph;

  // Every size is asked once.
  const personSizes = new Map<string, Size>();
  const sizeOf = (id: string): Size => {
    let size = personSizes.get(id);
    if (!size) {
      const person = index.persons.get(id)!;
      size = opts.cardSize({ kind: 'person', person } satisfies CardSubject);
      personSizes.set(id, size);
    }
    return size;
  };
  const referenceSizes = new Map<string, Size>();
  const referenceSize = (linkIndex: number): Size => {
    const id = links[linkIndex]!.child;
    let size = referenceSizes.get(id);
    if (!size) {
      const person = index.persons.get(id)!;
      size = opts.cardSize({ kind: 'reference', person });
      referenceSizes.set(id, size);
    }
    return size;
  };
  const shapes = unitShapes(graph, sizeOf, s);
  const placeInput = { graph, rank: rows.rank, forest, shapes, referenceSize, textScale: s };
  const routeInput: RouteInput = {
    graph,
    rank: rows.rank,
    rows: rows.count,
    forest,
    shapes,
    textScale: s,
  };

  // A second parent link that is not between neighbouring rows is a
  // reference card from the start; one whose line would be too long becomes
  // one after a packing, and the tree is packed again with the new card.
  // A family without parents whose children all hang elsewhere has no cards
  // and no line of its own: a line from it would start in empty space (or on
  // a neighbour's card), so its children are reference cards side by side,
  // joined by the family's line like brothers and sisters.
  const hasHomeChild = new Set<string>();
  forest.home.forEach((linkIndex) => {
    if (linkIndex >= 0) hasHomeChild.add(links[linkIndex]!.family);
  });
  const references = new Set<number>();
  forest.crossOf.forEach((list, u) => {
    for (const linkIndex of list) {
      const link = links[linkIndex]!;
      if (
        rows.rank[link.parentUnit] !== rows.rank[u]! - 1 ||
        (graph.units[link.parentUnit]!.phantom && !hasHomeChild.has(link.family))
      ) {
        references.add(linkIndex);
      }
    }
  });
  const limit = SPAN_LIMIT * s;
  let placement = place(placeInput, references);
  let lines = crossLines(routeInput, placement, references);
  for (let packing = 1; packing < PACKINGS; packing++) {
    const long = lines.filter((line) => Math.abs(line.to - line.from) > limit);
    if (long.length === 0) break;
    for (const line of long) references.add(line.link);
    placement = place(placeInput, references);
    lines = crossLines(routeInput, placement, references);
  }
  const problems = [...rows.problems, ...forest.problems, ...placement.problems];
  for (const line of lines) {
    if (Math.abs(line.to - line.from) > limit) {
      const link = links[line.link]!;
      problems.push(`long-line:cross|${link.family}|${link.child}`);
    }
  }

  // x = 0 is the anchor of the first group (place.ts, anchorOf): the centre
  // of a unit near its middle person, which stays put when people are added
  // further out.
  const origin = 0;
  const drawing = draw(routeInput, placement, references, lines, referenceSize, origin);

  // Reading order: by row, then from left to right.
  const boxes = drawing.boxes.sort((a, b) => a.generation - b.generation || a.x - b.x);
  const boxOf = new Map<string, number>();
  boxes.forEach((box, i) => {
    if (box.kind === 'person') boxOf.set(box.personId, i);
  });

  // Headings over the separate branches of two or more people. The first
  // group of two or more people (in the order of the groups, units.ts) is the
  // family and has none, also when a person without any relative was
  // recorded before it and so stands first (otherwise a lone I1 would label
  // the whole family a separate branch). A heading is not a card:
  // when that person gets a relative, only the headings change.
  const labels: GroupLabel[] = [];
  let family = true;
  graph.groups.forEach((group, g) => {
    let count = 0;
    let topRow = Infinity;
    for (const u of group) {
      const unit = graph.units[u]!;
      count += unit.members.length;
      if (unit.members.length > 0) topRow = Math.min(topRow, rows.rank[u]!);
    }
    if (count < 2) return;
    if (family) {
      family = false;
      return;
    }
    const extent = placement.groupExtent[g]!;
    labels.push({
      key: `group|${graph.units[group[0]!]!.id}`,
      x: Math.round(extent.lo - origin),
      y: drawing.rowTop[topRow]! - Math.round(24 * s),
      fontPx: LABEL_FONT_PX * s,
      count,
    });
  });

  const linkPoints: Rect[] = drawing.links.flatMap((link) =>
    link.points.map((p) => ({ x: p.x, y: p.y, width: 0, height: 0 })),
  );
  const labelRects: Rect[] = labels.map((label) => ({
    x: label.x,
    y: label.y - label.fontPx,
    width: 0,
    height: label.fontPx,
  }));
  const layout = {
    engine: 'whole',
    kind: 'whole' as const,
    boxes,
    links: drawing.links,
    bounds: rectOf([...boxes, ...linkPoints, ...labelRects]),
    problems,
    rows: rows.count,
    people: boxOf.size,
    labels,
    boxOf,
  };
  return { ...layout, rowIndex: buildRowIndex(layout) };
}

/**
 * The layout with one person in focus: a shallow copy whose boxes array is a
 * new one, with that person's box replaced by a copy marked `focus`. The
 * layout given is never changed, so one cached layout serves every focus.
 */
export function withFocus(whole: WholeLayout, focusId: string): WholeLayout {
  const boxes = whole.boxes.slice();
  const at = whole.boxOf.get(focusId);
  const box = at === undefined ? undefined : boxes[at];
  if (at !== undefined && box && box.kind === 'person') {
    boxes[at] = { ...box, focus: true } satisfies Box;
  }
  return { ...whole, boxes };
}
