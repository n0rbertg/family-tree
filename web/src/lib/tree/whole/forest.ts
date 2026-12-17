// Steps 3-5 of the whole-tree layout: one home parent family per unit, the
// order of children, and where the trees of married-in partners' parents go.
//
// Every unit with parents on record hangs from exactly one of their families
// (its "home"), always one row above it: so the home links make a forest.
// Every other parent link is a "cross" link, drawn as a short line or, when
// that is not possible, as a "máshol a fán" reference card (route.ts).
// A tree of the forest whose families are reached only through cross links
// (typically the parents of a woman who married into the family) is placed
// beside the family it married into, as a "guest". The tree holding the
// group's family recorded first is placed first, and an in-law's line is
// cut from what stands above it by the order of record only (detach), so
// that no single change moves a guest elsewhere.

import { idCmp } from './order';
import type { UnitGraph } from './units';

export interface Forest {
  /** Per unit: the index of its home link, or -1 for the root of a tree. */
  home: Int32Array;
  /** Per unit: its links that are not its home (kept links only), left member first. */
  crossOf: number[][];
  /** Per family: the links to its children (kept links only), oldest child first. */
  entries: Map<string, number[]>;
  /** Per unit: the root of its tree. */
  treeRoot: Int32Array;
  /** Per group: the trees side by side, left to right (by their root units). */
  topOrder: number[][];
  /** Trees placed right after unit A among A's brothers and sisters. */
  guestsAfter: Map<number, number[]>;
  /** Trees placed after the last child of a family (they start in the children's row). */
  guestsAtEnd: Map<string, number[]>;
  /** Per guest tree (by its root): the unit through whose link it was reached and placed. */
  reachedFrom: Map<number, number>;
  /** `unreached:<unit id>`: a tree the walk from the first tree did not reach (tests require none). */
  problems: string[];
}

export function buildForest(
  graph: UnitGraph,
  rank: Int32Array,
  dropped: ReadonlySet<number>,
): Forest {
  const { units, links } = graph;
  const n = units.length;
  const kept = (i: number): boolean => !dropped.has(i);

  const linksOfUnit: number[][] = units.map(() => []);
  links.forEach((link, i) => {
    if (kept(i)) linksOfUnit[link.childUnit]!.push(i);
  });

  // --- step 3: home links ----------------------------------------------------
  const position = (unit: number, person: string): number => units[unit]!.members.indexOf(person);
  /**
   * Whose parents a unit hangs under when the famc positions tie. Each
   * member's parents count as recorded before or after that member's own
   * first family
   * (`since`, units.ts: the lowest id among the families the member is a
   * partner in; ids come from a counter and are never reused). Parents
   * recorded before come first: of the member whose own first family was
   * recorded first, and on a tie (the two partners of one couple) of the
   * one on the left, the HUSB of the record (the default: a couple hangs
   * under the first recorded partner's parents).
   * Parents recorded after come last, the earliest first, whoever's they
   * are. So parents added to anybody of a unit later never take it away from
   * the parents it hangs under: the newest family is always last. Nothing
   * else of the unit counts: a partner
   * added (also into the free place of an older family of one parent), a
   * marriage year or a removed partner of somebody else leaves every
   * member's `since` as it was. Those
   * parents stand beside the couple as guests (step 5). In a file made
   * elsewhere, family ids need not follow the order of entry: there
   * "recorded before" means a lower id.
   */
  const home = new Int32Array(n).fill(-1);
  for (let u = 0; u < n; u++) {
    const candidates = linksOfUnit[u]!.filter((i) => rank[links[i]!.parentUnit] === rank[u]! - 1);
    const since = units[u]!.since;
    const later = (i: number): number => {
      const own = since.get(links[i]!.child);
      return own !== undefined && idCmp(links[i]!.family, own) > 0 ? 1 : 0;
    };
    // Recorded before or after first; the place of a family in a member's
    // own famc counts only between two families of that one member (famc[0]
    // before famc[1]). Compared across members, it let parents added to
    // one partner (a new family, at her famc[0]) beat the famc[1] the unit
    // hung under because its famc[0] stood two rows up (an adopted child
    // of his own brother): the couple moved under the new parents (audit of
    // the ordering keys).
    candidates.sort((a, b) => {
      const [la, lb] = [later(a), later(b)];
      return (
        la - lb ||
        (la === 0
          ? idCmp(since.get(links[a]!.child) ?? '', since.get(links[b]!.child) ?? '') ||
            position(u, links[a]!.child) - position(u, links[b]!.child) ||
            links[a]!.index - links[b]!.index ||
            idCmp(links[a]!.family, links[b]!.family)
          : idCmp(links[a]!.family, links[b]!.family) ||
            position(u, links[a]!.child) - position(u, links[b]!.child))
      );
    });
    home[u] = candidates[0] ?? -1;
    // The cards of a unit stay in record order whoever's parents are the
    // home: turning a couple round when the second partner's parents are
    // added would change the order of a row, and no single change may.
  }

  const crossOrder =
    (u: number) =>
    (a: number, b: number): number =>
      position(u, links[a]!.child) - position(u, links[b]!.child) ||
      links[a]!.index - links[b]!.index;
  const crossOf: number[][] = linksOfUnit.map((list, u) =>
    list.filter((i) => i !== home[u]).sort(crossOrder(u)),
  );

  // --- step 4: children in order ----------------------------------------------
  const entries = new Map<string, number[]>();
  for (const [familyId, children] of graph.children) {
    const list: number[] = [];
    for (const child of children) {
      const linkIndex = graph.linkOf.get(`${child}|${familyId}`);
      if (linkIndex !== undefined && kept(linkIndex)) list.push(linkIndex);
    }
    if (list.length > 0) entries.set(familyId, list);
  }
  const homeChildren = (u: number): number[] => {
    const result: number[] = [];
    for (const familyId of units[u]!.families) {
      for (const linkIndex of entries.get(familyId) ?? []) {
        const child = links[linkIndex]!.childUnit;
        if (home[child] === linkIndex) result.push(child);
      }
    }
    return result;
  };

  // --- trees ---------------------------------------------------------------------
  const treeRoot = new Int32Array(n);
  const byRank = Array.from({ length: n }, (_, u) => u).sort(
    (a, b) => rank[a]! - rank[b]! || a - b,
  );
  for (const u of byRank) {
    const homeLink = links[home[u]!];
    treeRoot[u] = homeLink ? treeRoot[homeLink.parentUnit]! : u;
  }

  // --- step 5: guests --------------------------------------------------------
  // Every placed tree is in one list: the group's top level, after a unit
  // among its siblings, or at the end of a family's children.
  const lists = new Map<string, number[]>();
  const listOf = new Map<number, string>();
  /** Which tree a guest was attached next to, to keep guests of one place in order. */
  const anchorOf = new Map<number, number>();
  /**
   * Where a guest beside the root `after` stands among its other guests:
   * those that start below its row first (0), then those in its row (1),
   * then those above it (2). It is the order they would have if `after`
   * had parents: right after it among its brothers and sisters, after the
   * last of them, beside its parents (step 5's lists). So parents added on
   * top of a tree leave the order of its guests as it was.
   */
  const side = (tree: number, after: number): number =>
    rank[tree]! > rank[after]! ? 0 : rank[tree] === rank[after] ? 1 : 2;
  /** The guest placed directly beside `after` through which `tree` came to stand there. */
  const besideOf = (tree: number, after: number): number | undefined => {
    for (let x = tree; ;) {
      const anchor = anchorOf.get(x);
      if (anchor === undefined) return undefined;
      if (anchor === after) return x;
      x = anchor;
    }
  };
  const put = (key: string, tree: number, after?: number): void => {
    let list = lists.get(key);
    if (!list) {
      list = [];
      lists.set(key, list);
    }
    if (after === undefined) {
      list.push(tree);
    } else {
      // Right after `after` and the guests already placed beside it on the
      // same side, with their own guests (a guest of a guest stays next to
      // it: whatever is added beside one tree moves nothing else of the list
      // past anything).
      const mine = side(tree, after);
      let at = list.indexOf(after) + 1;
      while (at < list.length) {
        const beside = besideOf(list[at]!, after);
        if (beside === undefined || side(beside, after) > mine) break;
        at++;
      }
      list.splice(at, 0, tree);
      anchorOf.set(tree, after);
    }
    listOf.set(tree, key);
  };

  const homeFamilyOf = (u: number): string | undefined => links[home[u]!]?.family;
  /** The unit whose children a list of trees stands among; undefined for a group's top level. */
  const ownerOf = (key: string): number | undefined => {
    const [kind, id] = key.split('|') as [string, string];
    if (kind === 'after') return links[home[Number(id)]!]!.parentUnit;
    if (kind === 'end') return graph.familyUnit.get(key.slice(4));
    return undefined;
  };
  const topOrder: number[][] = [];
  const reachedFrom = new Map<number, number>();
  const problems: string[] = [];
  graph.groups.forEach((group, g) => {
    const topKey = `top|${g}`;
    lists.set(topKey, []);
    // The tree that holds the group's family recorded first (the lowest
    // family id, a family of one parent or none included) is placed first
    // and whole; every other tree is placed beside it as a guest when the
    // walk reaches it. Not the largest tree, because sizes change with
    // every person added or removed, and a tie went by the root's id, which
    // changes when parents are added
    // on top. A new family has the highest id, so no addition changes it,
    // and the family stays while it has two members, so removing one of its
    // partners does not either (with the first couple instead, removing a
    // partner of it picked another tree).
    // A group without a family starts from its person with the lowest id.
    let first: { key: string; tree: number } | undefined;
    for (const u of group) {
      const keys = units[u]!.families.length > 0 ? units[u]!.families : [`~${units[u]!.id}`];
      for (const key of keys) {
        if (!first || idCmp(key, first.key) < 0) first = { key, tree: treeRoot[u]! };
      }
    }
    // The first tree, then the others by their root's id. Only the first is
    // ever placed from this list: a group is joined by its links, and the
    // walk from the first tree attaches every tree a link reaches (as a
    // guest). A tree placed from here would be one the walk missed; it is
    // reported (`unreached:`), and the tests require none (testing.ts,
    // audit). So no size and no id of a root takes part in the order.
    const roots = group
      .filter((u) => home[u] === -1)
      .sort(
        (a, b) =>
          Number(b === first?.tree) - Number(a === first?.tree) ||
          idCmp(units[a]!.id, units[b]!.id),
      );
    const attached = new Set<number>();
    const queue: number[] = [];
    /**
     * Places the tree `other` beside the ancestor of `from` (from included)
     * that stands as high as the other tree's root, or the lowest one higher.
     */
    const attach = (other: number, from: number): void => {
      let a = from;
      for (;;) {
        while (rank[a]! > rank[other]! && home[a]! >= 0) a = links[home[a]!]!.parentUnit;
        if (home[a]! >= 0) break;
        // A root: the other tree goes beside it, in the same list. If that
        // list is the children of a unit (A is a guest itself), the other
        // tree must start below that unit's row and its lines; if it does
        // not, it goes beside that unit instead, and so on up.
        const key = listOf.get(a) ?? topKey;
        const owner = ownerOf(key);
        if (owner === undefined || rank[other]! > rank[owner]!) {
          // A tree that starts above A, where A is a guest that starts in or
          // above the row of the tree B it stands beside: beside B, as one
          // that starts above B. That is where it goes when B has parents (A
          // then stands among their children or beside them, and the tree
          // climbs past them), so parents added on top of B keep the order
          // (a guest of a guest once went between B's guests
          // before, after all of them once B had parents).
          for (;;) {
            const b = anchorOf.get(a);
            if (b === undefined || listOf.get(b) !== key) break;
            if (rank[a]! > rank[b]! || rank[other]! >= rank[a]!) break;
            a = b;
          }
          put(key, other, a);
          attached.add(other);
          queue.push(other);
          return;
        }
        a = owner;
      }
      if (rank[other] === rank[a]) {
        // Its root would stand among A's brothers and sisters: after them.
        put(`end|${homeFamilyOf(a)!}`, other);
      } else {
        put(`after|${a}`, other);
      }
      attached.add(other);
      queue.push(other);
    };
    /**
     * The unit by which a tree not placed yet is placed, when it is reached
     * through `entry` and the entry's family `via` (the family whose child
     * joins it to the map: a married-in partner's birth family, or the home
     * family of a child of ours who hangs there). The tree is cut at the
     * highest ancestor of `entry` up to which every home family on the way
     * was recorded before `via` (a lower family id); what stands above that
     * cut becomes a tree of its own and, in its turn, a guest beside it (its
     * link a cross link). So where an in-law's line is
     * placed depends on nothing a later change can make: parents or a
     * brother or sister added on top of the line get a new family, recorded
     * after `via`, and stand above the cut; a child added to anybody of the
     * line, a partner, a removal of somebody without a family of their own or
     * a date change do not change any home family on the way. (Before, the
     * cut was at the first couple from the top with more than one child, so
     * a second child for a couple of the line moved the cut and carried the
     * in-law's branch across the map.) In a tree entered through the app,
     * where parents are recorded after their children, this cuts at `entry`
     * itself.
     */
    const detach = (entry: number, via: string | undefined): number => {
      let c = entry;
      while (via !== undefined && home[c]! >= 0 && idCmp(links[home[c]!]!.family, via) < 0) {
        c = links[home[c]!]!.parentUnit;
      }
      const top = c;
      // Cut between `top` and its own parents.
      const old = home[top]!;
      if (old >= 0) {
        home[top] = -1;
        crossOf[top] = [...crossOf[top]!, old].sort(crossOrder(top));
        const stack = [top];
        while (stack.length > 0) {
          const u = stack.pop()!;
          treeRoot[u] = top;
          stack.push(...homeChildren(u));
        }
      }
      return top;
    };
    const walk = (tree: number): void => {
      const stack = [tree];
      while (stack.length > 0) {
        const x = stack.pop()!;
        // The trees of X's other parents: beside X's home parents.
        const homeParent = links[home[x]!]?.parentUnit;
        for (const linkIndex of crossOf[x]!) {
          const parent = links[linkIndex]!.parentUnit;
          if (attached.has(treeRoot[parent]!)) continue;
          const guest = detach(parent, links[linkIndex]!.family);
          reachedFrom.set(guest, x);
          attach(guest, homeParent ?? x);
        }
        // The trees of children whose home is elsewhere (a married-in
        // partner's child of an earlier family, an adopted child's own
        // family): beside X, their other parents.
        for (const familyId of units[x]!.families) {
          for (const linkIndex of entries.get(familyId) ?? []) {
            const child = links[linkIndex]!.childUnit;
            if (home[child] === linkIndex || attached.has(treeRoot[child]!)) continue;
            const guest = detach(
              links[home[child]!]?.parentUnit ?? child,
              links[home[child]!]?.family,
            );
            reachedFrom.set(guest, x);
            attach(guest, x);
          }
        }
        const children = homeChildren(x);
        for (let k = children.length - 1; k >= 0; k--) stack.push(children[k]!);
      }
    };
    for (const root of roots) {
      if (attached.has(root)) continue;
      if (root !== roots[0]) problems.push(`unreached:${units[root]!.id}`);
      attached.add(root);
      put(topKey, root);
      queue.push(root);
      while (queue.length > 0) walk(queue.shift()!);
    }
    topOrder.push(lists.get(topKey)!);
  });

  const guestsAfter = new Map<number, number[]>();
  const guestsAtEnd = new Map<string, number[]>();
  for (const [key, list] of lists) {
    const [kind, id] = key.split('|') as [string, string];
    if (kind === 'after') guestsAfter.set(Number(id), list);
    else if (kind === 'end') guestsAtEnd.set(key.slice(4), list);
  }

  return {
    home,
    crossOf,
    entries,
    treeRoot,
    topOrder,
    guestsAfter,
    guestsAtEnd,
    reachedFrom,
    problems,
  };
}
