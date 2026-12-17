// "Kovács Zoltán gyermekei között már szerepel Kovács Bendegúz": a second
// line of defence against adding the same relative twice, which does not
// depend on the server remembering a request id (docs/API.md: it keeps the
// latest 4,096, and none across an import or a restore).
//
// The "Már szerepel a családfán – ő az?" cards (duplicates.ts) leave out
// everybody who is already the person's relative in that relation: they
// cannot be linked a second time. Exactly those are the ones that a change
// sent twice (an answer lost, a reload, a new sign-in) would duplicate. So
// whenever the person already has a relative in the same relation whose name
// is the name typed, the form says so and asks before it adds a new one.
//
// The same name: every word of the surname and the given name, accents and
// letter case aside, in either order ("Bendegúz Kovács" typed with the boxes
// the other way round). A name written as one free text counts as well.
import { fold } from '../search';
import type { Person, TreeIndex } from '../tree/model';
import type { Relation } from './relations';

const words = (text: string | undefined): string[] =>
  fold(text ?? '')
    .split(/[\s\-–.,/()]+/u)
    .filter((word) => word !== '');

const same = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((word, i) => word === b[i]);

/** The person's relatives in `relation`, as the tree has them now. */
export function relativesIn(index: TreeIndex, personId: string, relation: Relation): Person[] {
  const person = index.persons.get(personId);
  if (!person) return [];
  const ids = new Set<string>();
  const families = (list: readonly string[]) =>
    list.flatMap((id) => {
      const family = index.families.get(id);
      return family ? [family] : [];
    });
  switch (relation) {
    case 'father':
    case 'mother':
      for (const family of families(person.famc)) {
        for (const partner of family.partners) if (partner !== null) ids.add(partner);
      }
      break;
    case 'spouse':
      for (const family of families(person.fams)) {
        for (const partner of family.partners) if (partner !== null) ids.add(partner);
      }
      break;
    case 'child':
      for (const family of families(person.fams))
        for (const child of family.children) ids.add(child);
      break;
    case 'sibling':
      for (const family of families(person.famc))
        for (const child of family.children) ids.add(child);
      break;
  }
  ids.delete(personId);
  return [...ids].flatMap((id) => {
    const found = index.persons.get(id);
    if (!found) return [];
    // A father is not a mother: a parent of the other sex has another name anyway.
    if (relation === 'father' && found.sex === 'F') return [];
    if (relation === 'mother' && found.sex === 'M') return [];
    return [found];
  });
}

/** Whether `person` bears the name typed (`surname`, `given`), in either order. */
export function bearsName(person: Person, surname: string, given: string): boolean {
  const typed = [...words(surname), ...words(given)];
  if (typed.length === 0) return false;
  const swapped = [...words(given), ...words(surname)];
  return person.names.some((name) => {
    const forms = [
      [...words(name.surname), ...words(name.given)],
      [...words(name.given), ...words(name.surname)],
      words(name.full),
    ];
    return forms.some((form) => form.length > 0 && (same(form, typed) || same(form, swapped)));
  });
}

/**
 * The person's relatives in `relation` whose name is the name typed: a new
 * one of the same name may be the one already there.
 */
export function sameNameRelatives(
  index: TreeIndex,
  personId: string,
  relation: Relation,
  typed: { surname: string; given: string },
): Person[] {
  return relativesIn(index, personId, relation).filter((relative) =>
    bearsName(relative, typed.surname, typed.given),
  );
}
