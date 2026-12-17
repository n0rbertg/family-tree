// Who is related to a person, from the view-model the page holds: what the
// side panel, the phone's sheet and the person page show as chips.

import type { Person, TreeIndex } from './model';

export interface Relatives {
  parents: Person[];
  partners: Person[];
  children: Person[];
  /** Everybody who shares a parent with the person, the eldest first. */
  siblings: Person[];
  /** Which parents are not recorded: what the dashed "+ add" chips offer. */
  missingParents: ('father' | 'mother')[];
}

function byBirth(a: Person, b: Person): number {
  return (a.birthYear ?? 9999) - (b.birthYear ?? 9999);
}

export function relativesOf(index: TreeIndex, personId: string): Relatives {
  const person = index.persons.get(personId);
  const result: Relatives = {
    parents: [],
    partners: [],
    children: [],
    siblings: [],
    missingParents: [],
  };
  if (!person) return result;
  const people = (ids: readonly (string | null)[]): Person[] =>
    ids.flatMap((id) => {
      const found = id === null ? undefined : index.persons.get(id);
      return found ? [found] : [];
    });

  const parentFamily =
    person.famc[0] === undefined ? undefined : index.families.get(person.famc[0]);
  result.parents = people(parentFamily?.partners ?? []);
  if (!parentFamily?.partners[0]) result.missingParents.push('father');
  if (!parentFamily?.partners[1]) result.missingParents.push('mother');

  const siblings = new Map<string, Person>();
  for (const sibling of people(parentFamily?.children ?? [])) siblings.set(sibling.id, sibling);
  for (const parent of result.parents) {
    for (const familyId of parent.fams) {
      for (const half of people(index.families.get(familyId)?.children ?? [])) {
        siblings.set(half.id, half);
      }
    }
  }
  siblings.delete(person.id);
  result.siblings = [...siblings.values()].sort(byBirth);

  const partners = new Map<string, Person>();
  const children = new Map<string, Person>();
  for (const familyId of person.fams) {
    const family = index.families.get(familyId);
    if (!family) continue;
    for (const partner of people(family.partners)) {
      if (partner.id !== person.id) partners.set(partner.id, partner);
    }
    for (const child of people(family.children)) children.set(child.id, child);
  }
  result.partners = [...partners.values()];
  result.children = [...children.values()].sort(byBirth);
  return result;
}

/** The married name, if one is recorded ("Kovács Jánosné"). */
export function marriedName(person: Person): string | null {
  return person.names.find((name) => name.type === 'married')?.full?.trim() || null;
}

/** How many close relatives a person has: parents, partners, children. */
function closeRelatives(index: TreeIndex, person: Person): number {
  let count = 0;
  for (const familyId of person.famc.slice(0, 1)) {
    const family = index.families.get(familyId);
    count += family ? family.partners.filter((id) => id !== null).length : 0;
  }
  for (const familyId of person.fams) {
    const family = index.families.get(familyId);
    if (!family) continue;
    count += family.partners.filter((id) => id !== null && id !== person.id).length;
    count += family.children.length;
  }
  return count;
}

/**
 * Who Kezdőlap centres on: the person the account is, while that person is
 * in the tree. An account that is not linked to anybody (or whose person
 * was deleted) gets the person with the most close relatives (parents,
 * partners, children), the first of them in the order of the tree file on a
 * tie: the middle of the family, where most of it is in view at once.
 * Null for an empty tree.
 */
export function startPerson(index: TreeIndex, linked: string | null): string | null {
  if (linked !== null && index.persons.has(linked)) return linked;
  let best: Person | null = null;
  let bestCount = -1;
  for (const person of index.persons.values()) {
    const count = closeRelatives(index, person);
    if (count > bestCount) {
      best = person;
      bestCount = count;
    }
  }
  return best?.id ?? null;
}
