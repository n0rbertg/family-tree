// The sentences of "Rokon hozzáadása" and "Kapcsolatok módosítása" that
// put names together. Every name goes in as it is (no suffix is glued to
// it; the catalogue's sentences are written so) and set apart for the
// bidirectional algorithm (`isolate`).
import { format, t, type Lang } from '../i18n';
import type { Person, TreeIndex } from '../tree/model';
import { fullName, isolate } from '../tree/names';

/** A name for a sentence: the person's, or "Névtelen" for somebody without one. */
export function nameIn(person: Person, lang: Lang): string {
  return isolate(fullName(person, lang) || t(lang, 'tree.unknownName'));
}

/** "Kovács Dóra", "Kovács Dóra és Kovács Bence", "A, B és C" (English: "A, B and C"). */
export function listNames(people: readonly Person[], lang: Lang): string {
  return listWords(
    people.map((person) => nameIn(person, lang)),
    lang,
  );
}

/** "a", "a és b", "a, b és c" (English: "a, b and c"). */
export function listWords(words: readonly string[], lang: Lang): string {
  if (words.length <= 1) return words.join('');
  return `${words.slice(0, -1).join(', ')} ${t(lang, 'add.list.and')} ${words[words.length - 1]}`;
}

/**
 * What tells somebody apart from a namesake on a suggestion card: the
 * parents ("Szülei: Kovács János és Gyurkó Mária"), one parent, or else the
 * spouse; null when the tree knows none of them.
 */
export function aboutPerson(index: TreeIndex, person: Person, lang: Lang): string | null {
  const family = person.famc[0] === undefined ? undefined : index.families.get(person.famc[0]);
  const parents = (family?.partners ?? []).flatMap((id) => {
    const parent = id === null ? undefined : index.persons.get(id);
    return parent ? [nameIn(parent, lang)] : [];
  });
  const [a, b] = parents;
  if (a !== undefined && b !== undefined) return format(lang, 'search.parents', { a, b });
  if (a !== undefined) return format(lang, 'search.parent', { a });
  for (const familyId of person.fams) {
    const partner = index.families
      .get(familyId)
      ?.partners.find((id) => id !== null && id !== person.id);
    const found = partner ? index.persons.get(partner) : undefined;
    if (found) return format(lang, 'search.spouse', { name: nameIn(found, lang) });
  }
  return null;
}
