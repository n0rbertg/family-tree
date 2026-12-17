// "Már szerepel a családfán – ő az?" (so that nobody is added twice): while
// a new relative's name is typed, up to three people of the tree who could
// be the same person. Found in the page's own copy of the tree (docs/API.md:
// there is no duplicates route; names never travel in a request).
//
// - Accents and letter case do not count ("kovacs istvan" finds Kovács
//   István), and neither does the order of the names nor which box they were
//   typed into ("István Kovács", a surname typed as the given name).
// - Married names count ("Kovács Jánosné", "Kovácsné Hegedűs Ágnes"), a
//   little below a person's own name.
// - Every word typed must begin a word of the person's names; a whole word
//   counts more than its beginning.
// - A birth year that is typed weighs in: the same year first, a few years
//   off next, far off last.
// - The given name decides when the search starts: at least two letters of
//   it (the surname alone is filled in by the form and would list a whole
//   family).
// - Never the person the relative is added to, nor anybody who could not be
//   linked this way (relations.ts, `blockedFor`, `sexFits`).
import { fold } from '../search';
import type { Person, TreeIndex } from '../tree/model';
import { marriedName } from '../tree/relatives';
import { sexFits, type Relation } from './relations';

export const MAX_SUGGESTIONS = 3;
const MIN_GIVEN = 2;

export interface Typed {
  surname: string;
  given: string;
  /** The birth year typed, if it is one. */
  birthYear?: number | null;
}

export interface Suggestion {
  person: Person;
  score: number;
}

const words = (text: string): string[] =>
  fold(text)
    .split(/[\s\-–.,/()]+/u)
    .filter((word) => word !== '');

/** How well the typed words fit one set of name words: null when one of them fits none. */
function fit(typed: readonly string[], name: readonly string[]): number | null {
  let score = 0;
  const free = [...name];
  for (const word of typed) {
    // A whole word first, then a beginning; each word of the name is used once.
    let at = free.indexOf(word);
    let points = 3;
    if (at < 0) {
      at = free.findIndex((candidate) => candidate.startsWith(word));
      points = 1;
    }
    if (at < 0) return null;
    free.splice(at, 1);
    score += points;
  }
  return score;
}

function yearWeight(typed: number | null | undefined, born: number | null): number {
  if (typed === null || typed === undefined || born === null) return 0;
  const apart = Math.abs(typed - born);
  if (apart === 0) return 4;
  if (apart <= 2) return 2;
  if (apart <= 5) return 1;
  if (apart <= 15) return 0;
  return -4;
}

/**
 * Up to three people who could be the one being typed, the likeliest first;
 * [] until two letters of the given name are there.
 */
export function findDuplicates(
  index: TreeIndex,
  relation: Relation,
  typed: Typed,
  blocked: ReadonlySet<string>,
  dismissed: ReadonlySet<string> = new Set(),
): Suggestion[] {
  const given = words(typed.given);
  if (given.join('').length < MIN_GIVEN) return [];
  const all = [...words(typed.surname), ...given];
  const found: Suggestion[] = [];
  for (const person of index.persons.values()) {
    if (blocked.has(person.id) || dismissed.has(person.id) || !sexFits(relation, person)) continue;
    const own = person.names[0];
    const ownWords = [
      ...words(own?.surname ?? ''),
      ...words(own?.given ?? ''),
      ...words(own?.full ?? ''),
    ];
    let score = fit(all, ownWords);
    const married = marriedName(person);
    if (married !== null) {
      // "Kovács Jánosné": the stem of a married name ("jánosné" → "jános") counts as well.
      const marriedWords = words(married).flatMap((word) =>
        word.endsWith('ne') && word.length > 4 ? [word, word.slice(0, -2)] : [word],
      );
      const byMarriage = fit(all, marriedWords);
      if (byMarriage !== null && (score === null || byMarriage - 1 > score)) score = byMarriage - 1;
    }
    if (score === null) continue;
    found.push({ person, score: score + yearWeight(typed.birthYear, person.birthYear) });
  }
  found.sort((a, b) => b.score - a.score || order(a.person, b.person));
  return found.slice(0, MAX_SUGGESTIONS);
}

/** On a tie: the one with a known birth year, then the elder, then the order of the tree file. */
function order(a: Person, b: Person): number {
  return (a.birthYear ?? 99999) - (b.birthYear ?? 99999) || idNumber(a.id) - idNumber(b.id);
}

const idNumber = (id: string): number => Number(id.replace(/\D/g, '')) || 0;
