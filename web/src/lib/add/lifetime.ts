// Whether a new relative is most likely no longer alive, so that the add
// form can start at "Elhunyt" for them instead of "Igen, él".
//
// The tree shows a person as deceased when a death is recorded or the birth
// was more than 110 years ago (the server's rule, docs/API.md). Old
// generations are usually entered without a birth date, and then that rule
// cannot see them; but the tree around them often knows enough to say that
// the new person was born long ago: a child of theirs born in 1851, a parent
// who died in 1890. From what the tree knows, this module works out the
// LATEST year the new person can have been born, and that year decides the
// form's first answer with the server's own 110 years.
//
// The margins are cautious on purpose (a parent is at least 12 years older
// than a child, a child is born at most 70 years after a parent, a spouse or
// a brother or sister is at most 40 years younger): it is only where the
// form starts, and showing a living relative as dead is worse than the
// opposite. Unknown dates give no bound; with no bound at all the form
// starts at "Igen, él" as before. No date of the page's clock is read here:
// the caller passes the current year.
//
// Known limit: the tree's years come without their qualifier, so a date
// "after 1920" or a range "between 1900 and 1960" reads as its first year
// and is taken as if it were exact; such a date in the tree can make the
// estimate too early. A birth typed "Ennél később" in the form itself is not
// used (see typedBirthForLiving in ./form).
import type { Person, TreeIndex } from '../tree/model';
import { parentsOf, shownParentFamily, type OtherParent, type Relation } from './relations';

/** Born more than this many years ago counts as deceased (the server's rule). */
export const DECEASED_AFTER_YEARS = 110;
/** A parent is at least this many years older than their child. */
export const MIN_PARENT_AGE = 12;
/** A child is born at most this many years after a parent was. */
export const MAX_PARENT_AGE = 70;
/** A spouse, a brother or a sister is born at most this many years after the person. */
export const MAX_GAP = 40;
/** How many generations of children are looked through for a person without a birth year. */
export const MAX_GENERATIONS = 6;

/** The answers of the form that change who the new person is related to. */
export interface LifetimeContext {
  /** Child: the other parent chosen (null or absent: none known). */
  other?: OtherParent | null;
  /** Spouse: the single-parent family the spouse also becomes a parent in ('' or 'no': none). */
  joins?: string;
}

const lower = (a: number | null, b: number | null): number | null =>
  a === null ? b : b === null ? a : Math.min(a, b);

/**
 * The latest year a person of the tree can have been born: their own birth
 * year when it is known; otherwise the smallest of their death year, the
 * year of any of their marriages less 12, and the latest year of any of
 * their children less 12 (and so on down, at most MAX_GENERATIONS
 * generations, each generation 12 years more). null: nothing is known.
 *
 * The children are looked through generation by generation, each person
 * once, so that a damaged tree whose links run round in a loop cannot keep
 * it going; somebody reached by two lines of descent counts by the shorter,
 * which gives the later (more cautious) year.
 */
export function latestBirth(index: TreeIndex, personId: string): number | null {
  const start = index.persons.get(personId);
  if (start === undefined) return null;
  const seen = new Set<string>([personId]);
  let generation: Person[] = [start];
  let latest: number | null = null;
  for (let depth = 0; depth <= MAX_GENERATIONS && generation.length > 0; depth++) {
    const gap = depth * MIN_PARENT_AGE;
    const next: Person[] = [];
    for (const person of generation) {
      if (person.birthYear !== null) {
        latest = lower(latest, person.birthYear - gap);
        continue;
      }
      if (person.deathYear !== null) latest = lower(latest, person.deathYear - gap);
      for (const familyId of person.fams) {
        const family = index.families.get(familyId);
        if (family === undefined) continue;
        if (family.marrYear !== null) {
          latest = lower(latest, family.marrYear - MIN_PARENT_AGE - gap);
        }
        for (const childId of family.children) {
          const child = index.persons.get(childId);
          if (child === undefined || seen.has(childId)) continue;
          seen.add(childId);
          next.push(child);
        }
      }
    }
    generation = next;
  }
  return latest;
}

/** The latest birth of a child of these parents (null: none of them tells anything). */
function childOf(index: TreeIndex, parents: readonly Person[]): number | null {
  let latest: number | null = null;
  for (const parent of parents) {
    const born = latestBirth(index, parent.id);
    if (born !== null) latest = lower(latest, born + MAX_PARENT_AGE);
    if (parent.deathYear !== null) latest = lower(latest, parent.deathYear + 1);
  }
  return latest;
}

/** The other parent the form has chosen for a new child of `personId`, when one is known. */
function otherParent(index: TreeIndex, personId: string, other: OtherParent | null | undefined) {
  if (!other || other.kind === 'unknown') return undefined;
  if (other.kind === 'person') return index.persons.get(other.personId);
  const partners = index.families.get(other.familyId)?.partners ?? [];
  const id = partners.find((partner) => partner !== null && partner !== personId);
  return id ? index.persons.get(id) : undefined;
}

/**
 * The latest year a new relative of `personId` can have been born, from
 * what the tree knows; null when it tells nothing.
 *
 *   father, mother  12 years before the person and before each other child
 *                   of the family the parent joins;
 *   child           70 years after each known parent's latest birth, and
 *                   at most a year after a parent's death;
 *   spouse          40 years after the person, and 12 years before each
 *                   child the spouse also becomes a parent of;
 *   sibling         40 years after the person, and as a child of the
 *                   person's parents when they are known.
 */
export function newRelativeLatestBirth(
  index: TreeIndex,
  personId: string,
  relation: Relation,
  context: LifetimeContext = {},
): number | null {
  const person = index.persons.get(personId);
  if (person === undefined) return null;
  const own = latestBirth(index, personId);
  switch (relation) {
    case 'father':
    case 'mother': {
      const children = shownParentFamily(index, personId)?.children ?? [];
      let latest = own === null ? null : own - MIN_PARENT_AGE;
      for (const childId of children) {
        if (childId === personId) continue;
        const born = latestBirth(index, childId);
        if (born !== null) latest = lower(latest, born - MIN_PARENT_AGE);
      }
      return latest;
    }
    case 'child': {
      const other = otherParent(index, personId, context.other);
      return childOf(index, other ? [person, other] : [person]);
    }
    case 'spouse': {
      let latest = own === null ? null : own + MAX_GAP;
      const joins = context.joins ?? '';
      const family = joins === '' || joins === 'no' ? undefined : index.families.get(joins);
      for (const childId of family?.children ?? []) {
        const born = latestBirth(index, childId);
        if (born !== null) latest = lower(latest, born - MIN_PARENT_AGE);
      }
      return latest;
    }
    case 'sibling': {
      const latest = own === null ? null : own + MAX_GAP;
      return lower(latest, childOf(index, parentsOf(index, personId)));
    }
  }
}

/** Born in `year` counts as deceased in `currentYear` (the server's rule: more than 110 years). */
export function bornTooLongAgo(year: number, currentYear: number): boolean {
  return currentYear - year > DECEASED_AFTER_YEARS;
}

/** Why the form starts at an answer: the tree's years, a birth year typed, or nothing known. */
export type LivingReason = 'tree' | 'typed' | 'none';

export interface LivingDefault {
  deceased: boolean;
  reason: LivingReason;
}

/**
 * The form's answer to "Életben van?" while the family has not given one:
 * a birth year typed decides; otherwise the latest birth the tree allows;
 * with neither, "Igen, él".
 */
export function livingDefault(
  latest: number | null,
  typedBirthYear: number | null,
  currentYear: number,
): LivingDefault {
  if (typedBirthYear !== null) {
    return { deceased: bornTooLongAgo(typedBirthYear, currentYear), reason: 'typed' };
  }
  if (latest !== null) return { deceased: bornTooLongAgo(latest, currentYear), reason: 'tree' };
  return { deceased: false, reason: 'none' };
}
