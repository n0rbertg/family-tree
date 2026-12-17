// Step 2 of the whole-tree layout: one row per generation.
//
// The units and their parent links form a graph. A link that would make
// somebody their own ancestor is dropped (and reported). Then:
// - Inside a part of the graph where lines meet again (a "block": two lines
//   that intermarry, cousins who marry, a child of two families), rows are
//   the longest path from the top, and a couple with no recorded parents is
//   pulled down to stand right above its highest child ("sink pull").
// - Between blocks, where only one link joins two parts (the parents of a
//   married-in partner, a line that meets the rest once), that link is made
//   exactly one row long. So the parents of an in-law always stand one row
//   above the in-law, however few generations of their line are recorded.
//   (Not the plain longest path for those links: with the longest path
//   alone an in-law whose line is short floats up to the top rows.)
// - A separate branch (or a lone unit) is shifted so that its first recorded
//   person stands as many rows below or above the main group's first
//   recorded person as the difference of their birth years makes
//   generations (30 years each, at most MAX_GENERATIONS), with empty rows
//   between if need be; in the same row when either has no known year.

import type { TreeIndex } from '../model';
import { idCmp } from './order';
import type { UnitGraph } from './units';

export interface Rows {
  /** Row of every unit, 0 at the top. */
  rank: Int32Array;
  /** How many rows there are. */
  count: number;
  /** Per group (in `UnitGraph.groups` order): the row of its top row. */
  groupOffset: number[];
  /** Indices into `UnitGraph.links` of the links that were dropped. */
  dropped: Set<number>;
  problems: string[];
}

/** Years per generation, to line up a separate branch with the main group (step f). */
export const GENERATION = 30;
/** A separate branch stands at most this many generations from the main group's anchor. */
export const MAX_GENERATIONS = 12;

export function assignRows(graph: UnitGraph, index: TreeIndex): Rows {
  const { units, links } = graph;
  const n = units.length;
  const problems: string[] = [];
  const dropped = new Set<number>();

  // --- (a, b) the graph of units, without links that close a loop ---------
  const out: number[][] = units.map(() => []);
  links.forEach((link, i) => {
    if (link.parentUnit === link.childUnit) {
      dropped.add(i);
      problems.push(`cycle:${link.child}`);
      return;
    }
    out[link.parentUnit]!.push(i);
  });
  for (const list of out) {
    list.sort((a, b) => links[a]!.childUnit - links[b]!.childUnit || a - b);
  }
  {
    // Depth-first in id order; a link back to a unit on the current path is dropped.
    const state = new Uint8Array(n); // 0 new, 1 on the path, 2 done
    const stack: { unit: number; next: number }[] = [];
    for (let start = 0; start < n; start++) {
      if (state[start] !== 0) continue;
      state[start] = 1;
      stack.push({ unit: start, next: 0 });
      while (stack.length > 0) {
        const top = stack[stack.length - 1]!;
        const edges = out[top.unit]!;
        if (top.next >= edges.length) {
          state[top.unit] = 2;
          stack.pop();
          continue;
        }
        const linkIndex = edges[top.next++]!;
        const child = links[linkIndex]!.childUnit;
        if (state[child] === 1) {
          dropped.add(linkIndex);
          problems.push(`cycle:${links[linkIndex]!.child}`);
        } else if (state[child] === 0) {
          state[child] = 1;
          stack.push({ unit: child, next: 0 });
        }
      }
    }
  }
  const kept: number[] = [];
  links.forEach((_, i) => {
    if (!dropped.has(i)) kept.push(i);
  });

  // --- bridges: links whose removal splits the graph (undirected) ---------
  const adjacent: number[][] = units.map(() => []);
  for (const i of kept) {
    const link = links[i]!;
    adjacent[link.parentUnit]!.push(i);
    adjacent[link.childUnit]!.push(i);
  }
  const bridge = new Set<number>();
  {
    const order = new Int32Array(n).fill(-1);
    const low = new Int32Array(n);
    let time = 0;
    const stack: { unit: number; via: number; next: number }[] = [];
    for (let start = 0; start < n; start++) {
      if (order[start] !== -1) continue;
      order[start] = low[start] = time++;
      stack.push({ unit: start, via: -1, next: 0 });
      while (stack.length > 0) {
        const top = stack[stack.length - 1]!;
        const edges = adjacent[top.unit]!;
        if (top.next < edges.length) {
          const linkIndex = edges[top.next++]!;
          if (linkIndex === top.via) continue;
          const link = links[linkIndex]!;
          const other = link.parentUnit === top.unit ? link.childUnit : link.parentUnit;
          if (order[other] === -1) {
            order[other] = low[other] = time++;
            stack.push({ unit: other, via: linkIndex, next: 0 });
          } else {
            low[top.unit] = Math.min(low[top.unit]!, order[other]!);
          }
          continue;
        }
        stack.pop();
        const parent = stack[stack.length - 1];
        if (parent) {
          low[parent.unit] = Math.min(low[parent.unit]!, low[top.unit]!);
          if (low[top.unit]! > order[parent.unit]!) bridge.add(top.via);
        }
      }
    }
  }

  // --- blocks: what stays connected without the bridges --------------------
  const block = new Int32Array(n).fill(-1);
  const blocks: number[][] = [];
  for (let start = 0; start < n; start++) {
    if (block[start] !== -1) continue;
    const members = [start];
    block[start] = blocks.length;
    for (let k = 0; k < members.length; k++) {
      for (const linkIndex of adjacent[members[k]!]!) {
        if (bridge.has(linkIndex)) continue;
        const link = links[linkIndex]!;
        const other = link.parentUnit === members[k] ? link.childUnit : link.parentUnit;
        if (block[other] === -1) {
          block[other] = blocks.length;
          members.push(other);
        }
      }
    }
    members.sort((a, b) => a - b);
    blocks.push(members);
  }

  // --- (c, d) inside each block: longest path, then the sink pull -----------
  const local = new Int32Array(n);
  {
    const inner = (linkIndex: number): boolean => !bridge.has(linkIndex);
    const indegree = new Int32Array(n);
    for (const i of kept) if (inner(i)) indegree[links[i]!.childUnit]!++;
    const remaining = new Int32Array(indegree);
    for (const members of blocks) {
      const topo: number[] = [];
      const queue = members.filter((u) => indegree[u] === 0);
      for (let k = 0; k < queue.length; k++) {
        const u = queue[k]!;
        topo.push(u);
        for (const linkIndex of out[u]!) {
          if (dropped.has(linkIndex) || !inner(linkIndex)) continue;
          const child = links[linkIndex]!.childUnit;
          local[child] = Math.max(local[child]!, local[u]! + 1);
          if (--remaining[child]! === 0) queue.push(child);
        }
      }
      for (let k = topo.length - 1; k >= 0; k--) {
        const u = topo[k]!;
        if (indegree[u] !== 0) continue;
        let lowest = Infinity;
        for (const linkIndex of out[u]!) {
          if (dropped.has(linkIndex) || !inner(linkIndex)) continue;
          lowest = Math.min(lowest, local[links[linkIndex]!.childUnit]!);
        }
        if (lowest !== Infinity) local[u] = lowest - 1;
      }
    }
  }

  // --- between blocks: every bridge one row long ---------------------------
  const rank = new Int32Array(n);
  const blockOffset = new Float64Array(blocks.length).fill(NaN);
  const bridgesOf: number[][] = blocks.map(() => []);
  for (const linkIndex of bridge) {
    const link = links[linkIndex]!;
    bridgesOf[block[link.parentUnit]!]!.push(linkIndex);
    bridgesOf[block[link.childUnit]!]!.push(linkIndex);
  }
  for (let start = 0; start < blocks.length; start++) {
    if (!Number.isNaN(blockOffset[start]!)) continue;
    blockOffset[start] = 0;
    const queue = [start];
    for (let k = 0; k < queue.length; k++) {
      const b = queue[k]!;
      for (const linkIndex of bridgesOf[b]!) {
        const link = links[linkIndex]!;
        const parentBlock = block[link.parentUnit]!;
        const childBlock = block[link.childUnit]!;
        if (parentBlock === b && Number.isNaN(blockOffset[childBlock]!)) {
          blockOffset[childBlock] =
            blockOffset[b]! + local[link.parentUnit]! + 1 - local[link.childUnit]!;
          queue.push(childBlock);
        } else if (childBlock === b && Number.isNaN(blockOffset[parentBlock]!)) {
          blockOffset[parentBlock] =
            blockOffset[b]! + local[link.childUnit]! - 1 - local[link.parentUnit]!;
          queue.push(parentBlock);
        }
      }
    }
  }
  for (let u = 0; u < n; u++) rank[u] = local[u]! + blockOffset[block[u]!]!;

  // --- (e, f) groups and lone units, by birth years -------------------------
  const normaliseGroup = (group: readonly number[]): void => {
    let top = Infinity;
    for (const u of group) top = Math.min(top, rank[u]!);
    for (const u of group) rank[u] = rank[u]! - top;
  };
  /**
   * A group's first recorded person (the smallest id), with a known birth
   * year or without one, the year if known, and their row.
   */
  const anchorOf = (
    group: readonly number[],
  ): { year: number | null; row: number; id: string } | undefined => {
    let anchor: { year: number | null; row: number; id: string } | undefined;
    for (const u of group) {
      for (const id of units[u]!.members) {
        if (anchor && idCmp(id, anchor.id) >= 0) continue;
        const year = index.persons.get(id)?.birthYear;
        anchor = { year: typeof year === 'number' ? year : null, row: rank[u]!, id };
      }
    }
    return anchor;
  };
  const groupOffset: number[] = [];
  const main = graph.groups[0] ?? [];
  normaliseGroup(main);
  const mainFirst = anchorOf(main);
  graph.groups.forEach((group, g) => {
    if (g === 0) {
      groupOffset.push(0);
      return;
    }
    normaliseGroup(group);
    // The branch's first recorded person (the smallest id) is lined up with
    // the main group's first recorded person: when both have a known birth
    // year, one row down for every GENERATION years the branch's was born
    // later (one up for every GENERATION earlier); when either has none, in
    // the same row. The rest of the branch goes with them. One person on
    // each side, and the same person whatever the others' years: an id
    // given later is always higher, so nothing added to either group (a
    // child, a partner, parents, with a year or without) changes either
    // person, and no year but theirs counts. Only that person's own year
    // set, cleared or changed, or that person removed, can move the branch
    // (a known limitation, robust.test.ts). (With a fit over all its rows,
    // parents added to I52 of the big sample tree moved the whole branch a
    // row down; with the median year of each row of the main group, a child
    // born in 1950 there moved a separate branch a row; with the
    // first recorded person WITH a year on each side, the first year on a
    // side without one switched from "one row" to "by years" and moved every
    // card of the branch, by up to MAX_GENERATIONS rows.)
    //
    // Not clamped to the rows the main group or the branch has: a branch
    // born long before or after the main family stands above or below it,
    // with empty rows between (an empty row takes only the gap between rows).
    // With the clamp, a child that gave either group a new bottom row moved
    // every card of the branch a row. The only
    // bound is a fixed number of generations, which no change but a birth
    // year of one of the two people can cross (a year far off, such as a
    // typing error, then costs at most MAX_GENERATIONS empty rows).
    const first = anchorOf(group);
    let offset = 0;
    if (first && mainFirst) {
      let generations = 0;
      if (first.year !== null && mainFirst.year !== null) {
        const by = Math.round((first.year - mainFirst.year) / GENERATION);
        generations = Math.max(-MAX_GENERATIONS, Math.min(MAX_GENERATIONS, by));
      }
      offset = mainFirst.row + generations - first.row;
    }
    for (const u of group) rank[u] = rank[u]! + offset;
    groupOffset.push(offset);
  });

  // --- (g) the top row is 0 ------------------------------------------------
  let top = Infinity;
  let bottom = -Infinity;
  for (let u = 0; u < n; u++) {
    top = Math.min(top, rank[u]!);
    bottom = Math.max(bottom, rank[u]!);
  }
  if (n === 0) {
    top = 0;
    bottom = -1;
  }
  for (let u = 0; u < n; u++) rank[u] = rank[u]! - top;
  for (let g = 0; g < groupOffset.length; g++) groupOffset[g] = groupOffset[g]! - top;

  return { rank, count: bottom - top + 1, groupOffset, dropped, problems };
}
