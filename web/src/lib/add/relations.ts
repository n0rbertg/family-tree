// "Rokon hozzáadása" as data (the relationship operations of internal/tree;
// docs/API.md, `POST /api/people/{id}/relatives`):
// which relations can be added to a person, what the form fills in for them,
// who the other parent of a new child can be, whether a new spouse can also
// be the parent of the person's children, and who could never be linked as
// an existing person. All of it is read from the page's copy of the tree, so
// that the form asks the right question before anything is sent; the server
// decides again and its refusals have words of their own (messages.ts).
import type { Family, Person, TreeIndex } from '../tree/model';

export type Relation = 'father' | 'mother' | 'spouse' | 'child' | 'sibling';

/** In the order the first step offers them. */
export const RELATIONS: readonly Relation[] = ['father', 'mother', 'spouse', 'child', 'sibling'];

export function isRelation(value: unknown): value is Relation {
  return typeof value === 'string' && (RELATIONS as readonly string[]).includes(value);
}

/** Why a relation is not offered, in words for the first step. */
export type Unavailable = 'parentsFull' | 'hasFather' | 'hasMother';

export interface Offer {
  relation: Relation;
  /** null: it can be added. */
  unavailable: Unavailable | null;
}

const people = (index: TreeIndex, ids: readonly (string | null)[]): Person[] =>
  ids.flatMap((id) => {
    const found = id === null ? undefined : index.persons.get(id);
    return found ? [found] : [];
  });

/** The parent family the tree shows for the person (famc[0]), if any. */
export function shownParentFamily(index: TreeIndex, personId: string): Family | undefined {
  const id = index.persons.get(personId)?.famc[0];
  return id === undefined ? undefined : index.families.get(id);
}

/** The recorded parents of the person's shown parent family. */
export function parentsOf(index: TreeIndex, personId: string): Person[] {
  return people(index, shownParentFamily(index, personId)?.partners ?? []);
}

/**
 * Which relations can be added (the API: a father or mother takes the free
 * place of the shown parent family; both places taken is `family-full`).
 * With one parent recorded, the other place is offered by that parent's
 * sex: beside a father, a mother; beside a parent whose sex is not known,
 * either. Spouse, child and sibling can always be added.
 */
export function offers(index: TreeIndex, personId: string): Offer[] {
  const family = shownParentFamily(index, personId);
  const known = people(index, family?.partners ?? []);
  let father: Unavailable | null = null;
  let mother: Unavailable | null = null;
  if (known.length >= 2) {
    father = mother = 'parentsFull';
  } else if (known.length === 1) {
    const sex = known[0]?.sex;
    if (sex === 'M') father = 'hasFather';
    if (sex === 'F') mother = 'hasMother';
  }
  return [
    { relation: 'father', unavailable: father },
    { relation: 'mother', unavailable: mother },
    { relation: 'spouse', unavailable: null },
    { relation: 'child', unavailable: null },
    { relation: 'sibling', unavailable: null },
  ];
}

export function canAdd(index: TreeIndex, personId: string, relation: Relation): boolean {
  return offers(index, personId).some((o) => o.relation === relation && o.unavailable === null);
}

const surnameOf = (person: Person | undefined): string => person?.names[0]?.surname?.trim() ?? '';

/** The father of the person's shown parent family: its male partner. */
function fatherOf(index: TreeIndex, personId: string): Person | undefined {
  return parentsOf(index, personId).find((parent) => parent.sex === 'M');
}

/**
 * The other parent a new child is given (see `childQuestion`): a partner of
 * one of the person's families, somebody else who is in the tree (their
 * family with the person is used or created: the API's `otherParent`), or
 * nobody known.
 */
export type OtherParent =
  { kind: 'family'; familyId: string } | { kind: 'person'; personId: string } | { kind: 'unknown' };

/**
 * The surname the form starts with (pre-filled for father, child and sibling
 * only, where it is most likely the same):
 *
 *   father   the person's own surname (in Hungarian families the child
 *            carries the father's);
 *   child    the father's surname: the person's when the person is a man;
 *            when the person is a woman, or of unknown sex, the chosen other
 *            parent's when that is a man, otherwise the person's own (a
 *            mother whose child's father is unknown);
 *   sibling  the surname of the shown father, or the person's own when no
 *            father is recorded;
 *   mother, spouse   nothing: their surname is usually another family's.
 */
export interface Prefill {
  surname: string;
  /** Whose surname it is (for "A vezetéknevet … nevéből írtuk be"); null when there is none. */
  from: Person | null;
}

export function prefilledSurname(
  index: TreeIndex,
  personId: string,
  relation: Relation,
  other: OtherParent | null = null,
): Prefill {
  const person = index.persons.get(personId);
  const of = (who: Person | undefined): Prefill =>
    who && surnameOf(who) !== ''
      ? { surname: surnameOf(who), from: who }
      : { surname: '', from: null };
  switch (relation) {
    case 'father':
      return of(person);
    case 'child': {
      if (person?.sex !== 'M' && other !== null && other.kind !== 'unknown') {
        const partner =
          other.kind === 'person'
            ? index.persons.get(other.personId)
            : people(index, index.families.get(other.familyId)?.partners ?? []).find(
                (p) => p.id !== personId,
              );
        if (partner?.sex === 'M' && surnameOf(partner) !== '') return of(partner);
      }
      return of(person);
    }
    case 'sibling': {
      const father = fatherOf(index, personId);
      return father && surnameOf(father) !== '' ? of(father) : of(person);
    }
    default:
      return { surname: '', from: null };
  }
}

/** The sex the form starts with: a father is a man and a mother a woman; the others are chosen. */
export function presetSex(relation: Relation): 'M' | 'F' | 'U' {
  return relation === 'father' ? 'M' : relation === 'mother' ? 'F' : 'U';
}

/** One answer to "Ki a másik szülő?". */
export interface ChildChoice {
  value: OtherParent;
  /** The other parent; null for "nem tudjuk / nincs a családfán". */
  partner: Person | null;
}

/** What the form asks about the other parent of a new child. */
export interface ChildQuestion {
  /**
   * none     the person has no family: the child gets a family of the
   *          person alone; nothing to ask;
   * single   the person has one family: the child goes there, and the form
   *          says who the other parent is, with "(módosítás)";
   * choose   two or more: the form asks, and nothing is chosen until the
   *          family answers (the API's `choose-family`).
   */
  kind: 'none' | 'single' | 'choose';
  /** Every partner the person has a family with, then "nem tudjuk". */
  choices: ChildChoice[];
  /** What is chosen when nobody has answered yet; null for 'choose'. */
  preset: OtherParent | null;
}

/**
 * The answers to "Ki a másik szülő?" (docs/API.md, `child`): each family of
 * the person with a partner (`family`), and "nem tudjuk / nincs a
 * családfán" (`otherParentUnknown`: the person's own single-parent family,
 * which the server uses or creates).
 */
export function childQuestion(index: TreeIndex, personId: string): ChildQuestion {
  const person = index.persons.get(personId);
  const families = [...new Set(person?.fams ?? [])]
    .map((id) => index.families.get(id))
    .filter((family): family is Family => family !== undefined);
  const choices: ChildChoice[] = [];
  for (const family of families) {
    const partner = people(index, family.partners).find((p) => p.id !== personId);
    if (partner) choices.push({ value: { kind: 'family', familyId: family.id }, partner });
  }
  choices.push({ value: { kind: 'unknown' }, partner: null });
  if (families.length === 0) return { kind: 'none', choices, preset: { kind: 'unknown' } };
  if (families.length === 1) {
    const only = families[0] as Family;
    const partnered = choices.find(
      (choice) => choice.value.kind === 'family' && choice.value.familyId === only.id,
    );
    return { kind: 'single', choices, preset: partnered ? partnered.value : { kind: 'unknown' } };
  }
  return { kind: 'choose', choices, preset: null };
}

/** The draft's answer while somebody of the tree is being looked for ("Valaki más …"). */
export const PICK = 'pick';
const PERSON = 'person:';

/**
 * The other parent as one string, for a radio group and a draft: a family
 * id, 'person:<id>' for somebody else of the tree, or 'unknown'.
 */
export function otherParentKey(other: OtherParent | null): string {
  if (other === null) return '';
  if (other.kind === 'unknown') return 'unknown';
  return other.kind === 'person' ? `${PERSON}${other.personId}` : other.familyId;
}

/** The answer a key stands for; null when it is no answer (yet), or no longer fits the tree. */
export function otherParentFromKey(
  question: ChildQuestion,
  key: string,
  index?: TreeIndex,
): OtherParent | null {
  if (key.startsWith(PERSON)) {
    const personId = key.slice(PERSON.length);
    return index?.persons.has(personId) ? { kind: 'person', personId } : null;
  }
  return question.choices.find((choice) => otherParentKey(choice.value) === key)?.value ?? null;
}

/** The person chosen as the other parent from the tree, if one is. */
export function pickedParent(index: TreeIndex, key: string): Person | null {
  return key.startsWith(PERSON) ? (index.persons.get(key.slice(PERSON.length)) ?? null) : null;
}

/** A family in which the person is the only parent: "Ő X és Y szülője is?". */
export interface SingleParentFamily {
  familyId: string;
  children: Person[];
}

/**
 * The families a new spouse could join as the other parent (docs/API.md,
 * `spouse`: `family` when the answer is yes): those in which the person is
 * the only partner and that have children. A childless one is reused by the
 * server without asking.
 */
export function singleParentFamilies(index: TreeIndex, personId: string): SingleParentFamily[] {
  const person = index.persons.get(personId);
  const result: SingleParentFamily[] = [];
  for (const id of new Set(person?.fams ?? [])) {
    const family = index.families.get(id);
    if (!family) continue;
    const partners = family.partners.filter((p) => p !== null);
    if (partners.length !== 1 || partners[0] !== personId) continue;
    const children = people(index, family.children);
    if (children.length > 0) result.push({ familyId: id, children });
  }
  return result;
}

/** Everybody above a set of people (their parents, their parents' parents …), the people included. */
export function ancestorsOf(index: TreeIndex, start: readonly string[]): Set<string> {
  const seen = new Set<string>();
  const queue = [...start];
  while (queue.length > 0) {
    const id = queue.pop() as string;
    if (seen.has(id)) continue;
    seen.add(id);
    for (const familyId of index.persons.get(id)?.famc ?? []) {
      for (const parent of index.families.get(familyId)?.partners ?? []) {
        if (parent !== null && !seen.has(parent)) queue.push(parent);
      }
    }
  }
  return seen;
}

/** Everybody below a set of people (children, grandchildren …), the people included. */
export function descendantsOf(index: TreeIndex, start: readonly string[]): Set<string> {
  const seen = new Set<string>();
  const queue = [...start];
  while (queue.length > 0) {
    const id = queue.pop() as string;
    if (seen.has(id)) continue;
    seen.add(id);
    for (const familyId of index.persons.get(id)?.fams ?? []) {
      for (const child of index.families.get(familyId)?.children ?? []) {
        if (!seen.has(child)) queue.push(child);
      }
    }
  }
  return seen;
}

/** The choices of the form that decide who can be linked. */
export interface LinkContext {
  /** Child: the other parent chosen. */
  other?: OtherParent | null;
  /** Spouse: the single-parent family the spouse joins ("yes"), or null. */
  spouseFamily?: string | null;
}

/**
 * Whether an existing person could be linked as this relative without the
 * server refusing it: never the person themselves, nobody already related
 * this way, nobody who would become their own ancestor (`cycle`), never two
 * people who both have parents as siblings (`both-have-parents`), and a
 * father or mother of the matching sex. A spouse is never an ancestor or a
 * descendant of the person. `blocked` is worked out once per form
 * (`blockedFor`), `linkable` then per person.
 */
export function blockedFor(
  index: TreeIndex,
  personId: string,
  relation: Relation,
  context: LinkContext = {},
): Set<string> {
  const person = index.persons.get(personId);
  const blocked = new Set<string>([personId]);
  if (!person) return blocked;
  const add = (ids: Iterable<string>): void => {
    for (const id of ids) blocked.add(id);
  };
  switch (relation) {
    case 'father':
    case 'mother': {
      const family = shownParentFamily(index, personId);
      // The new parent becomes the parent of every child of that family.
      add(descendantsOf(index, family ? family.children : [personId]));
      for (const partner of family?.partners ?? []) if (partner !== null) blocked.add(partner);
      break;
    }
    case 'spouse': {
      add(ancestorsOf(index, [personId]));
      add(descendantsOf(index, [personId]));
      for (const familyId of person.fams) {
        for (const partner of index.families.get(familyId)?.partners ?? []) {
          if (partner !== null) blocked.add(partner);
        }
      }
      const joined = context.spouseFamily ? index.families.get(context.spouseFamily) : undefined;
      if (joined) add(descendantsOf(index, joined.children));
      break;
    }
    case 'child': {
      const parents = [personId];
      const other = context.other;
      if (other?.kind === 'family') {
        for (const partner of index.families.get(other.familyId)?.partners ?? []) {
          if (partner !== null) parents.push(partner);
        }
      }
      if (other?.kind === 'person') parents.push(other.personId);
      add(ancestorsOf(index, parents));
      for (const familyId of person.fams) add(index.families.get(familyId)?.children ?? []);
      break;
    }
    case 'sibling': {
      for (const familyId of person.famc) add(index.families.get(familyId)?.children ?? []);
      const family = shownParentFamily(index, personId);
      if (family) {
        // Whoever has parents of their own cannot join this family as well.
        for (const other of index.persons.values())
          if (other.famc.length > 0) blocked.add(other.id);
        add(
          ancestorsOf(
            index,
            family.partners.filter((p): p is string => p !== null),
          ),
        );
      } else {
        // The person joins the sibling's family: not one of their own descendants'.
        const below = descendantsOf(index, [personId]);
        for (const other of index.persons.values()) {
          const theirs =
            other.famc[0] === undefined ? undefined : index.families.get(other.famc[0]);
          if (theirs?.partners.some((p) => p !== null && below.has(p))) blocked.add(other.id);
        }
      }
      break;
    }
  }
  return blocked;
}

/** A father is not a woman, a mother not a man; a person of unknown sex may be either. */
export function sexFits(relation: Relation, person: Person): boolean {
  if (relation === 'father') return person.sex !== 'F';
  if (relation === 'mother') return person.sex !== 'M';
  return true;
}
