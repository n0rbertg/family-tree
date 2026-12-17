import { describe, expect, it } from 'vitest';
import { indexViewModel, type Person, type Sex } from '../tree/model';
import { findDuplicates, MAX_SUGGESTIONS } from './duplicates';

function person(
  id: string,
  sex: Sex,
  surname: string,
  given: string,
  birthYear: number | null,
  married?: string,
): Person {
  return {
    id,
    uid: id,
    names: [
      { type: 'birth', given, surname },
      ...(married ? [{ type: 'married', full: married }] : []),
    ],
    sex,
    birthYear,
    deathYear: null,
    deceased: false,
    photo: null,
    famc: [],
    fams: [],
  };
}

const tree = indexViewModel({
  rev: 1,
  persons: [
    person('I1', 'M', 'Kovács', 'István', 1912),
    person('I2', 'M', 'Kovács', 'István', 1934),
    person('I3', 'M', 'Kovács', 'István', 1972),
    person('I4', 'F', 'Szabó', 'Mária', 1940, 'Kovács Istvánné'),
    person('I5', 'F', 'Kovács', 'Ilona', 1943),
    person('I6', 'M', 'Nagy', 'István', 1950),
    person('I7', 'M', 'Szentgyörgyvölgyi-Nagy', 'Maximilián Benedek', 1931),
    person('I8', 'U', 'Kovács', 'István', null),
  ],
  families: [],
});
const none = new Set<string>();
const ids = (found: { person: Person }[]) => found.map((s) => s.person.id);

describe('"Már szerepel a családfán – ő az?"', () => {
  it('waits for two letters of the given name', () => {
    expect(findDuplicates(tree, 'spouse', { surname: 'Kovács', given: '' }, none)).toEqual([]);
    expect(findDuplicates(tree, 'spouse', { surname: 'Kovács', given: 'I' }, none)).toEqual([]);
    expect(findDuplicates(tree, 'spouse', { surname: 'Kovács', given: 'Is' }, none).length).toBe(
      MAX_SUGGESTIONS,
    );
  });

  it('does not mind accents, letter case or the order of the names', () => {
    const typed = findDuplicates(tree, 'spouse', { surname: 'kovacs', given: 'ISTVAN' }, none);
    expect(ids(typed).every((id) => ['I1', 'I2', 'I3', 'I8'].includes(id))).toBe(true);
    // The given name typed into the surname box, and the other way round.
    const swapped = findDuplicates(tree, 'spouse', { surname: 'István', given: 'Kovács' }, none);
    expect(ids(swapped)).toEqual(ids(typed));
    // A long double-barrelled name by the start of its words.
    expect(
      ids(findDuplicates(tree, 'spouse', { surname: 'szentgyorgyvolgyi', given: 'maxi' }, none)),
    ).toEqual(['I7']);
  });

  it('puts the person with the birth year typed first, then those born near it', () => {
    const near = findDuplicates(
      tree,
      'spouse',
      { surname: 'Kovács', given: 'István', birthYear: 1970 },
      none,
    );
    expect(ids(near)[0]).toBe('I3');
    const exact = findDuplicates(
      tree,
      'spouse',
      { surname: 'Kovács', given: 'István', birthYear: 1934 },
      none,
    );
    expect(ids(exact)[0]).toBe('I2');
    // Without a year: the known births, the eldest first.
    expect(
      ids(findDuplicates(tree, 'spouse', { surname: 'Kovács', given: 'István' }, none)),
    ).toEqual(['I1', 'I2', 'I3']);
  });

  it('weighs a whole word over its beginning', () => {
    const found = findDuplicates(tree, 'spouse', { surname: 'Kovács', given: 'Il' }, none);
    expect(ids(found)).toEqual(['I5']);
    // "Nagy" whole beats "Nagy" inside a double name.
    expect(ids(findDuplicates(tree, 'spouse', { surname: 'Nagy', given: 'István' }, none))[0]).toBe(
      'I6',
    );
  });

  it('finds married names, below the people whose own name it is', () => {
    const blocked = new Set(['I1', 'I2']);
    const found = findDuplicates(tree, 'spouse', { surname: 'Kovács', given: 'István' }, blocked);
    expect(ids(found)).toEqual(['I3', 'I8', 'I4']);
    expect(
      ids(findDuplicates(tree, 'spouse', { surname: 'Kovacs', given: 'Istvanne' }, none)),
    ).toEqual(['I4']);
  });

  it('never offers the blocked, the dismissed, or a woman as a father', () => {
    const found = findDuplicates(
      tree,
      'father',
      { surname: 'Kovács', given: 'Is' },
      new Set(['I1']),
      new Set(['I2']),
    );
    expect(ids(found)).toEqual(['I3', 'I8']);
    expect(
      ids(findDuplicates(tree, 'father', { surname: 'Kovács', given: 'Ilona' }, none)),
    ).toEqual([]);
    expect(
      ids(findDuplicates(tree, 'mother', { surname: 'Kovács', given: 'Ilona' }, none)),
    ).toEqual(['I5']);
  });
});
