// From the API's view-model (`GET /api/tree`, docs/API.md) to the model the
// layout engine and the screens read (model.ts). The two have the same shape
// today; this is the one place that would change if they parted ways, and
// the one place that refuses to pass on what does not fit: an answer is
// checked field by field, a malformed entry is left out (and counted) rather
// than allowed to break the drawing of the whole tree, and references to
// people or families that are not there are dropped.

import {
  indexViewModel,
  type Family,
  type Person,
  type PersonName,
  type Sex,
  type TreeIndex,
  type ViewModel,
} from './model';

export interface Adapted {
  index: TreeIndex;
  /** Entries that were left out or repaired, for the console and the tests. */
  dropped: number;
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const text = (value: unknown): string | undefined =>
  typeof value === 'string' ? value : undefined;

const year = (value: unknown): number | null =>
  typeof value === 'number' && Number.isInteger(value) ? value : null;

const ids = (value: unknown): string[] =>
  Array.isArray(value)
    ? value.filter((id): id is string => typeof id === 'string' && id !== '')
    : [];

/**
 * The explicit direction controls (U+202A–U+202E embeddings and overrides,
 * U+2066–U+2069 isolates). An imported GEDCOM file may carry them; in a name
 * they would turn round the text after it wherever the name is put into a
 * sentence ("Szülei: {a} és {b}"), and a name never needs them: the letters
 * of a right-to-left script still show the right way without them.
 */
const DIRECTION_CONTROLS = /[\u202a-\u202e\u2066-\u2069]/gu;

const namePart = (value: unknown): string | undefined =>
  text(value)?.replace(DIRECTION_CONTROLS, '');

function readName(value: unknown): PersonName | null {
  if (!isObject(value)) return null;
  const name: PersonName = { type: text(value.type) ?? 'birth' };
  const given = namePart(value.given);
  const surname = namePart(value.surname);
  const full = namePart(value.full);
  if (given !== undefined) name.given = given;
  if (surname !== undefined) name.surname = surname;
  if (full !== undefined) name.full = full;
  return name;
}

function readPerson(value: unknown): Person | null {
  if (!isObject(value)) return null;
  const id = text(value.id);
  if (id === undefined || id === '') return null;
  const sex: Sex = value.sex === 'M' || value.sex === 'F' ? value.sex : 'U';
  const names = Array.isArray(value.names)
    ? value.names.map(readName).filter((name): name is PersonName => name !== null)
    : [];
  const deathYear = year(value.deathYear);
  const photo = text(value.photo);
  return {
    id,
    uid: text(value.uid) ?? '',
    names,
    sex,
    birthYear: year(value.birthYear),
    deathYear,
    deceased: value.deceased === true || deathYear !== null,
    photo: photo !== undefined && /^[0-9a-f]{64}$/.test(photo) ? photo : null,
    famc: ids(value.famc),
    fams: ids(value.fams),
    ...(value.hasNote === true ? { hasNote: true as const } : {}),
  };
}

function readFamily(value: unknown): Family | null {
  if (!isObject(value)) return null;
  const id = text(value.id);
  if (id === undefined || id === '') return null;
  const partners = Array.isArray(value.partners) ? value.partners : [];
  const slot = (i: number): string | null => {
    const partner = partners[i];
    return typeof partner === 'string' && partner !== '' ? partner : null;
  };
  return {
    id,
    partners: [slot(0), slot(1)],
    children: ids(value.children),
    marrYear: year(value.marrYear),
  };
}

/**
 * Reads an answer of `GET /api/tree`. Throws only when the answer is not a
 * tree at all (no `rev`, no lists); anything smaller is repaired.
 */
export function adaptViewModel(raw: unknown): Adapted {
  if (!isObject(raw) || !Array.isArray(raw.persons) || !Array.isArray(raw.families)) {
    throw new TypeError('not a tree');
  }
  const rev = typeof raw.rev === 'number' && Number.isInteger(raw.rev) ? raw.rev : 0;
  let dropped = 0;
  const persons = new Map<string, Person>();
  for (const entry of raw.persons) {
    const person = readPerson(entry);
    if (person === null || persons.has(person.id)) dropped++;
    else persons.set(person.id, person);
  }
  const families = new Map<string, Family>();
  for (const entry of raw.families) {
    const family = readFamily(entry);
    if (family === null || families.has(family.id)) dropped++;
    else families.set(family.id, family);
  }
  // References both ways must lead somewhere.
  for (const family of families.values()) {
    const partners = family.partners.map((id) => (id !== null && persons.has(id) ? id : null));
    const children = family.children.filter((id) => persons.has(id));
    if (partners[0] !== family.partners[0] || partners[1] !== family.partners[1]) dropped++;
    if (children.length !== family.children.length) dropped++;
    family.partners = [partners[0] ?? null, partners[1] ?? null];
    family.children = children;
  }
  for (const person of persons.values()) {
    const famc = person.famc.filter((id) => families.has(id));
    const fams = person.fams.filter((id) => families.has(id));
    if (famc.length !== person.famc.length || fams.length !== person.fams.length) dropped++;
    person.famc = famc;
    person.fams = fams;
  }
  const model: ViewModel = {
    rev,
    persons: [...persons.values()],
    families: [...families.values()],
  };
  return { index: indexViewModel(model), dropped };
}

/** What a change of the tree touched (docs/API.md, "Change", `changed`). */
export interface ChangedEntries {
  persons: readonly unknown[];
  families: readonly unknown[];
  deletedPersons: readonly string[];
  deletedFamilies: readonly string[];
}

/**
 * The copy of the tree with a change's records put in: every person and
 * family in `changed` replaces the one of the same id (or is added at the
 * end), the deleted ones go, and the copy takes the revision `rev`. Read
 * like an answer of `GET /api/tree`, so that a reference to somebody who is
 * not there is dropped as it would be there.
 */
export function mergeChange(index: TreeIndex, changed: ChangedEntries, rev: number): Adapted {
  const persons = new Map<string, unknown>(index.persons);
  const families = new Map<string, unknown>(index.families);
  for (const id of changed.deletedPersons) persons.delete(id);
  for (const id of changed.deletedFamilies) families.delete(id);
  const put = (map: Map<string, unknown>, entries: readonly unknown[]): void => {
    for (const entry of entries) {
      const id = isObject(entry) ? text(entry.id) : undefined;
      if (id !== undefined && id !== '') map.set(id, entry);
    }
  };
  put(persons, changed.persons);
  put(families, changed.families);
  return adaptViewModel({ rev, persons: [...persons.values()], families: [...families.values()] });
}
