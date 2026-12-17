// Tests only: single changes to a family tree, made as the server makes them
// (internal/tree), and the check of the rule every single change must keep on
// the whole map: no card that was on the map changes its row, and no row
// changes its left-to-right order, so nobody is somewhere else after an edit.
//
// New people and families get the next free ids (the server's counters never
// hand out an id twice, so a new family always has the highest id); a removed
// person leaves the families, and a family left with fewer than two members
// goes, as the server's cleanup does. Every name is invented.

import { indexViewModel, type Family, type Person, type TreeIndex, type ViewModel } from '../model';
import { buildForest } from './forest';
import { idCmp } from './order';
import { wholeLayout } from './layout';
import { assignRows } from './rows';
import { cardSizes, family } from './testing';
import type { WholeLayout } from './types';
import { buildUnits } from './units';

export interface Change {
  model: ViewModel;
  what: string;
  /** People taken out of the tree by the change. */
  removed: string[];
}

export function layoutOf(index: TreeIndex, textScale = 1, viewportWidth = 1280): WholeLayout {
  return wholeLayout(index, {
    cardSize: cardSizes({ textScale, viewportWidth }),
    textScale,
  });
}

/** The next free id after the largest one with this prefix. */
function nextId(prefix: string, ids: readonly string[]): () => string {
  let n = 0;
  for (const id of ids) {
    const match = new RegExp(`^${prefix}(\\d+)$`).exec(id);
    if (match) n = Math.max(n, Number(match[1]));
  }
  return () => `${prefix}${++n}`;
}

/** A copy of the model with helpers that add people and families as the server does. */
function editable(model: ViewModel) {
  const m: ViewModel = structuredClone(model);
  const personId = nextId(
    'I',
    m.persons.map((p) => p.id),
  );
  const familyId = nextId(
    'F',
    m.families.map((f) => f.id),
  );
  const newPerson = (sex: 'M' | 'F', birthYear: number | null, given: string): Person => {
    const id = personId();
    const person: Person = {
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given, surname: 'Pálfi' }],
      sex,
      birthYear,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: [],
      fams: [],
    };
    m.persons.push(person);
    return person;
  };
  const byId = new Map(m.persons.map((p) => [p.id, p]));
  const families = new Map(m.families.map((f) => [f.id, f]));
  const year = (p: Person | undefined, plus: number): number => (p?.birthYear ?? 1950) + plus;
  return { m, familyId, newPerson, byId, families, year };
}

/** Parents (a new couple) for somebody who has none on record. */
export function withParents(model: ViewModel, childId: string): Change {
  const { m, familyId, newPerson, byId, year } = editable(model);
  const child = byId.get(childId)!;
  const father = newPerson('M', year(child, -28), 'Dömötör');
  const mother = newPerson('F', year(child, -26), 'Emőke');
  const id = familyId();
  m.families.push({ id, partners: [father.id, mother.id], children: [child.id], marrYear: null });
  father.fams.push(id);
  mother.fams.push(id);
  child.famc.push(id);
  return { model: m, what: `parents for ${child.id}`, removed: [] };
}

/**
 * When a new marriage is dated: `none` (undated), `earlier` (a year before
 * every marriage of the person on record) or `later` (after all of them).
 */
export type MarriageWhen = 'none' | 'earlier' | 'later';

function marriageYears(model: { families: Map<string, Family> }, p: Person): number[] {
  return p.fams
    .map((f) => model.families.get(f)?.marrYear)
    .filter((y): y is number => typeof y === 'number');
}

/** A new partner for somebody, with or without a new child of the two. */
export function withPartner(
  model: ViewModel,
  personId: string,
  child: boolean,
  when: MarriageWhen = 'none',
): Change {
  const e = editable(model);
  const { m, familyId, newPerson, byId, year } = e;
  const partner = byId.get(personId)!;
  const years = marriageYears(e, partner);
  const marrYear =
    when === 'none'
      ? null
      : when === 'earlier'
        ? years.length > 0
          ? Math.min(...years) - 1
          : year(partner, 18)
        : years.length > 0
          ? Math.max(...years) + 1
          : year(partner, 40);
  const other = newPerson(partner.sex === 'F' ? 'M' : 'F', year(partner, 2), 'Bella');
  const id = familyId();
  const family: Family = {
    id,
    partners: partner.sex === 'F' ? [other.id, partner.id] : [partner.id, other.id],
    children: [],
    marrYear,
  };
  m.families.push(family);
  partner.fams.push(id);
  other.fams.push(id);
  if (child) {
    const kid = newPerson('M', year(partner, 27), 'Csongor');
    kid.famc.push(id);
    family.children.push(kid.id);
  }
  const dated = marrYear === null ? '' : `, married ${marrYear} (${when})`;
  return {
    model: m,
    what: `partner${child ? ' with a child' : ''} for ${partner.id}${dated}`,
    removed: [],
  };
}

/** A new youngest child of a family. */
export function withChild(model: ViewModel, familyId: string): Change {
  const { m, newPerson, byId, families, year } = editable(model);
  const family = families.get(familyId)!;
  const parent = family.partners.find((id) => id !== null);
  const child = newPerson('F', year(byId.get(parent ?? ''), 25), 'Ágota');
  family.children.push(child.id);
  child.famc.push(family.id);
  return { model: m, what: `a child of ${family.id}`, removed: [] };
}

/**
 * A new younger brother or sister, as the server's AddSibling makes one: a
 * child of the person's first parent family, or, for somebody without
 * parents, a new family without parents with both as its children.
 */
export function withSibling(model: ViewModel, personId: string): Change {
  const { m, familyId, newPerson, byId, families, year } = editable(model);
  const person = byId.get(personId)!;
  const sibling = newPerson('M', year(person, 2), 'Barnabás');
  const existing = person.famc[0];
  if (existing !== undefined && families.has(existing)) {
    families.get(existing)!.children.push(sibling.id);
    sibling.famc.push(existing);
  } else {
    const id = familyId();
    m.families.push({
      id,
      partners: [null, null],
      children: [person.id, sibling.id],
      marrYear: null,
    });
    person.famc.push(id);
    sibling.famc.push(id);
  }
  return { model: m, what: `a sibling for ${person.id}`, removed: [] };
}

/**
 * A marriage year set on an undated family, or changed on a dated one: to a
 * year before every other marriage of both partners (so that, by year, it
 * would become their first), or after all of them when it already is the
 * first.
 */
export function withMarriageYear(model: ViewModel, familyId: string): Change {
  const e = editable(model);
  const family = e.families.get(familyId)!;
  const partners = family.partners.filter((id): id is string => id !== null);
  const others = partners.flatMap((id) =>
    e.byId
      .get(id)!
      .fams.filter((f) => f !== familyId)
      .map((f) => e.families.get(f)?.marrYear)
      .filter((y): y is number => typeof y === 'number'),
  );
  const born = partners.map((id) => e.byId.get(id)!.birthYear).find((y) => typeof y === 'number');
  const was = family.marrYear;
  let next: number;
  if (others.length === 0) next = was === null ? (born ?? 1930) + 22 : was + 7;
  else if (was === null || was >= Math.min(...others)) next = Math.min(...others) - 1;
  else next = Math.max(...others) + 1;
  family.marrYear = next;
  return {
    model: e.m,
    what: `marriage year of ${familyId} ${was ?? 'none'} -> ${next}`,
    removed: [],
  };
}

/** A birth year set (when unknown) or changed. */
export function withBirthYear(model: ViewModel, personId: string, birthYear: number): Change {
  const { m, byId } = editable(model);
  const person = byId.get(personId)!;
  const was = person.birthYear;
  person.birthYear = birthYear;
  return {
    model: m,
    what: `birth year of ${personId} ${was ?? 'none'} -> ${birthYear}`,
    removed: [],
  };
}

/** A family that relates nobody to anybody goes, as the server's cleanup does (internal/tree). */
function cleanup(m: ViewModel): void {
  const empty = new Set(
    m.families
      .filter((f) => f.partners.filter((x) => x !== null).length + f.children.length < 2)
      .map((f) => f.id),
  );
  m.families = m.families.filter((f) => !empty.has(f.id));
  for (const p of m.persons) {
    p.famc = p.famc.filter((f) => !empty.has(f));
    p.fams = p.fams.filter((f) => !empty.has(f));
  }
}

/** Somebody removed from the tree, as the server's delete does. */
export function without(model: ViewModel, personId: string): Change {
  const m: ViewModel = structuredClone(model);
  m.persons = m.persons.filter((p) => p.id !== personId);
  for (const f of m.families) {
    f.children = f.children.filter((c) => c !== personId);
    f.partners = f.partners.map((x) => (x === personId ? null : x)) as Family['partners'];
  }
  cleanup(m);
  return { model: m, what: `${personId} removed`, removed: [personId] };
}

/** Somebody taken out of one family, as a partner or as a child (the server's RemoveFromFamily). */
export function unlinked(model: ViewModel, familyId: string, personId: string): Change {
  const m: ViewModel = structuredClone(model);
  const family = m.families.find((f) => f.id === familyId)!;
  const role = family.children.includes(personId) ? 'child' : 'partner';
  family.children = family.children.filter((c) => c !== personId);
  family.partners = family.partners.map((x) => (x === personId ? null : x)) as Family['partners'];
  const person = m.persons.find((p) => p.id === personId)!;
  person.famc = person.famc.filter((f) => f !== familyId);
  person.fams = person.fams.filter((f) => f !== familyId);
  cleanup(m);
  return { model: m, what: `${personId} taken out of ${familyId} as a ${role}`, removed: [] };
}

/** The slot a partner of this sex takes in a family (the server's freeTag): the own one if free. */
function freeSlot(family: Family, sex: string): 0 | 1 | undefined {
  const own = sex === 'F' ? 1 : 0;
  if (family.partners[own] === null) return own;
  return family.partners[1 - own] === null ? ((1 - own) as 0 | 1) : undefined;
}

/**
 * A new partner who takes the free place of a family of one parent (the
 * server's AddSpouse with a family: "also the parent of X and Y?"). Null
 * when the family has no free place.
 */
export function withSpouseInto(model: ViewModel, familyId: string): Change | null {
  const { m, newPerson, byId, families, year } = editable(model);
  const family = families.get(familyId)!;
  const alone = family.partners.filter((x): x is string => x !== null);
  if (alone.length !== 1) return null;
  const parent = byId.get(alone[0]!)!;
  const spouse = newPerson(parent.sex === 'F' ? 'M' : 'F', year(parent, 1), 'Bella');
  const slot = freeSlot(family, spouse.sex)!;
  family.partners[slot] = spouse.id;
  spouse.fams.push(family.id);
  return { model: m, what: `a partner into ${familyId} beside ${parent.id}`, removed: [] };
}

/**
 * A new child of somebody with the other parent unknown (the server's
 * AddChild with `unknown`): into the person's family of one parent, or a new
 * one with the person in the slot of their sex.
 */
export function withChildAlone(model: ViewModel, personId: string): Change {
  const { m, familyId, newPerson, byId, families, year } = editable(model);
  const parent = byId.get(personId)!;
  let family = parent.fams
    .map((id) => families.get(id))
    .find((f) => f !== undefined && f.partners.filter((x) => x !== null).length === 1);
  const child = newPerson('M', year(parent, 26), 'Kálmán');
  if (!family) {
    family = {
      id: familyId(),
      partners: (parent.sex === 'F' ? [null, parent.id] : [parent.id, null]) as Family['partners'],
      children: [],
      marrYear: null,
    };
    m.families.push(family);
    parent.fams.push(family.id);
  }
  family.children.push(child.id);
  child.famc.push(family.id);
  return { model: m, what: `a child of ${personId} alone (${family.id})`, removed: [] };
}

/**
 * A new father or mother, alone, for somebody without parents on record
 * (the server's AddParent when the child has no parent family): a new family
 * of one parent.
 */
export function withParentAlone(model: ViewModel, childId: string, sex: 'M' | 'F'): Change {
  const { m, familyId, newPerson, byId, year } = editable(model);
  const child = byId.get(childId)!;
  const parent = newPerson(sex, year(child, -27), sex === 'M' ? 'Dömötör' : 'Emőke');
  const id = familyId();
  m.families.push({
    id,
    partners: (sex === 'M' ? [parent.id, null] : [null, parent.id]) as Family['partners'],
    children: [child.id],
    marrYear: null,
  });
  parent.fams.push(id);
  child.famc.push(id);
  return {
    model: m,
    what: `a ${sex === 'M' ? 'father' : 'mother'} alone for ${childId}`,
    removed: [],
  };
}

/**
 * A new father or mother in the free place of somebody's first parent
 * family (the server's AddParent when that family has one parent). Null
 * when there is no such place.
 */
export function withParentInto(model: ViewModel, childId: string): Change | null {
  const { m, newPerson, byId, families, year } = editable(model);
  const child = byId.get(childId)!;
  const family = families.get(child.famc[0] ?? '');
  if (!family) return null;
  const sex = family.partners[0] === null ? 'M' : family.partners[1] === null ? 'F' : undefined;
  if (sex === undefined) return null;
  const parent = newPerson(sex, year(child, -27), sex === 'M' ? 'Dömötör' : 'Emőke');
  family.partners[sex === 'M' ? 0 : 1] = parent.id;
  parent.fams.push(family.id);
  return {
    model: m,
    what: `a ${sex === 'M' ? 'father' : 'mother'} into ${family.id} for ${childId}`,
    removed: [],
  };
}

/**
 * Whether a change that takes the free place of a family of one parent (the
 * two "into the free place" kinds) is the known limitation of robust.test.ts:
 * the newcomer comes to stand beside the parent, so the family's line moves
 * from the parent's card to the gap between the two, and the parent has
 * another family of one parent, recorded before, whose children's line
 * starts at the same card between the two. The same tree with the free place
 * of that other family taken instead needs the other order of the two at the
 * card: no order keeps both. (A newcomer who does not come to stand beside
 * the parent leaves the line at the card, units.ts; the app itself keeps one
 * family of one parent per person, so only a removal or a file made
 * elsewhere gives a person two.)
 */
export function takesPlaceBesideEarlierAlone(model: ViewModel, made: Change): boolean {
  const taken = made.model.families.find((f) => {
    const was = model.families.find((x) => x.id === f.id);
    return was !== undefined && JSON.stringify(was.partners) !== JSON.stringify(f.partners);
  });
  if (!taken) return false;
  const was = model.families.find((f) => f.id === taken.id)!;
  const parent = was.partners.find((x) => x !== null);
  const newcomer = taken.partners.find((x) => x !== null && x !== parent);
  if (!parent || !newcomer) return false;
  const earlierAlone = model.families.some(
    (f) =>
      f.id !== taken.id &&
      idCmp(f.id, taken.id) < 0 &&
      f.children.length > 0 &&
      f.partners.includes(parent) &&
      f.partners.filter((x) => x !== null).length === 1,
  );
  if (!earlierAlone) return false;
  const graph = buildUnits(indexViewModel(made.model));
  const members = graph.units[graph.unitOf.get(parent)!]!.members;
  return Math.abs(members.indexOf(parent) - members.indexOf(newcomer)) === 1;
}

/**
 * The sex of somebody corrected, as the server's EditPerson does: then a man
 * in the WIFE slot and a woman in the HUSB slot of one family change places
 * (normalizeSlots), and a single partner moves to the slot of their sex when
 * it is free.
 */
export function withSex(model: ViewModel, personId: string, sex: 'M' | 'F'): Change {
  const { m, byId, families } = editable(model);
  const person = byId.get(personId)!;
  const was = person.sex;
  person.sex = sex;
  const want = (id: string | null): number | undefined => {
    const x = id === null ? undefined : byId.get(id)?.sex;
    return x === 'M' ? 0 : x === 'F' ? 1 : undefined;
  };
  for (const familyId of person.fams) {
    const family = families.get(familyId);
    if (!family) continue;
    const [a, b] = family.partners;
    if (a !== null && b !== null) {
      const [wa, wb] = [want(a), want(b)];
      if (wa !== undefined && wb !== undefined && wa !== wb && wa !== 0) family.partners = [b, a];
    } else {
      const lone = a ?? b;
      const w = want(lone);
      if (lone !== null && w !== undefined && family.partners[w] === null) {
        family.partners = (w === 0 ? [lone, null] : [null, lone]) as Family['partners'];
      }
    }
  }
  return { model: m, what: `sex of ${personId} ${was} -> ${sex}`, removed: [] };
}

/** Two people already in the tree made partners (the server's AddSpouse with an existing person). */
export function linkedSpouses(model: ViewModel, a: string, b: string): Change {
  const { m, familyId, byId } = editable(model);
  const [pa, pb] = [byId.get(a)!, byId.get(b)!];
  const id = familyId();
  const partners: Family['partners'] =
    pa.sex === 'F' && pb.sex !== 'F' ? [pb.id, pa.id] : [pa.id, pb.id];
  m.families.push({ id, partners, children: [], marrYear: null });
  pa.fams.push(id);
  pb.fams.push(id);
  return { model: m, what: `${a} and ${b} made partners`, removed: [] };
}

/**
 * Somebody already in the tree made the parent of somebody without parents
 * (the server's AddParent with an existing person): the child goes into the
 * parent's first family of one parent (soleFamily), or a new one.
 */
export function linkedParent(model: ViewModel, childId: string, parentId: string): Change {
  const { m, familyId, byId, families } = editable(model);
  const [child, parent] = [byId.get(childId)!, byId.get(parentId)!];
  let family = parent.fams
    .map((f) => families.get(f))
    .find(
      (f) =>
        f && f.partners.filter((x) => x !== null).length === 1 && f.partners.includes(parentId),
    );
  if (!family) {
    family = { id: familyId(), partners: [null, null], children: [], marrYear: null };
    family.partners[parent.sex === 'F' ? 1 : 0] = parent.id;
    m.families.push(family);
    parent.fams.push(family.id);
  }
  family.children.push(child.id);
  child.famc.push(family.id);
  return { model: m, what: `${parentId} made a parent of ${childId}`, removed: [] };
}

/** An in-law: the first recorded partner of a family whose other partner has parents on record. */
export function isInLaw(model: ViewModel, p: Person): boolean {
  const families = new Map(model.families.map((f) => [f.id, f]));
  const persons = new Map(model.persons.map((x) => [x.id, x]));
  return p.fams.some((f) => {
    const [first, second] = families.get(f)?.partners ?? [];
    return first === p.id && !!second && (persons.get(second)?.famc.length ?? 0) > 0;
  });
}

/**
 * The order of a family's children the layout uses (units.ts): birth year,
 * unknown last, then the order of record. Used to tell a birth year that
 * keeps a person's place among the brothers and sisters from one that moves
 * it (which promise 5, children oldest first, must then show).
 */
export function siblingOrder(model: ViewModel, familyId: string): string[] {
  const family = model.families.find((f) => f.id === familyId);
  if (!family) return [];
  const persons = new Map(model.persons.map((p) => [p.id, p]));
  const kids = model.persons.filter((p) => p.famc.includes(familyId)).map((p) => p.id);
  const at = (id: string): number => {
    const i = family.children.indexOf(id);
    return i < 0 ? Infinity : i;
  };
  const year = (id: string): number => persons.get(id)?.birthYear ?? Infinity;
  return kids.sort((a, b) => year(a) - year(b) || at(a) - at(b) || (a < b ? -1 : a > b ? 1 : 0));
}

/** Every person's connected relatives (partners, parents, children): one number per group. */
export function groupsOf(model: ViewModel): { of: Map<string, number>; members: string[][] } {
  const parent = new Map<string, string>();
  const find = (x: string): string => {
    let r = x;
    while (parent.get(r) !== r) r = parent.get(r)!;
    parent.set(x, r);
    return r;
  };
  for (const p of model.persons) parent.set(p.id, p.id);
  for (const f of model.families) {
    const members = [...f.partners, ...f.children].filter(
      (id): id is string => id !== null && parent.has(id),
    );
    for (const id of members.slice(1)) {
      const [a, b] = [find(members[0]!), find(id)];
      if (a !== b) parent.set(b, a);
    }
  }
  const of = new Map<string, number>();
  const index = new Map<string, number>();
  const members: string[][] = [];
  for (const p of model.persons) {
    const root = find(p.id);
    let g = index.get(root);
    if (g === undefined) {
      g = members.length;
      index.set(root, g);
      members.push([]);
    }
    members[g]!.push(p.id);
    of.set(p.id, g);
  }
  return { of, members };
}

export interface Comparison {
  /** What broke the rule, one line per card or row. */
  broken: string[];
  /** Share of the cards both drawings have that moved sideways against the rest of the map. */
  share: number;
}

/**
 * What binds for every single change: no card
 * changes its row (all rows may move together, when a change adds a row on
 * top) and no row changes its left-to-right order. Cards are compared by key
 * ("máshol a fán" cards included), over the cards both drawings have. The
 * one exception, by design: a removal can split a connected group
 * of relatives, and two changes can join two; whoever is not in the largest
 * part the old and the new group have in common (the relative a removed
 * child was all that joined to the family, a separate branch that joins the
 * map) stands somewhere else, as a separate branch does. Everybody in that
 * largest part is held to the rule (a split must not exempt the whole
 * remaining group). Also returns the
 * share of the cards both drawings have that moved sideways against the
 * rest of the map (the commonest shift counts as none; reported, not a
 * limit). Works both ways: an undo is the comparison of the changed tree
 * with the one before.
 */
export function compare(
  model: ViewModel,
  base: WholeLayout,
  made: Change,
  textScale: number,
  viewportWidth: number,
  after: WholeLayout = layoutOf(indexViewModel(made.model), textScale, viewportWidth),
  exempt: ReadonlySet<string> = new Set(),
): Comparison {
  const { what } = made;
  const before = groupsOf(model);
  const later = groupsOf(made.model);
  // The parts old and new groups have in common, over the people of both trees.
  const part = (id: string): string => `${before.of.get(id)}>${later.of.get(id)}`;
  const partSize = new Map<string, number>();
  for (const id of before.of.keys()) {
    if (later.of.has(id)) partSize.set(part(id), (partSize.get(part(id)) ?? 0) + 1);
  }
  const largestOld = new Map<number, number>();
  const largestNew = new Map<number, number>();
  for (const [key, size] of partSize) {
    const [x, y] = key.split('>').map(Number) as [number, number];
    largestOld.set(x, Math.max(largestOld.get(x) ?? 0, size));
    largestNew.set(y, Math.max(largestNew.get(y) ?? 0, size));
  }
  const cut = (id: string): boolean => {
    if (exempt.has(id)) return true;
    const [x, y] = [before.of.get(id), later.of.get(id)];
    if (x === undefined || y === undefined) return false;
    const size = partSize.get(part(id))!;
    return size !== largestOld.get(x) || size !== largestNew.get(y);
  };
  const personOf = (key: string): string => key.slice(key.lastIndexOf('|') + 1);
  const was = new Map(base.boxes.map((box) => [box.key, box]));
  const now = new Map(after.boxes.map((box) => [box.key, box]));
  const both = [...was.keys()].filter(
    (key) => now.has(key) && !exempt.has(key) && !cut(personOf(key)),
  );
  const kept = new Set(both);
  // All rows may move down together (a new row on top).
  const lifts = new Map<number, number>();
  for (const key of both) {
    const d = now.get(key)!.generation - was.get(key)!.generation;
    lifts.set(d, (lifts.get(d) ?? 0) + 1);
  }
  const lift = [...lifts].sort((a, b) => b[1] - a[1] || a[0] - b[0])[0]?.[0] ?? 0;
  const broken: string[] = [];
  const shifts = new Map<number, number>();
  for (const key of both) {
    const x = was.get(key)!;
    const y = now.get(key)!;
    if (y.generation - lift !== x.generation) {
      broken.push(`${what}: ${key} changed row ${x.generation} -> ${y.generation - lift}`);
    }
    const d = Math.round(y.x - x.x);
    shifts.set(d, (shifts.get(d) ?? 0) + 1);
  }
  const rows = (layout: WholeLayout, by: number): Map<number, string[]> => {
    const result = new Map<number, string[]>();
    // Boxes are in reading order (row, then left to right).
    for (const box of layout.boxes) {
      if (!kept.has(box.key)) continue;
      const row = box.generation - by;
      const list = result.get(row);
      if (list) list.push(box.key);
      else result.set(row, [box.key]);
    }
    return result;
  };
  const a = rows(base, 0);
  const b = rows(after, lift);
  for (const [row, keys] of a) {
    const next = b.get(row) ?? [];
    if (keys.join() !== next.join()) {
      const at = keys.findIndex((key, i) => next[i] !== key);
      broken.push(`${what}: row ${row} order, first at ${keys[at]} / ${next[at]}`);
    }
  }
  const moved = both.length - Math.max(0, ...shifts.values());
  return { broken, share: both.length === 0 ? 0 : moved / both.length };
}

/** A seeded random number generator in [0, 1). */
export function seeded(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return state / 4294967296;
  };
}

/** A seeded sample of about `share` of `items` (all of them when `share` is 1), in their order. */
export function sample<T>(items: readonly T[], share: number, seed: number): T[] {
  if (share >= 1) return [...items];
  const random = seeded(seed);
  return items.filter(() => random() < share);
}

/**
 * Who loses the line they hang by in a removal (a person deleted, or taken
 * out of a family as a partner or a child), with everybody who hangs below
 * them on the map before the change. That is: the people of a unit whose
 * home link (the parent family the unit hangs under, forest.ts) is gone or
 * no longer joins them (the child of that link removed, taken out of the
 * family, or no longer their partner), and the children of a family that
 * lost one of its two partners when the other one has children in another
 * family too (the family's line now starts at the remaining partner's card,
 * no longer between the two, and so among that person's families its
 * children can come first; so do the "máshol a fán" cards of its children
 * who hang elsewhere). Trees placed beside any of them go with them. Where these
 * stand afterwards is decided by the change itself: nothing on record ties
 * them to where they stood (a known limitation, robust.test.ts). Everybody
 * else is held to the rule; for the undo, the same people are exempt.
 */
export function lostTheirLine(model: ViewModel, made: Change): Set<string> {
  const index = indexViewModel(model);
  const graph = buildUnits(index);
  const rows = assignRows(graph, index);
  const forest = buildForest(graph, rows.rank, rows.dropped);
  const next = indexViewModel(made.model);
  const nextGraph = buildUnits(next);
  const out = new Set<string>();
  // Trees placed in a unit's lists, or reached through it, move with it.
  const guestsOf = new Map<number, number[]>();
  const addGuest = (u: number, tree: number): void => {
    const list = guestsOf.get(u);
    if (list) list.push(tree);
    else guestsOf.set(u, [tree]);
  };
  for (const [u, trees] of forest.guestsAfter) for (const tree of trees) addGuest(u, tree);
  for (const [familyId, trees] of forest.guestsAtEnd) {
    for (const tree of trees) addGuest(graph.familyUnit.get(familyId)!, tree);
  }
  for (const [tree, u] of forest.reachedFrom) addGuest(u, tree);
  const seen = new Set<number>();
  const below = (start: number): void => {
    const stack = [start];
    while (stack.length > 0) {
      const u = stack.pop()!;
      if (seen.has(u)) continue;
      seen.add(u);
      for (const id of graph.units[u]!.members) out.add(id);
      for (const familyId of graph.units[u]!.families) {
        for (const linkIndex of forest.entries.get(familyId) ?? []) {
          const child = graph.links[linkIndex]!.childUnit;
          if (forest.home[child] === linkIndex) stack.push(child);
          else out.add(`ref|${familyId}|${graph.links[linkIndex]!.child}`);
        }
      }
      stack.push(...(guestsOf.get(u) ?? []));
    }
  };
  graph.units.forEach((unit, u) => {
    const homeLink = forest.home[u]!;
    if (homeLink < 0) return;
    const { child, family } = graph.links[homeLink]!;
    const kept =
      next.families.has(family) && (next.persons.get(child)?.famc.includes(family) ?? false);
    const lost = unit.members.some(
      (id) =>
        next.persons.has(id) && (!kept || nextGraph.unitOf.get(id) !== nextGraph.unitOf.get(child)),
    );
    if (lost) below(u);
  });
  for (const family of index.families.values()) {
    const was = family.partners.filter((x) => x !== null).length;
    const now = next.families.get(family.id)?.partners.filter((x) => x !== null).length ?? 0;
    if (was !== 2 || now !== 1) continue;
    // Only the drops of a person with more than one family can change order.
    const remaining = next.families.get(family.id)!.partners.find((x) => x !== null)!;
    const families = index.persons.get(remaining)?.fams ?? [];
    if (families.filter((f) => (index.families.get(f)?.children.length ?? 0) > 0).length < 2) {
      continue;
    }
    for (const child of family.children) {
      const linkIndex = graph.linkOf.get(`${child}|${family.id}`);
      const unit = graph.unitOf.get(child);
      if (linkIndex !== undefined && unit !== undefined && forest.home[unit] === linkIndex) {
        below(unit);
      } else {
        out.add(`ref|${family.id}|${child}`);
      }
    }
  }
  return out;
}

/**
 * Per connected group of relatives: its first recorded person (the smallest
 * id) and that person's birth year, or `-` without one. The separate
 * branches are lined up with the main family by these people (rows.ts,
 * step f): by their years when both have one, in one row otherwise.
 */
export function rowAnchors(model: ViewModel): Map<string, string> {
  const { of, members } = groupsOf(model);
  const born = new Map(model.persons.map((p) => [p.id, p.birthYear]));
  const anchors = members.map((group) => {
    const first = [...group].sort(idCmp)[0]!;
    return `${first}:${born.get(first) ?? '-'}`;
  });
  return new Map([...of].map(([id, g]) => [id, anchors[g]!]));
}

/**
 * Whether a change is the known limitation of a separate branch's birth
 * year (robust.test.ts): with separate
 * branches on the map, it sets, changes or clears the birth year of a person
 * a branch is lined up by (the first recorded person of the main family or
 * of a branch), or removes that person. A separate branch stands in the row
 * of its birth years, measured against the main family's: a year of either
 * end of that measure, changed far enough, moves the branch to another row.
 * Read per person who is there before and after: whoever's group has
 * another anchor afterwards.
 */
export function movesALineUp(model: ViewModel, made: Change): boolean {
  if (groupsOf(model).members.length < 2 && groupsOf(made.model).members.length < 2) return false;
  const before = rowAnchors(model);
  const after = rowAnchors(made.model);
  for (const [id, anchor] of after) {
    const was = before.get(id);
    if (was === undefined || was === anchor) continue;
    // The anchor before: removed, or still in this group (its year changed,
    // or it is no longer the first). Somebody whose part of a group split
    // off from the anchor is not this conflict: the check (compare) lets
    // whoever is outside the largest common part off already.
    const first = was.slice(0, was.lastIndexOf(':'));
    if (!after.has(first) || after.get(first) === anchor) return true;
  }
  return false;
}

/**
 * A family tree grown only by changes the app makes, one after the other,
 * from a couple with a son (seeded): children with a family and alone,
 * partners, a partner or a parent into a free place, parents together or
 * one alone, brothers and sisters. So its ids are in the order of entry, as
 * in a tree entered through the app (a stepfather's own family of one
 * parent is such a shape).
 */
export function grownTree(seed: number, steps: number): ViewModel {
  const random = seeded(seed);
  let model = family(
    [
      ['I1', 'M', 1900],
      ['I2', 'F', 1902],
      ['I3', 'M', 1925],
    ],
    [['F1', 'I1', 'I2', ['I3']]],
  );
  for (let step = 0; step < steps; step++) {
    const fams = new Map(model.families.map((f) => [f.id, f]));
    const m = model;
    const makes: (() => Change | null)[] = [];
    for (const f of m.families) {
      makes.push(() => withChild(m, f.id));
      if (f.partners.filter((x) => x !== null).length === 1) {
        makes.push(() => withSpouseInto(m, f.id));
      }
    }
    for (const p of m.persons) {
      makes.push(
        () => withChildAlone(m, p.id),
        () => withPartner(m, p.id, false),
      );
      if (random() < 0.3) makes.push(() => withSibling(m, p.id));
      if (p.famc.length === 0) {
        makes.push(
          () => withParentAlone(m, p.id, 'M'),
          () => withParentAlone(m, p.id, 'F'),
        );
        if (random() < 0.3) makes.push(() => withParents(m, p.id));
      } else if (fams.get(p.famc[0]!)?.partners.includes(null)) {
        makes.push(() => withParentInto(m, p.id));
      }
    }
    const made = makes[Math.floor(random() * makes.length)]!();
    if (made) model = made.model;
  }
  return model;
}
