// Step 1 of the whole-tree layout ("Mindenki a fán", layout.ts): couple
// units. Everybody who is a partner in a family with somebody stands
// in one group of cards with all their partners (union-find over the
// partners of every family); a family without partners becomes a "phantom"
// unit with no cards. Everybody else is a unit of one.
//
// The view-model is read defensively: partners and children that are not in
// the tree, families that do not exist and repeated entries are left out.

import type { TreeIndex } from '../model';
import { idCmp, numCmp, yearKey } from './order';

/** One parent link: a child and one of the families in the child's famc. */
export interface ParentLink {
  child: string;
  family: string;
  /** Position of the family in the child's (cleaned) famc: 0 is famc[0]. */
  index: number;
  /** The unit the child stands in. */
  childUnit: number;
  /** The unit of the family's partners (or the family's phantom unit). */
  parentUnit: number;
}

export interface Unit {
  /** The smallest member id, or `phantom|<family id>` for a family without partners. */
  id: string;
  /** Left to right. Empty for a phantom unit. */
  members: string[];
  /** The families of the unit, in the order of their drop points from left to right. */
  families: string[];
  phantom: boolean;
  /**
   * For a family whose two partners do not stand next to each other: the
   * partner who was placed for that family (the outer one; the children's
   * line starts under that card).
   */
  outer: Map<string, string>;
  /**
   * Families of two partners who do not stand next to each other whose line
   * stays at the card of the partner who was in the family first, where it
   * started while the family had one parent (see orderMembers).
   */
  held: Set<string>;
  /**
   * Per member who is a partner in a family: their family recorded first
   * (the lowest id among the families they are a partner in, one of a single
   * parent included). The order of the cards and whose parents the unit
   * hangs under (forest.ts) start from it: nothing but removing that family
   * changes it, so no addition can move a unit.
   */
  since: Map<string, string>;
  /** How many of `members` stand on the left side (the HUSB side; units.ts, orderMembers). */
  left: number;
}

export interface UnitGraph {
  /** Sorted by id (numeric-aware), so unit indices are the same for the same tree. */
  units: Unit[];
  /** Person id to unit index. */
  unitOf: Map<string, number>;
  /** Family id to the unit index of its partners (or its phantom unit). */
  familyUnit: Map<string, number>;
  /** Partners of every family that are in the tree, without repeats, in GEDCOM order. */
  partners: Map<string, string[]>;
  /** Children of every family (people with the family in their famc), oldest first. */
  children: Map<string, string[]>;
  /** Every person's parent families that exist, without repeats, in record order. */
  famc: Map<string, string[]>;
  /** Every parent link, ordered by child id and then famc position. */
  links: ParentLink[];
  /** Link index by `${child}|${family}`. */
  linkOf: Map<string, number>;
  /**
   * Units joined by parent links, in the order of record: by the smallest
   * person id a group holds. The first is the family; the others are
   * separate branches. Each group lists its unit indices ascending.
   */
  groups: number[][];
  /** Every person id, numeric-aware ascending. */
  persons: string[];
}

class UnionFind {
  private readonly parent: Int32Array;
  constructor(size: number) {
    this.parent = new Int32Array(size);
    for (let i = 0; i < size; i++) this.parent[i] = i;
  }
  find(i: number): number {
    let root = i;
    while (this.parent[root] !== root) root = this.parent[root]!;
    while (this.parent[i] !== root) {
      const next = this.parent[i]!;
      this.parent[i] = root;
      i = next;
    }
    return root;
  }
  union(a: number, b: number): void {
    const ra = this.find(a);
    const rb = this.find(b);
    // The smaller index wins, so that the result is the same in any order.
    if (ra < rb) this.parent[rb] = ra;
    else if (rb < ra) this.parent[ra] = rb;
  }
}

function unique<T>(items: Iterable<T>): T[] {
  return [...new Set(items)];
}

/**
 * Puts the families of a unit in the order of their drop points (where the
 * line to the children starts), left to right. A family of two neighbours
 * drops from the gap between them (the place between the two cards); a
 * family of one partner from the middle of that card (the card's place), and
 * so does a family whose line stays at its first parent's card (`held`); any
 * other family of two partners with others between them from the card of
 * the partner placed for it (`outer`), on the side of that card that faces
 * the other partner (a quarter place towards it).
 *
 * Families that drop from the same card (a person's families of one parent,
 * and those of them whose free place was taken, `held`) are in the order of
 * record, the one recorded first nearest the person's partners: newest first
 * on the left side (a HUSB), oldest first on the right side (a WIFE). The
 * key depends on the card alone, not on how many partners a family has, so
 * that it is a total order and stays when a free place is taken (with
 * newest first for families of one parent
 * only and oldest first for the others, three families at one card could
 * compare in a ring, and one whose free place was taken changed places with
 * its neighbours). Anything else that shares a place (a couple recorded
 * twice) goes by family id. Not by marriage year: a year set or changed
 * later would turn their children round.
 */
export function arrangeFamilies(unit: Unit, graph: Pick<UnitGraph, 'partners'>) {
  if (unit.phantom) return;
  const at = new Map(unit.members.map((id, i) => [id, i]));
  const dropPosition = (familyId: string): number => {
    const positions = (graph.partners.get(familyId) ?? []).map((id) => at.get(id) ?? 0);
    const [a = 0, b] = positions;
    if (b === undefined) return a;
    if (Math.abs(a - b) === 1) return Math.min(a, b) + 0.5;
    const outer = unit.outer.get(familyId);
    const card = outer !== undefined ? (at.get(outer) ?? Math.max(a, b)) : Math.max(a, b);
    if (unit.held.has(familyId)) return card;
    const other = card === a ? b : a;
    return card + (other > card ? 0.25 : -0.25);
  };
  const positions = new Map(unit.families.map((id) => [id, dropPosition(id)]));
  unit.families.sort((a, b) => {
    const [p, q] = [positions.get(a)!, positions.get(b)!];
    if (p !== q) return numCmp(p, q);
    // The same place: the key depends on the place alone.
    return Number.isInteger(p) && p < unit.left ? idCmp(b, a) : idCmp(a, b);
  });
}

/**
 * The order of the cards of a unit of two or more people. Every person has a
 * side and a place on it, both taken from the person's own record only:
 *
 * - `since`: the person's family recorded first (the lowest id among the
 *   families they are a partner in, a family of one parent included);
 * - the side: the slot the person has in that family, HUSB left and WIFE
 *   right (for two men or two women, the record's order).
 *
 * The left side stands from the middle outward in the order of `since`, and
 * so does the right side: a man with three wives stands left of all three,
 * the first beside him; a woman with two husbands right of both, the first
 * beside her. A couple of two stands as its record has them.
 *
 * Why so: the place of every
 * card that was there depends on nothing another person or family can
 * change. A new partner (a new family, or the free place of an old family
 * of one parent taken) is put in at its place and every other card keeps its
 * order; a partner removed takes only their own card away; a marriage year
 * moves nobody. With the first couple in the middle and later partners on
 * the other side (as before), a partner who took the free place of an older
 * family of one parent became the "first" couple and turned the unit round,
 * and so did removing a partner of the first couple.
 */
function orderMembers(
  members: readonly string[],
  families: readonly string[],
  partners: ReadonlyMap<string, string[]>,
  slotOf: (familyId: string, person: string) => number,
  firstChild: (familyId: string) => string | undefined,
): {
  members: string[];
  outer: Map<string, string>;
  held: Set<string>;
  since: Map<string, string>;
  left: number;
} {
  const since = new Map<string, string>();
  for (const familyId of [...families].sort(idCmp)) {
    for (const id of partners.get(familyId) ?? []) if (!since.has(id)) since.set(id, familyId);
  }
  const sinceOf = (id: string): string => since.get(id) ?? '';
  const byPlace = (a: string, b: string): number => idCmp(sinceOf(a), sinceOf(b)) || idCmp(a, b);
  const left: string[] = [];
  const right: string[] = [];
  for (const id of members) {
    const familyId = since.get(id);
    (familyId !== undefined && slotOf(familyId, id) === 1 ? right : left).push(id);
  }
  left.sort(byPlace).reverse();
  right.sort(byPlace);
  const order = [...left, ...right];
  // Families whose partners are not neighbours drop from the card of the
  // partner who joined later (the later `since`, on a tie the right one): a
  // man's later wife, a woman's later husband. So the drops of a person's
  // families stay in the order they had when one of them gets a partner,
  // or when somebody comes to stand between two partners.
  //
  // Except a family of one parent whose free place was taken by somebody who
  // did not come to stand beside the parent (`held`): its line stays at the
  // parent's card, where it started before, among the parent's families of
  // one parent (otherwise a stepfather's own child alone moved past his
  // wife's son when a mother was added for it). The record shows
  // such a family: the partner who joined it last (the later `since`, on a
  // tie the higher id) was entered after the family's first child, and a
  // card entered before that partner stands between the two. Both hold for every later change but a removal: new
  // people have the highest ids, and a new child has a higher id than the
  // first one. (A newcomer who comes to stand beside the parent moves the
  // line to the gap between the two, as for any couple: a known limitation
  // (robust.test.ts) when the parent has an earlier family of one parent at
  // the same card.)
  const at = new Map(order.map((id, i) => [id, i]));
  const outer = new Map<string, string>();
  const held = new Set<string>();
  for (const familyId of families) {
    const [p, q] = partners.get(familyId) ?? [];
    if (p === undefined || q === undefined) continue;
    const [i, j] = [at.get(p)!, at.get(q)!];
    if (Math.abs(i - j) === 1) continue;
    const bySince = idCmp(sinceOf(p), sinceOf(q));
    const joinedLast = bySince > 0 || (bySince === 0 && idCmp(p, q) > 0) ? p : q;
    const first = firstChild(familyId);
    const between = order.slice(Math.min(i, j) + 1, Math.max(i, j));
    if (
      first !== undefined &&
      idCmp(joinedLast, first) > 0 &&
      between.some((id) => idCmp(id, joinedLast) < 0)
    ) {
      outer.set(familyId, joinedLast === p ? q : p);
      held.add(familyId);
      continue;
    }
    outer.set(familyId, bySince > 0 || (bySince === 0 && i > j) ? p : q);
  }
  return { members: order, outer, held, since, left: left.length };
}

export function buildUnits(index: TreeIndex): UnitGraph {
  const persons = [...index.persons.keys()].sort(idCmp);
  const familyIds = [...index.families.keys()].sort(idCmp);

  const partners = new Map<string, string[]>();
  for (const familyId of familyIds) {
    const family = index.families.get(familyId)!;
    partners.set(
      familyId,
      unique(
        family.partners.filter(
          (id): id is string => typeof id === 'string' && index.persons.has(id),
        ),
      ),
    );
  }

  /** 0 for the HUSB slot, 1 for WIFE. */
  const slotOf = (familyId: string, person: string): number =>
    index.families.get(familyId)!.partners.indexOf(person) === 1 ? 1 : 0;

  const famc = new Map<string, string[]>();
  const childrenOf = new Map<string, string[]>();
  for (const id of persons) {
    const person = index.persons.get(id)!;
    const own = unique(person.famc.filter((familyId) => index.families.has(familyId)));
    famc.set(id, own);
    for (const familyId of own) {
      const list = childrenOf.get(familyId);
      if (list) list.push(id);
      else childrenOf.set(familyId, [id]);
    }
  }
  const children = new Map<string, string[]>();
  for (const familyId of familyIds) {
    const list = childrenOf.get(familyId);
    if (!list) continue;
    const recorded = index.families.get(familyId)!.children;
    const position = (id: string): number => {
      const at = recorded.indexOf(id);
      return at < 0 ? Infinity : at;
    };
    children.set(
      familyId,
      list.sort(
        (a, b) =>
          numCmp(
            yearKey(index.persons.get(a)?.birthYear ?? null),
            yearKey(index.persons.get(b)?.birthYear ?? null),
          ) ||
          numCmp(position(a), position(b)) ||
          idCmp(a, b),
      ),
    );
  }

  /**
   * The family's child entered first (the smallest id among its children,
   * those linked to it as a second family included: a family of one parent
   * may have only such children, and the partner who takes its free place is
   * new, so entered after every one of them). An addition never changes it:
   * a new child has the highest id.
   */
  const firstChild = (familyId: string): string | undefined => {
    let first: string | undefined;
    for (const id of children.get(familyId) ?? []) {
      if (first === undefined || idCmp(id, first) < 0) first = id;
    }
    return first;
  };

  // Couples: everybody who shares a family as a partner.
  const personIndex = new Map(persons.map((id, i) => [id, i]));
  const union = new UnionFind(persons.length);
  for (const familyId of familyIds) {
    const [first, ...others] = partners.get(familyId)!;
    if (first === undefined) continue;
    for (const other of others) union.union(personIndex.get(first)!, personIndex.get(other)!);
  }
  const membersByRoot = new Map<number, string[]>();
  persons.forEach((id, i) => {
    const root = union.find(i);
    const list = membersByRoot.get(root);
    if (list) list.push(id);
    else membersByRoot.set(root, [id]);
  });

  interface Draft {
    id: string;
    members: string[];
    families: string[];
    phantom: boolean;
  }
  const drafts: Draft[] = [];
  const draftOfPerson = new Map<string, Draft>();
  for (const members of membersByRoot.values()) {
    const draft: Draft = { id: members[0]!, members, families: [], phantom: false };
    drafts.push(draft);
    for (const id of members) draftOfPerson.set(id, draft);
  }
  for (const familyId of familyIds) {
    const own = partners.get(familyId)!;
    if (own.length > 0) {
      draftOfPerson.get(own[0]!)!.families.push(familyId);
    } else if (children.has(familyId)) {
      drafts.push({ id: `phantom|${familyId}`, members: [], families: [familyId], phantom: true });
    }
  }
  drafts.sort((a, b) => idCmp(a.id, b.id));

  const units: Unit[] = drafts.map((draft) => {
    const unit: Unit = {
      id: draft.id,
      members: draft.members,
      families: draft.families,
      phantom: draft.phantom,
      outer: new Map(),
      held: new Set(),
      since: new Map(),
      left: 0,
    };
    if (!draft.phantom) {
      const ordered = orderMembers(draft.members, draft.families, partners, slotOf, firstChild);
      unit.members = ordered.members;
      unit.outer = ordered.outer;
      unit.held = ordered.held;
      unit.since = ordered.since;
      unit.left = ordered.left;
    }
    arrangeFamilies(unit, { partners });
    return unit;
  });

  const unitOf = new Map<string, number>();
  const familyUnit = new Map<string, number>();
  units.forEach((unit, i) => {
    for (const id of unit.members) unitOf.set(id, i);
    for (const familyId of unit.families) familyUnit.set(familyId, i);
  });

  const links: ParentLink[] = [];
  const linkOf = new Map<string, number>();
  for (const id of persons) {
    famc.get(id)!.forEach((familyId, i) => {
      const parentUnit = familyUnit.get(familyId);
      if (parentUnit === undefined) return;
      linkOf.set(`${id}|${familyId}`, links.length);
      links.push({ child: id, family: familyId, index: i, childUnit: unitOf.get(id)!, parentUnit });
    });
  }

  // Groups: units joined by parent links.
  const groupUnion = new UnionFind(units.length);
  for (const link of links) groupUnion.union(link.childUnit, link.parentUnit);
  const byRoot = new Map<number, number[]>();
  units.forEach((_, i) => {
    const root = groupUnion.find(i);
    const list = byRoot.get(root);
    if (list) list.push(i);
    else byRoot.set(root, [i]);
  });
  // Groups in the order of record: by the first recorded person each holds
  // (the smallest person id). The family (groups[0]) is the group of the
  // first recorded person of the tree; the separate branches follow in the
  // same order. An id given later is always higher, so no addition (a
  // child, a partner, parents, a brother or sister, with or without a new
  // family) changes the key of any group, and none moves past another.
  // Never by size: with the largest group first, a child added to a
  // separate branch of about the family's size made it the family, placed
  // first and lined up against, and every row with cards of both changed its
  // order; and a person added to one separate branch moved it past
  // another. Not
  // by the lowest family id either: a group without a family then stood
  // after every group with one, so a partner or parents for one of several
  // people without a family gave that one the newest family and moved it
  // ahead of the others. Every group
  // holds a person (a family without partners is a group only through its
  // children), and a unit's id is its smallest person id.
  const recordKey = (group: number[]): string => {
    let first: string | undefined;
    for (const u of group) {
      const unit = units[u]!;
      if (!unit.phantom && (first === undefined || idCmp(unit.id, first) < 0)) first = unit.id;
    }
    return first ?? units[group[0]!]!.id;
  };
  const keys = new Map([...byRoot.values()].map((group) => [group, recordKey(group)]));
  const groups = [...byRoot.values()].sort((a, b) => idCmp(keys.get(a)!, keys.get(b)!));

  return {
    units,
    unitOf,
    familyUnit,
    partners,
    children,
    famc,
    links,
    linkOf,
    groups,
    persons,
  };
}
