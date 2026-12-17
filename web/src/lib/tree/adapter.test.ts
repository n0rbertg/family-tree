import { describe, expect, it } from 'vitest';
import { adaptViewModel, mergeChange } from './adapter';
import { sampleTree } from './testing';

/** The invented family of testing.ts as the API would send it. */
function sampleAnswer() {
  const tree = sampleTree();
  return JSON.parse(
    JSON.stringify({
      rev: 7,
      persons: [...tree.persons.values()],
      families: [...tree.families.values()],
    }),
  ) as { rev: number; persons: unknown[]; families: unknown[] };
}

describe('the adapter from the API to the engine', () => {
  it('takes a whole tree as it is', () => {
    const raw = sampleAnswer();
    const { index, dropped } = adaptViewModel(raw);
    expect(dropped).toBe(0);
    expect(index.rev).toBe(7);
    expect(index.persons.size).toBe(raw.persons.length);
    expect(index.families.size).toBe(raw.families.length);
    expect(index.persons.get('P')).toEqual(sampleTree().persons.get('P'));
    expect(index.families.get('F3')).toEqual({
      id: 'F3',
      partners: ['P', null],
      children: ['C4'],
      marrYear: null,
    });
  });

  it('takes the direction controls out of names', () => {
    // An unterminated RIGHT-TO-LEFT OVERRIDE would turn round whatever
    // follows the name in a sentence ("Szülei: … és …").
    const { index } = adaptViewModel({
      rev: 1,
      persons: [
        {
          id: 'I1',
          names: [
            { type: 'birth', given: 'Ilo\u202ena', surname: '\u2067Fazekas\u2069' },
            { type: 'married', full: 'Fazekas Gáborné\u202d' },
          ],
          famc: [],
          fams: [],
        },
      ],
      families: [],
    });
    expect(index.persons.get('I1')?.names).toEqual([
      { type: 'birth', given: 'Ilona', surname: 'Fazekas' },
      { type: 'married', full: 'Fazekas Gáborné' },
    ]);
  });

  it('refuses an answer that is not a tree', () => {
    expect(() => adaptViewModel(null)).toThrow(TypeError);
    expect(() => adaptViewModel({ rev: 1, persons: {} })).toThrow(TypeError);
  });

  it('leaves out what does not fit and drops references to nobody', () => {
    const { index, dropped } = adaptViewModel({
      rev: 4,
      persons: [
        { id: 'I1', names: [{ given: 'Ábel', surname: 'Vadas' }], sex: 'X', fams: ['F1', 'F9'] },
        { id: 'I1', names: [] },
        { names: [] },
        'nonsense',
        { id: 'I2', names: 'Bea', photo: '../../etc/passwd', deathYear: 1990, famc: ['F1'] },
      ],
      families: [
        { id: 'F1', partners: ['I1', 'I7'], children: ['I2', 'I8'], marrYear: '1970' },
        { partners: [] },
      ],
    });
    expect(index.rev).toBe(4);
    expect([...index.persons.keys()]).toEqual(['I1', 'I2']);
    expect(index.persons.get('I1')).toMatchObject({ sex: 'U', fams: ['F1'], deceased: false });
    expect(index.persons.get('I2')).toMatchObject({
      names: [],
      photo: null,
      deceased: true,
      famc: ['F1'],
    });
    expect(index.families.get('F1')).toEqual({
      id: 'F1',
      partners: ['I1', null],
      children: ['I2'],
      marrYear: null,
    });
    // Three entries of people and one of a family left out; a partner, a
    // child and a family of I1 that are nowhere dropped.
    expect(dropped).toBe(7);
  });

  it('keeps who has a note (hasNote), only when it is true', () => {
    const person = (id: string, hasNote?: unknown) => ({
      id,
      names: [{ type: 'birth', given: 'Ilona', surname: 'Kerekes' }],
      famc: [],
      fams: [],
      ...(hasNote === undefined ? {} : { hasNote }),
    });
    const { index } = adaptViewModel({
      rev: 3,
      persons: [person('I1', true), person('I2'), person('I3', 'true'), person('I4', false)],
      families: [],
    });
    expect([...index.persons.values()].map((p) => p.hasNote)).toEqual([
      true,
      undefined,
      undefined,
      undefined,
    ]);
    expect('hasNote' in index.persons.get('I2')!).toBe(false);

    // A change's persons replace their own marks; the others keep theirs.
    const { index: next } = mergeChange(
      index,
      {
        persons: [person('I1'), person('I2', true)],
        families: [],
        deletedPersons: [],
        deletedFamilies: [],
      },
      4,
    );
    expect(next.rev).toBe(4);
    expect([...next.persons.values()].map((p) => p.hasNote)).toEqual([
      undefined,
      true,
      undefined,
      undefined,
    ]);
    // An untouched person goes through the change as it was.
    const { index: again } = mergeChange(
      next,
      { persons: [person('I3')], families: [], deletedPersons: [], deletedFamilies: [] },
      5,
    );
    expect(again.persons.get('I2')?.hasNote).toBe(true);
  });
});
