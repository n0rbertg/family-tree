// The view-model the server sends: the whole tree, refetched when `rev`
// changes. Ids are GEDCOM xrefs without
// the @ signs.

export type Sex = 'M' | 'F' | 'U';

export interface PersonName {
  /** `birth`, `married`, … */
  type: string;
  given?: string | undefined;
  surname?: string | undefined;
  /** A name that is one free text, e.g. the married name "Kovács Jánosné". */
  full?: string | undefined;
}

export interface Person {
  id: string;
  uid: string;
  /** names[0] is the primary name. */
  names: PersonName[];
  sex: Sex;
  birthYear: number | null;
  deathYear: number | null;
  deceased: boolean;
  /** Id of the main photo (64 hex digits) or null. */
  photo: string | null;
  /** Families in which the person is a child; famc[0] is the one displayed. */
  famc: string[];
  /** Families in which the person is a partner. */
  fams: string[];
  /**
   * The person has a note with more than white space (its text comes with
   * `GET /api/people/{id}`). Present only when true. The side panel keeps the
   * note's room from the first frame; no layout reads it.
   */
  hasNote?: true;
}

export interface Family {
  id: string;
  partners: [string | null, string | null];
  children: string[];
  marrYear: number | null;
}

export interface ViewModel {
  rev: number;
  persons: Person[];
  families: Family[];
}

/** The view-model with its people and families findable by id. */
export interface TreeIndex {
  rev: number;
  persons: ReadonlyMap<string, Person>;
  families: ReadonlyMap<string, Family>;
}

export function indexViewModel(model: ViewModel): TreeIndex {
  const persons = new Map<string, Person>();
  for (const person of model.persons) persons.set(person.id, person);
  const families = new Map<string, Family>();
  for (const family of model.families) families.set(family.id, family);
  return { rev: model.rev, persons, families };
}
