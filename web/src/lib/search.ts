// Finding people in the tree the page holds (docs/API.md: there is no
// search route; names never travel in a request), and the A–Z list of
// everybody.
//
// - "kovacs" finds "Kovács": accents and letter case do not count.
// - Every word typed must begin a word of one of the person's names, in any
//   order: "istvan kovacs" and "kovacs istvan" find Kovács István, "kov ist"
//   too. Married names count ("Kovács Istvánné", "Kovácsné Hegedűs Ágnes"),
//   but those whose own name matches come first: "kovacs" lists the
//   Kovácses before Csizmadia Erzsébet, "Kovács Istvánné".
// - The list is in Hungarian alphabetical order whatever the language of the
//   page (surname, then given name; Cs after C, Sz after S, Ö after O), and
//   it is cut into the letters a Hungarian reader looks for: Cs, Dz, Dzs, Gy,
//   Ly, Ny, Sz, Ty and Zs are letters of their own; Á goes with A, Ő with Ö
//   and so on, as in a Hungarian dictionary. A bracket or quotation mark at
//   the start does not count ("(Ismeretlen)" is under I); a name that starts
//   with no letter of the alphabet (a digit, another script) is under
//   "Egyéb", and the people without any name come last, under "Név nélkül".
import { hyphenateName } from './hyphenate';
import { format, t, type Lang } from './i18n';
import type { Person, TreeIndex } from './tree/model';
import { fullName, initials, isolate, spokenYears, yearsText } from './tree/names';
import { marriedName } from './tree/relatives';

/** Lower case, without accents: what is compared. */
export function fold(text: string): string {
  return text
    .normalize('NFD')
    .replace(/\p{M}+/gu, '')
    .toLowerCase()
    .replace(/\s+/g, ' ')
    .trim();
}

/** The words of a folded text; a hyphen or a full stop parts words too ("szentgyorgyvolgyi-nagy"). */
function words(folded: string): string[] {
  return folded.split(/[\s\-–.,/()]+/u).filter((word) => word !== '');
}

/** The letters of the Hungarian alphabet as an index has them, in their order. */
export const LETTERS = [
  'A',
  'B',
  'C',
  'Cs',
  'D',
  'Dz',
  'Dzs',
  'E',
  'F',
  'G',
  'Gy',
  'H',
  'I',
  'J',
  'K',
  'L',
  'Ly',
  'M',
  'N',
  'Ny',
  'O',
  'Ö',
  'P',
  'Q',
  'R',
  'S',
  'Sz',
  'T',
  'Ty',
  'U',
  'Ü',
  'V',
  'W',
  'X',
  'Y',
  'Z',
  'Zs',
] as const;

/** A name that starts with none of the letters (a digit, another script). */
export const OTHER = '#';
/** People without any name. */
export const NAMELESS = '∅';

/** Vowels whose long form is the same letter of the index (a Hungarian dictionary's "O, Ó"). */
const LONG: Readonly<Record<string, string>> = {
  A: 'Á',
  E: 'É',
  I: 'Í',
  O: 'Ó',
  Ö: 'Ő',
  U: 'Ú',
  Ü: 'Ű',
};
const SHORT: Readonly<Record<string, string>> = Object.fromEntries(
  Object.entries(LONG).map(([short, long]) => [long, short]),
);
const MULTI = ['DZS', 'CS', 'DZ', 'GY', 'LY', 'NY', 'SZ', 'TY', 'ZS'];

/** The heading of a letter in the list: "A, Á", "Cs", "Ö, Ő". */
export function letterHeading(letter: string): string {
  const long = LONG[letter];
  return long ? `${letter}, ${long}` : letter;
}

/** The letter of the index a name is listed under ("Csizmadia" → "Cs", "Ödön" → "Ö", "Ábel" → "A"). */
export function indexLetter(name: string): string {
  // Brackets, quotation marks, dashes… before the first letter or digit do not count.
  const upper = name
    .normalize('NFC')
    .replace(/^[^\p{L}\p{N}]+/u, '')
    .toLocaleUpperCase('hu');
  if (upper === '') return OTHER;
  for (const multi of MULTI) {
    if (upper.startsWith(multi)) return multi[0] + multi.slice(1).toLowerCase();
  }
  const first = Array.from(upper)[0] ?? '';
  if (SHORT[first]) return SHORT[first];
  if (LONG[first] || first === 'Ö' || first === 'Ü') return first;
  // A letter of another language (Ç, Ñ, Ł…) goes with its base letter.
  const base = first.normalize('NFD').replace(/\p{M}+/gu, '');
  return /^[A-Z]$/.test(base) ? base : OTHER;
}

const collator = new Intl.Collator('hu', { sensitivity: 'variant', numeric: true });

/** What the list and the search know about one person. */
export interface Entry {
  person: Person;
  /** The name in Hungarian order, as it is sorted; '' for nobody's name. */
  sortName: string;
  /** The letter of the index. */
  letter: string;
  /** Where the letter stands in the index: the list is sorted by this first. */
  rank: number;
  /** The folded words of all the person's names. */
  words: string[];
  /** The folded words of the person's own names (all but married names). */
  own: string[];
}

/** Everybody of a tree in Hungarian order, worked out once per copy of the tree. */
export interface PeopleList {
  entries: Entry[];
  /** How many people share each folded name: more than one are namesakes. */
  namesakes: ReadonlyMap<string, number>;
}

function surnameFirst(person: Person): [string, string] {
  const name = person.names[0];
  const surname = name?.surname?.trim() ?? '';
  const given = name?.given?.trim() ?? '';
  if (surname === '' && given === '') return [name?.full?.trim() ?? '', ''];
  return surname === '' ? [given, ''] : [surname, given];
}

const RANKS: ReadonlyMap<string, number> = new Map([
  ...LETTERS.map((letter, at): [string, number] => [letter, at]),
  [OTHER, LETTERS.length],
  [NAMELESS, LETTERS.length + 1],
]);

function compare(a: Entry, b: Entry): number {
  // By the letter of the index first, so that every letter is one stretch of
  // the list: "Egyéb" after Zs, nameless people last.
  if (a.rank !== b.rank) return a.rank - b.rank;
  // "Kovács István": the surname, a space, the given name. The space sorts
  // before every letter, so "Kis Anna" comes before "Kisfaludy Béla", as in a
  // phone book; one comparison of the whole name costs half of two.
  return (
    collator.compare(a.sortName, b.sortName) ||
    (a.person.birthYear ?? 9999) - (b.person.birthYear ?? 9999) ||
    collator.compare(a.person.id, b.person.id)
  );
}

const lists = new WeakMap<TreeIndex, PeopleList>();

/** Everybody in the tree, in Hungarian alphabetical order. */
export function peopleList(index: TreeIndex): PeopleList {
  const known = lists.get(index);
  if (known) return known;
  const namesakes = new Map<string, number>();
  const entries: Entry[] = [];
  for (const person of index.persons.values()) {
    const sortName = surnameFirst(person).join(' ').trim();
    const text = (own: boolean): string =>
      person.names
        .filter((name) => !own || name.type !== 'married')
        .flatMap((name) => [name.surname, name.given, name.full])
        .filter((part): part is string => part !== undefined && part.trim() !== '')
        .join(' ');
    const letter = sortName === '' ? NAMELESS : indexLetter(sortName);
    entries.push({
      person,
      sortName,
      letter,
      rank: RANKS.get(letter) ?? LETTERS.length,
      words: words(fold(text(false))),
      own: words(fold(text(true))),
    });
    if (sortName !== '') {
      const key = fold(sortName);
      namesakes.set(key, (namesakes.get(key) ?? 0) + 1);
    }
  }
  entries.sort(compare);
  const list = { entries, namesakes };
  lists.set(index, list);
  return list;
}

/**
 * The entries whose names begin a word with every word of the query; [] for
 * an empty query. Those found by their own name come first, those found only
 * through a married name after them, each part in the order of the list.
 */
export function searchEntries(list: PeopleList, query: string): Entry[] {
  const wanted = words(fold(query));
  if (wanted.length === 0) return [];
  const matches = (names: readonly string[]): boolean =>
    wanted.every((word) => names.some((name) => name.startsWith(word)));
  const first: Entry[] = [];
  const then: Entry[] = [];
  for (const entry of list.entries) {
    if (matches(entry.own)) first.push(entry);
    else if (matches(entry.words)) then.push(entry);
  }
  return first.concat(then);
}

/**
 * The people whose names match the query (see the top of this file), in
 * Hungarian alphabetical order and then by year of birth, whatever the
 * language of the page; those found only by a married name after the rest.
 * An empty query finds nobody.
 */
export function searchPeople(index: TreeIndex, query: string): Person[] {
  return searchEntries(peopleList(index), query).map((entry) => entry.person);
}

/** A list cut into its letters, in order. */
export interface Section {
  letter: string;
  entries: Entry[];
}

export function sections(entries: readonly Entry[]): Section[] {
  const result: Section[] = [];
  for (const entry of entries) {
    const last = result.at(-1);
    if (last && last.letter === entry.letter) last.entries.push(entry);
    else result.push({ letter: entry.letter, entries: [entry] });
  }
  return result;
}

/**
 * What tells a namesake apart, besides the years: the parents ("Szülei:
 * Kovács István és Nagy Mária"), or one parent, or else the spouse. Null for
 * somebody whose name nobody else in the tree has, and for a namesake of whom
 * the tree knows none of these.
 */
export function namesakeNote(
  index: TreeIndex,
  list: PeopleList,
  entry: Entry,
  lang: Lang,
): string | null {
  if (entry.sortName === '' || (list.namesakes.get(fold(entry.sortName)) ?? 0) < 2) return null;
  const person = entry.person;
  // Each name set apart in the sentence (isolate): a name in a right-to-left
  // script cannot turn "Szülei: … és …" round.
  const nameOf = (id: string | null): string | null => {
    const found = id === null ? undefined : index.persons.get(id);
    const name = found ? fullName(found, lang) : '';
    return name === '' ? null : isolate(name);
  };
  const family = person.famc[0] === undefined ? undefined : index.families.get(person.famc[0]);
  const parents = (family?.partners ?? [])
    .map(nameOf)
    .filter((name): name is string => name !== null);
  const [a, b] = parents;
  if (a !== undefined && b !== undefined) return format(lang, 'search.parents', { a, b });
  if (a !== undefined) return format(lang, 'search.parent', { a });
  for (const familyId of person.fams) {
    const partner = index.families
      .get(familyId)
      ?.partners.find((id) => id !== null && id !== person.id);
    const name = nameOf(partner ?? null);
    if (name !== null) return format(lang, 'search.spouse', { name });
  }
  return null;
}

/** What a row of the list says about a person, worked out once per person and language. */
export interface RowText {
  /** The name in the order of the language. */
  name: string;
  /**
   * The name as the list shows it, with soft hyphens at its syllables: the
   * word the list is sorted by comes first, so in English "Csizmadia,
   * Erzsébet" under "Cs" (the name is still spoken "Erzsébet Csizmadia").
   */
  shown: string;
  years: string;
  married: string | null;
  /** What tells a namesake apart (namesakeNote). */
  note: string | null;
  initials: string;
  /** Everything the row says, in one line without soft hyphens: its accessible name. */
  label: string;
}

/** "Csizmadia, Erzsébet": the surname first, as an English index has it; '' without a name. */
function listName(person: Person): string {
  const [first, second] = surnameFirst(person);
  return second === '' ? first : `${first}, ${second}`;
}

const rowTexts = new WeakMap<Entry, Partial<Record<Lang, RowText>>>();

export function rowText(index: TreeIndex, list: PeopleList, entry: Entry, lang: Lang): RowText {
  let known = rowTexts.get(entry);
  const cached = known?.[lang];
  if (cached) return cached;
  const person = entry.person;
  const name = fullName(person, lang) || t(lang, 'tree.unknownName');
  const listed = lang === 'hu' ? name : listName(person) || name;
  const years = yearsText(person);
  const married = marriedName(person);
  const note = namesakeNote(index, list, entry, lang);
  const marriedLine = married === null ? null : `${t(lang, 'person.marriedName')}: ${married}`;
  const text: RowText = {
    name,
    shown: hyphenateName(listed),
    years,
    married: marriedLine,
    note,
    initials: initials(person, lang),
    label: [name, spokenYears(person, t(lang, 'tree.deceased')), marriedLine, note]
      .filter((part) => part !== null && part !== '')
      .join(', '),
  };
  known ??= {};
  known[lang] = text;
  rowTexts.set(entry, known);
  return text;
}
