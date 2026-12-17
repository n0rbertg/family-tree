import { describe, expect, it } from 'vitest';
import {
  fold,
  indexLetter,
  LETTERS,
  letterHeading,
  namesakeNote,
  NAMELESS,
  OTHER,
  peopleList,
  rowText,
  searchEntries,
  searchPeople,
  sections,
} from './search';
import { indexViewModel, type Family, type Person } from './tree/model';

function person(
  id: string,
  given: string,
  surname: string,
  birthYear: number | null,
  more: Partial<Person> & { married?: string } = {},
): Person {
  const { married, ...rest } = more;
  return {
    id,
    uid: id,
    names: [
      { type: 'birth', given, surname },
      ...(married ? [{ type: 'married', full: married }] : []),
    ],
    sex: 'U',
    birthYear,
    deathYear: null,
    deceased: false,
    photo: null,
    famc: [],
    fams: [],
    ...rest,
  };
}

const index = indexViewModel({
  rev: 1,
  persons: [
    person('I1', 'István', 'Kovács', 1912),
    person('I2', 'Erzsébet', 'Csizmadia', 1916, { married: 'Kovács Istvánné' }),
    person('I3', 'István', 'Kovács', 1965),
    person('I4', 'Ilona', 'Cserepes', 1950),
    person('I5', 'Ödön', 'Czakó', 1930),
    person('I6', 'Ágnes', 'Hegedűs', 1940, { married: 'Kovácsné Hegedűs Ágnes' }),
    person('I7', 'Bendegúz Maximilián', 'Szentgyörgyvölgyi-Nagy', 1950),
  ],
  families: [],
});

const ids = (people: Person[]) => people.map((p) => p.id);

describe('searching the tree', () => {
  it('finds names without their accents', () => {
    expect(fold('  Kovács  ISTVÁN ')).toBe('kovacs istvan');
    expect(fold('Őrsi Űrge')).toBe('orsi urge');
    // The Kovácses first; then Csizmadia Erzsébet by her married name,
    // Kovács Istvánné, and Hegedűs Ágnes by hers, Kovácsné Hegedűs Ágnes.
    expect(ids(searchPeople(index, 'kovacs'))).toEqual(['I1', 'I3', 'I2', 'I6']);
    expect(ids(searchPeople(index, 'KOVÁCS'))).toEqual(['I1', 'I3', 'I2', 'I6']);
  });

  it('finds married names and maiden names', () => {
    expect(ids(searchPeople(index, 'istvanne'))).toEqual(['I2']);
    expect(ids(searchPeople(index, 'Kovács Istvánné'))).toEqual(['I2']);
    expect(ids(searchPeople(index, 'csizmadia'))).toEqual(['I2']);
    expect(ids(searchPeople(index, 'kovacsne'))).toEqual(['I6']);
    expect(ids(searchPeople(index, 'hegedus'))).toEqual(['I6']);
  });

  it('takes the given name first or the surname first, and beginnings of words', () => {
    expect(ids(searchPeople(index, 'kovács istván'))).toEqual(['I1', 'I3', 'I2']);
    expect(ids(searchPeople(index, 'istván kovács'))).toEqual(['I1', 'I3', 'I2']);
    expect(ids(searchPeople(index, 'erzsebet kovacs'))).toEqual(['I2']);
    expect(ids(searchPeople(index, 'kov ist'))).toEqual(['I1', 'I3', 'I2']);
    // A word of a double surname, and a second given name.
    expect(ids(searchPeople(index, 'nagy'))).toEqual(['I7']);
    expect(ids(searchPeople(index, 'maximilian'))).toEqual(['I7']);
  });

  it('does not find a word inside another word', () => {
    expect(searchPeople(index, 'vacs')).toEqual([]);
  });

  it('finds nobody for an empty query', () => {
    expect(searchPeople(index, '  ')).toEqual([]);
    expect(searchPeople(index, ' - ')).toEqual([]);
  });
});

describe('the Hungarian alphabetical order', () => {
  it('sorts Cs after C, and Cz with C', () => {
    const c = indexViewModel({
      rev: 1,
      persons: [
        person('J1', 'Anna', 'Csizmadia', 1900),
        person('J2', 'Anna', 'Czakó', 1900),
        person('J3', 'Anna', 'Cserepes', 1900),
        person('J4', 'Anna', 'Cukor', 1900),
      ],
      families: [],
    });
    expect(ids(searchPeople(c, 'anna'))).toEqual(['J4', 'J2', 'J3', 'J1']);
  });

  it('puts every person in the order of a Hungarian dictionary, letters in order', () => {
    const surnames = [
      'Zsigmond',
      'Zentai',
      'Ürögdi',
      'Ujvári',
      'Úr',
      'Tyukodi',
      'Tóth',
      'Szűcs',
      'Sárközi',
      'Őri',
      'Ömböli',
      'Oláh',
      'Óvári',
      'Nyári',
      'Nagy',
      'Lyka',
      'Lakatos',
      'Gyurkó',
      'Gál',
      'Dzsida',
      'Dzurkó',
      'Dobos',
      'Csonka',
      'Cukor',
      'Ábrahám',
      'Antal',
      'Éder',
      'Erdős',
    ];
    const tree = indexViewModel({
      rev: 1,
      persons: surnames.map((surname, i) => person(`P${i}`, 'Anna', surname, 1900)),
      families: [],
    });
    const list = peopleList(tree);
    const sorted = list.entries.map((entry) => entry.person.names[0]?.surname);
    expect(sorted).toEqual([
      'Ábrahám',
      'Antal',
      'Cukor',
      'Csonka',
      'Dobos',
      'Dzurkó',
      'Dzsida',
      'Éder',
      'Erdős',
      'Gál',
      'Gyurkó',
      'Lakatos',
      'Lyka',
      'Nagy',
      'Nyári',
      'Oláh',
      'Óvári',
      'Ömböli',
      'Őri',
      'Sárközi',
      'Szűcs',
      'Tóth',
      'Tyukodi',
      'Ujvári',
      'Úr',
      'Ürögdi',
      'Zentai',
      'Zsigmond',
    ]);
    // The letters of the sections follow the alphabet, each once.
    const letters = sections(list.entries).map((section) => section.letter);
    expect(letters).toEqual([
      'A',
      'C',
      'Cs',
      'D',
      'Dz',
      'Dzs',
      'E',
      'G',
      'Gy',
      'L',
      'Ly',
      'N',
      'Ny',
      'O',
      'Ö',
      'S',
      'Sz',
      'T',
      'Ty',
      'U',
      'Ü',
      'Z',
      'Zs',
    ]);
    const order = letters.map((letter) => LETTERS.indexOf(letter as (typeof LETTERS)[number]));
    expect(order).toEqual([...order].sort((a, b) => a - b));
  });

  it('sorts by surname, then given name, then year of birth; nameless people last', () => {
    const tree = indexViewModel({
      rev: 1,
      persons: [
        person('K1', '', '', null),
        person('K2', 'István', 'Kovács', 1965),
        person('K3', 'Ágnes', 'Kovács', 1990),
        person('K4', 'István', 'Kovács', 1912),
        person('K5', 'Borbála', '', 1900),
        person('K6', 'Anna', 'Kis', 1930),
        person('K7', 'Béla', 'Kisfaludy', 1930),
      ],
      families: [],
    });
    const list = peopleList(tree);
    expect(list.entries.map((entry) => entry.person.id)).toEqual([
      'K5',
      'K6',
      'K7',
      'K3',
      'K4',
      'K2',
      'K1',
    ]);
    expect(list.entries.at(-1)?.letter).toBe(NAMELESS);
    // The same list for the same copy of the tree, worked out once.
    expect(peopleList(tree)).toBe(list);
  });

  it('puts names that start with no letter under "Egyéb", one stretch after Zs', () => {
    const tree = indexViewModel({
      rev: 1,
      persons: [
        person('O1', 'Anna', 'Zsoldos', 1900),
        person('O2', 'Béla', '3.', 1900),
        person('O3', 'Pjotr', 'Иванов', 1900),
        person('O4', '', '', null),
        person('O5', 'Mihály', '(Ismeretlen)', 1900),
        person('O6', 'Anna', 'Antal', 1900),
      ],
      families: [],
    });
    const list = peopleList(tree);
    expect(
      sections(list.entries).map((s) => [s.letter, s.entries.map((e) => e.person.id)]),
    ).toEqual([
      ['A', ['O6']],
      ['I', ['O5']],
      ['Zs', ['O1']],
      [OTHER, ['O2', 'O3']],
      [NAMELESS, ['O4']],
    ]);
  });

  it('names the letter of a name the Hungarian way', () => {
    expect(indexLetter('Csizmadia')).toBe('Cs');
    expect(indexLetter('Czakó')).toBe('C');
    expect(indexLetter('Dzsida')).toBe('Dzs');
    expect(indexLetter('Dzurkó')).toBe('Dz');
    expect(indexLetter('Gyulai')).toBe('Gy');
    expect(indexLetter('Lyka')).toBe('Ly');
    expect(indexLetter('Nyíri')).toBe('Ny');
    expect(indexLetter('Szabó')).toBe('Sz');
    expect(indexLetter('Tyukodi')).toBe('Ty');
    expect(indexLetter('Zsoldos')).toBe('Zs');
    expect(indexLetter('Ábel')).toBe('A');
    expect(indexLetter('Éva')).toBe('E');
    expect(indexLetter('Ócsai')).toBe('O');
    expect(indexLetter('Ödön')).toBe('Ö');
    expect(indexLetter('Őri')).toBe('Ö');
    expect(indexLetter('Űrge')).toBe('Ü');
    expect(indexLetter('Úr')).toBe('U');
    expect(indexLetter('csonka')).toBe('Cs');
    expect(indexLetter('Çelik')).toBe('C');
    expect(indexLetter('3. Béla')).toBe(OTHER);
    expect(indexLetter('Иванов')).toBe(OTHER);
    // A bracket or a quotation mark before the name does not count.
    expect(indexLetter('(Ismeretlen)')).toBe('I');
    expect(indexLetter('„Öreg” Mihály')).toBe('Ö');
    expect(indexLetter('– ')).toBe(OTHER);
    expect(letterHeading('A')).toBe('A, Á');
    expect(letterHeading('Ö')).toBe('Ö, Ő');
    expect(letterHeading('Cs')).toBe('Cs');
  });

  it('keeps the Hungarian order in English too', () => {
    // The order belongs to the tree, not to the language of the page.
    const list = peopleList(index);
    expect(list.entries.map((entry) => entry.person.id)).toEqual([
      'I5',
      'I4',
      'I2',
      'I6',
      'I1',
      'I3',
      'I7',
    ]);
  });
});

describe('telling namesakes apart', () => {
  const family = (
    id: string,
    partners: [string | null, string | null],
    children: string[],
  ): Family => ({
    id,
    partners,
    children,
    marrYear: null,
  });
  const tree = indexViewModel({
    rev: 1,
    persons: [
      person('N1', 'István', 'Kovács', 1912, { fams: ['F1'] }),
      person('N2', 'Mária', 'Nagy', 1915, { fams: ['F1'] }),
      person('N3', 'István', 'Kovács', 1940, { famc: ['F1'] }),
      person('N4', 'István', 'Kovács', 1965, { famc: ['F2'] }),
      person('N5', 'Ilona', 'Szabó', 1942, { fams: ['F2'] }),
      person('N6', 'István', 'Kovács', 1970, { fams: ['F3'] }),
      person('N7', 'Erzsébet', 'Tóth', 1972, { fams: ['F3'] }),
      person('N8', 'István', 'Kovács', null),
      person('N9', 'Béla', 'Kis', 1950, { famc: ['F1'] }),
    ],
    families: [
      family('F1', ['N1', 'N2'], ['N3', 'N9']),
      family('F2', [null, 'N5'], ['N4']),
      family('F3', ['N6', 'N7'], []),
    ],
  });
  const list = peopleList(tree);
  const note = (id: string, lang: 'hu' | 'en' = 'hu') => {
    const entry = list.entries.find((e) => e.person.id === id);
    if (!entry) throw new Error(id);
    return namesakeNote(tree, list, entry, lang);
  };

  it('by their parents, a parent, or a spouse', () => {
    // Each name is set apart (FSI … PDI): a right-to-left name cannot turn the sentence round.
    const i = (name: string) => `\u2068${name}\u2069`;
    expect(note('N3')).toBe(`Szülei: ${i('Kovács István')} és ${i('Nagy Mária')}`);
    expect(note('N3', 'en')).toBe(`Parents: ${i('István Kovács')} and ${i('Mária Nagy')}`);
    expect(note('N4')).toBe(`Szülője: ${i('Szabó Ilona')}`);
    expect(note('N4', 'en')).toBe(`Parent: ${i('Ilona Szabó')}`);
    expect(note('N6')).toBe(`Házastársa: ${i('Tóth Erzsébet')}`);
    expect(note('N6', 'en')).toBe(`Spouse: ${i('Erzsébet Tóth')}`);
  });

  it('says nothing where it knows nothing, or where the name is nobody else’s', () => {
    expect(note('N8')).toBeNull();
    expect(note('N9')).toBeNull();
    expect(note('N2')).toBeNull();
  });

  it('lists namesakes by year of birth, the unknown year last', () => {
    const found = searchEntries(list, 'kovacs istvan').map((entry) => entry.person.id);
    expect(found).toEqual(['N1', 'N3', 'N4', 'N6', 'N8']);
  });
});

describe('the words of a row', () => {
  it('says the name, the years, the married name, and what tells a namesake apart', () => {
    const tree = indexViewModel({
      rev: 1,
      persons: [
        person('R1', 'Erzsébet', 'Csizmadia', 1916, {
          married: 'Kovács Istvánné',
          deceased: true,
          deathYear: 1999,
        }),
        person('R2', 'Bendegúz', 'Szentgyörgyvölgyi-Nagy', 1960),
        person('R3', 'Bendegúz', 'Szentgyörgyvölgyi-Nagy', 1990, { famc: ['F1'] }),
      ],
      families: [{ id: 'F1', partners: ['R2', null], children: ['R3'], marrYear: null }],
    });
    const list = peopleList(tree);
    const of = (id: string, lang: 'hu' | 'en') => {
      const entry = list.entries.find((e) => e.person.id === id);
      if (!entry) throw new Error(id);
      return rowText(tree, list, entry, lang);
    };
    const erzsebet = of('R1', 'hu');
    expect(erzsebet.name).toBe('Csizmadia Erzsébet');
    expect(erzsebet.years).toBe('1916–\u200a†1999');
    expect(erzsebet.married).toBe('Házassági név: Kovács Istvánné');
    expect(erzsebet.note).toBeNull();
    expect(erzsebet.initials).toBe('CE');
    // The dagger is spoken as a word.
    expect(erzsebet.label).toBe(
      'Csizmadia Erzsébet, 1916– elhunyt 1999, Házassági név: Kovács Istvánné',
    );
    expect(of('R1', 'en').name).toBe('Erzsébet Csizmadia');
    // In English the list shows the surname first too, so that the row is
    // seen to belong under its letter; it is still spoken given name first.
    expect(of('R1', 'en').shown.replaceAll('\u00ad', '')).toBe('Csizmadia, Erzsébet');
    expect(of('R1', 'en').label).toBe(
      'Erzsébet Csizmadia, 1916– died 1999, Married name: Kovács Istvánné',
    );
    expect(of('R1', 'hu').shown.replaceAll('\u00ad', '')).toBe('Csizmadia Erzsébet');
    expect(of('R1', 'en').married).toBe('Married name: Kovács Istvánné');
    // Worked out once.
    expect(of('R1', 'hu')).toBe(erzsebet);
    // The long surname may break at its syllables for the eye, never in what is spoken.
    const son = of('R3', 'hu');
    expect(son.shown).toContain('\u00ad');
    expect(son.shown.replaceAll('\u00ad', '')).toBe(son.name);
    expect(son.label).toBe(
      'Szentgyörgyvölgyi-Nagy Bendegúz, 1990, Szülője: \u2068Szentgyörgyvölgyi-Nagy Bendegúz\u2069',
    );
  });
});
