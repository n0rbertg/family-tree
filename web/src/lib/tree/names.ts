// What a card says about a person: the name on two lines in the order of the
// interface language, the years, the initials for the avatar.

import type { Lang } from '../i18n';
import type { Person } from './model';

/**
 * The primary name on two lines: surname first in Hungarian ("Kovács" /
 * "János"), given name first in English. A name that is one free text, or
 * that has only one part, is a single line; no name at all gives none.
 */
export function nameLines(person: Person, lang: Lang): string[] {
  const name = person.names[0];
  if (!name) return [];
  const lines = nameParts(name.given ?? '', name.surname ?? '', lang);
  if (lines.length > 0) return lines;
  const full = name.full?.trim() ?? '';
  return full === '' ? [] : [full];
}

/** Given name and surname in the order of the interface language, the empty ones left out. */
export function nameParts(given: string, surname: string, lang: Lang): string[] {
  const parts = lang === 'hu' ? [surname.trim(), given.trim()] : [given.trim(), surname.trim()];
  return parts.filter((part) => part !== '');
}

/** The name on one line, e.g. for the accessible name of a card. */
export function fullName(person: Person, lang: Lang): string {
  return nameLines(person, lang).join(' ');
}

/** Up to two letters for the avatar of a person without a photo. */
export function initials(person: Person, lang: Lang): string {
  return nameLines(person, lang)
    .slice(0, 2)
    .map((line) => {
      const first = Array.from(line)[0] ?? '';
      return first.toLocaleUpperCase(lang);
    })
    .join('');
}

/** A hair space: keeps the dagger off the dash, whose digits sit tight in the names' font. */
export const HAIR_SPACE = '\u200a';

/**
 * The years of a person: "1946", "1946– †2019" (a hair space between the
 * dash and the dagger), "†2019", or just "†" for somebody who has died at an
 * unknown time. Empty when nothing is known about a living person. The
 * dagger stands against the year it marks, here and on the person page
 * ("†1999. március 3."). The cross, not a faded card, is what marks the
 * dead: a faded card would be harder to read, and contrast stays at 7:1.
 */
export function yearsText(person: Person): string {
  const born = person.birthYear === null ? '' : String(person.birthYear);
  const dead = person.deceased || person.deathYear !== null;
  if (!dead) return born;
  const died = `†${person.deathYear === null ? '' : person.deathYear}`;
  return born === '' ? died : `${born}–${HAIR_SPACE}${died}`;
}

/**
 * The years as a screen reader should hear them: the dagger, which is read
 * as "dagger" or "kereszt" or skipped, becomes the word ("1912– elhunyt
 * 1987"), as on the tree's cards: `word` is the catalogue's `tree.deceased`
 * (this file stays free of the catalogue, for the tools that run in Node).
 * Shown on screen is `yearsText`.
 */
export function spokenYears(person: Person, word: string): string {
  const years = yearsText(person);
  if (!years.includes('†')) return years;
  return years
    .replace(HAIR_SPACE, ' ')
    .replace(/†(\d*)/u, (_whole, year: string) => (year === '' ? word : `${word} ${year}`));
}

/**
 * The explicit direction controls (U+202A–U+202E embeddings and overrides,
 * U+2066–U+2069 isolates). A file made by another program may carry them in
 * a name; a name never needs them (the letters of a right-to-left script
 * show the right way without them), and in a sentence they would turn round
 * the words after the name.
 */
export const DIRECTION_CONTROLS = /[\u202a-\u202e\u2066-\u2069]/gu;

/**
 * A name put into a sentence ("Szülei: {a} és {b}"), set apart for the
 * Unicode bidirectional algorithm (FIRST STRONG ISOLATE … POP DIRECTIONAL
 * ISOLATE): a name in a right-to-left script cannot turn the words around it.
 * Direction controls inside the name are dropped first: a POP DIRECTIONAL
 * ISOLATE of its own would end the isolation early, and an override after
 * it would reverse the rest of the sentence.
 */
export function isolate(name: string): string {
  return `\u2068${name.replace(DIRECTION_CONTROLS, '')}\u2069`;
}
