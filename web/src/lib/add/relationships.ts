// "Kapcsolatok módosítása" as data: every relationship of a person as a row,
// who leaves which family when it is removed (docs/API.md, `POST
// /api/families/{id}/remove`: nobody is deleted), and the sentences that
// say exactly what that means before it is done.
import { format, t, type Lang } from '../i18n';
import type { Person, TreeIndex } from '../tree/model';
import { listNames, nameIn } from './words';

export type RowKind = 'parents' | 'spouse' | 'child' | 'sibling';

export interface RelationRow {
  /** Unique among the rows of a person. */
  key: string;
  kind: RowKind;
  familyId: string;
  /** Who leaves the family when the relationship is removed. */
  leaver: string;
  /** The relative of the row: the spouse, child or sibling; null for a row of parents. */
  relative: Person | null;
  /** The parents of the family (the person's own for 'parents', the relative's otherwise). */
  parents: Person[];
  /** Spouse: their children together, who stay with the person. */
  children: Person[];
}

const people = (index: TreeIndex, ids: readonly (string | null)[]): Person[] =>
  ids.flatMap((id) => {
    const found = id === null ? undefined : index.persons.get(id);
    return found ? [found] : [];
  });

/**
 * The person's relationships, in the order of the person page: parents
 * (one row per parent family: "is not their child"), spouses (the spouse
 * leaves the couple's family: "is not the spouse"; the children stay with
 * the person), children (the child leaves the family), brothers and sisters
 * of the same parents (the sibling leaves it).
 */
export function relationRows(index: TreeIndex, personId: string): RelationRow[] {
  const person = index.persons.get(personId);
  if (!person) return [];
  const rows: RelationRow[] = [];
  const seen = new Set<string>();
  const push = (row: Omit<RelationRow, 'key'>): void => {
    const key = `${row.kind}:${row.familyId}:${row.leaver}`;
    if (seen.has(key)) return;
    seen.add(key);
    rows.push({ key, ...row });
  };
  for (const familyId of person.famc) {
    const family = index.families.get(familyId);
    const parents = people(index, family?.partners ?? []);
    if (family && parents.length > 0) {
      push({ kind: 'parents', familyId, leaver: personId, relative: null, parents, children: [] });
    }
  }
  for (const familyId of person.fams) {
    const family = index.families.get(familyId);
    if (!family) continue;
    const partner = people(index, family.partners).find((p) => p.id !== personId);
    if (partner) {
      push({
        kind: 'spouse',
        familyId,
        leaver: partner.id,
        relative: partner,
        parents: [],
        children: people(index, family.children),
      });
    }
  }
  for (const familyId of person.fams) {
    const family = index.families.get(familyId);
    if (!family) continue;
    const parents = people(index, family.partners);
    for (const child of people(index, family.children)) {
      push({ kind: 'child', familyId, leaver: child.id, relative: child, parents, children: [] });
    }
  }
  for (const familyId of person.famc) {
    const family = index.families.get(familyId);
    if (!family) continue;
    const parents = people(index, family.partners);
    for (const sibling of people(index, family.children)) {
      if (sibling.id === personId) continue;
      push({
        kind: 'sibling',
        familyId,
        leaver: sibling.id,
        relative: sibling,
        parents,
        children: [],
      });
    }
  }
  return rows;
}

/** What removing a row means, in words; the last sentence says that nobody is deleted. */
export function removalSentences(row: RelationRow, person: Person, lang: Lang): string[] {
  const name = nameIn(person, lang);
  const sentences: string[] = [];
  switch (row.kind) {
    case 'parents':
      sentences.push(
        format(lang, 'rel.remove.parents', { name, parents: listNames(row.parents, lang) }),
      );
      break;
    case 'spouse':
      if (row.relative) {
        sentences.push(
          format(lang, 'rel.remove.spouse', { other: nameIn(row.relative, lang), name }),
        );
      }
      if (row.children.length > 0) {
        sentences.push(
          format(
            lang,
            row.children.length === 1
              ? 'rel.remove.spouseChildren.one'
              : 'rel.remove.spouseChildren',
            {
              children: listNames(row.children, lang),
              name,
            },
          ),
        );
      }
      break;
    case 'child':
      if (row.relative) {
        sentences.push(
          format(lang, 'rel.remove.parents', {
            name: nameIn(row.relative, lang),
            parents: listNames(row.parents, lang),
          }),
        );
      }
      break;
    case 'sibling':
      if (row.relative) {
        sentences.push(
          format(lang, 'rel.remove.sibling', { other: nameIn(row.relative, lang), name }),
        );
      }
      if (row.parents.length > 0) {
        sentences.push(
          format(lang, 'rel.remove.siblingParents', { parents: listNames(row.parents, lang) }),
        );
      }
      break;
  }
  sentences.push(t(lang, 'rel.remove.nobody'));
  return sentences;
}
