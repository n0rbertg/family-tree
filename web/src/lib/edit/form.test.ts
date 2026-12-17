import { describe, expect, it } from 'vitest';
import type { PersonDetails } from '../api';
import {
  changedByOthers,
  changedParts,
  copyForm,
  dateInput,
  factsToSend,
  formFromPerson,
  formsEqual,
  hasSlash,
  isPersonForm,
  previewName,
  readDate,
  rebase,
  savedAlready,
  staleSentence,
  validate,
  type PersonForm,
  type Today,
} from './form';

const NOW: Today = { y: 2026, m: 12, d: 13 };

const person = (over: Partial<PersonDetails['person']> = {}): PersonDetails['person'] => ({
  id: 'I5',
  given: 'István',
  surname: 'Kovács',
  marriedName: '',
  sex: 'M',
  birth: { qualifier: 'exact', y: 1912, m: 3, d: 4 },
  birthPlace: 'Kecskemét',
  death: {},
  deathPlace: '',
  deceased: false,
  note: '',
  photos: [],
  famc: [],
  fams: [],
  ...over,
});

const base = (over: Partial<PersonDetails['person']> = {}) => formFromPerson(person(over));
const edited = (form: PersonForm, change: (form: PersonForm) => void): PersonForm => {
  const next = copyForm(form);
  change(next);
  return next;
};

describe('the form from a person', () => {
  it('puts every fact in its box', () => {
    const form = base({
      death: { qualifier: 'about', y: 1987 },
      deathPlace: 'Szeged',
      deceased: true,
      note: 'Két sor.\nÍgy.',
    });
    expect(form.birth).toEqual({
      year: '1912',
      month: '3',
      day: '4',
      qualifier: 'exact',
      text: '',
    });
    expect(form.death).toEqual({ year: '1987', month: '', day: '', qualifier: 'about', text: '' });
    expect(form.deceased).toBe(true);
    expect(form.deathPlace).toBe('Szeged');
    expect(form.note).toBe('Két sor.\nÍgy.');
  });

  it('keeps a date another program wrote as text, with empty boxes', () => {
    expect(dateInput({ text: 'BET 1900 AND 1905' })).toEqual({
      year: '',
      month: '',
      day: '',
      qualifier: 'exact',
      text: 'BET 1900 AND 1905',
    });
  });

  it('starts at "deceased" when the tree says so (born more than 110 years ago)', () => {
    expect(formFromPerson(person({ birth: { y: 1850 } }), true).deceased).toBe(true);
  });

  it('takes a sex the API does not know as "not known"', () => {
    expect(base({ sex: 'U' }).sex).toBe('U');
  });
});

describe('the name as it will be shown', () => {
  it('follows the language: surname first in Hungarian, given name first in English', () => {
    const form = { surname: ' Kovács ', given: 'István  János' };
    expect(previewName(form, 'hu')).toBe('Kovács István János');
    expect(previewName(form, 'en')).toBe('István János Kovács');
    expect(previewName({ surname: '', given: 'Mária' }, 'hu')).toBe('Mária');
  });
});

describe('reading a date as typed', () => {
  const date = (
    year: string,
    month = '',
    day = '',
    qualifier: 'exact' | 'about' | 'before' | 'after' = 'exact',
  ) => readDate({ year, month, day, qualifier, text: '' }, NOW);

  it('takes a year alone, a year and a month, or a whole date, with how exact it is', () => {
    expect(date('1946')).toEqual({ date: { qualifier: 'exact', y: 1946 } });
    expect(date('1946', '3')).toEqual({ date: { qualifier: 'exact', y: 1946, m: 3 } });
    expect(date('1946', '3', '3', 'about')).toEqual({
      date: { qualifier: 'about', y: 1946, m: 3, d: 3 },
    });
    expect(date(' 1946 ', '', '', 'before')).toEqual({ date: { qualifier: 'before', y: 1946 } });
  });

  it('is not known when every box is empty, and keeps an old text date', () => {
    expect(date('')).toEqual({ date: {} });
    expect(
      readDate({ year: '', month: '', day: '', qualifier: 'exact', text: 'ABT 1900' }, NOW),
    ).toEqual({
      date: { text: 'ABT 1900' },
    });
  });

  it('says in words what is wrong', () => {
    expect(date('', '3')).toEqual({ error: { key: 'edit.error.needYear' } });
    expect(date('19x6')).toEqual({ error: { key: 'edit.error.badYear' } });
    expect(date('0')).toEqual({ error: { key: 'edit.error.badYear' } });
    expect(date('19460')).toEqual({ error: { key: 'edit.error.badYear' } });
    expect(date('1946', '', '3')).toEqual({ error: { key: 'edit.error.needMonth' } });
    expect(date('1946', '3', '32')).toEqual({ error: { key: 'edit.error.badDay' } });
    expect(date('1946', '3', 'x')).toEqual({ error: { key: 'edit.error.badDay' } });
    expect(date('1970', '2', '30')).toEqual({
      error: { key: 'edit.error.noSuchDay', values: { date: '1970. február 30.' } },
    });
    expect(date('2027')).toEqual({ error: { key: 'edit.error.future' } });
    expect(date('2026', '12', '14')).toEqual({ error: { key: 'edit.error.future' } });
  });

  it('knows leap years', () => {
    expect(date('2000', '2', '29')).toEqual({ date: { qualifier: 'exact', y: 2000, m: 2, d: 29 } });
    expect('error' in date('1900', '2', '29')).toBe(true);
  });
});

describe('checking the form before it is sent', () => {
  it('passes an ordinary person', () => {
    expect(validate(base(), NOW)).toEqual({});
  });

  it('needs a given name or a surname', () => {
    const form = edited(base(), (f) => {
      f.given = '  ';
      f.surname = '';
    });
    expect(validate(form, NOW)).toEqual({ name: { key: 'edit.error.needName' } });
  });

  it('counts characters as the server does, and says how many there are', () => {
    const form = edited(base(), (f) => {
      f.given = 'ő'.repeat(61);
      f.marriedName = 'a'.repeat(121);
      f.birthPlace = 'b'.repeat(121);
      f.note = 'c'.repeat(32_769);
    });
    expect(validate(form, NOW)).toEqual({
      given: { key: 'edit.error.tooLong', values: { max: 60, count: 61 } },
      marriedName: { key: 'edit.error.tooLong', values: { max: 120, count: 121 } },
      birthPlace: { key: 'edit.error.tooLong', values: { max: 120, count: 121 } },
      note: { key: 'edit.error.tooLong', values: { max: 32_768, count: 32_769 } },
    });
  });

  it('refuses given name and surname that do not fit on one line together', () => {
    const form = edited(base(), (f) => {
      f.given = 'ő'.repeat(60);
      f.surname = 'ű'.repeat(60);
    });
    expect(validate(form, NOW)).toEqual({ name: { key: 'edit.error.nameTooLong' } });
  });

  it('checks the death only of a deceased person, and never before the birth', () => {
    const living = edited(base(), (f) => {
      f.death.year = 'xx';
    });
    expect(validate(living, NOW)).toEqual({});
    const dead = edited(base(), (f) => {
      f.deceased = true;
      f.death.year = '1910';
    });
    expect(validate(dead, NOW)).toEqual({ death: { key: 'edit.error.deathBeforeBirth' } });
    const sameYear = edited(dead, (f) => {
      f.death = { year: '1912', month: '2', day: '', qualifier: 'exact', text: '' };
    });
    expect(validate(sameYear, NOW).death).toEqual({ key: 'edit.error.deathBeforeBirth' });
    // "About" on either side may well be earlier: the server allows it, so does the form.
    const about = edited(dead, (f) => {
      f.death.qualifier = 'about';
    });
    expect(validate(about, NOW)).toEqual({});
    const deadNoDate = edited(base(), (f) => {
      f.deceased = true;
    });
    expect(validate(deadNoDate, NOW)).toEqual({});
  });
});

describe('what is sent', () => {
  it('only the parts that changed, cleaned as the server stores them', () => {
    const form = edited(base(), (f) => {
      f.given = '  István   Pál ';
      f.deceased = true;
      f.death = { year: '1987', month: '', day: '', qualifier: 'about', text: '' };
      f.deathPlace = ' Szeged ';
    });
    expect(factsToSend(form, base(), NOW)).toEqual({
      given: 'István Pál',
      deceased: true,
      death: { qualifier: 'about', y: 1987 },
      deathPlace: 'Szeged',
    });
  });

  it('nothing when nothing changed, also after typing and deleting again', () => {
    const form = edited(base(), (f) => {
      f.surname = 'Kovács ';
    });
    expect(factsToSend(form, base(), NOW)).toEqual({});
  });

  it('"living" alone when a deceased person is said to be alive (the server removes the death)', () => {
    const dead = base({ deceased: true, death: { y: 1990 }, deathPlace: 'Pécs' });
    const form = edited(dead, (f) => {
      f.deceased = false;
    });
    expect(factsToSend(form, dead, NOW)).toEqual({ deceased: false });
  });

  it('an emptied date as {} and an emptied text as ""', () => {
    const form = edited(base({ marriedName: 'Kovács Istvánné' }), (f) => {
      f.birth = { year: '', month: '', day: '', qualifier: 'exact', text: '' };
      f.marriedName = '';
    });
    expect(factsToSend(form, base({ marriedName: 'Kovács Istvánné' }), NOW)).toEqual({
      birth: {},
      marriedName: '',
    });
  });

  it('a date another program wrote only when it was replaced or removed', () => {
    const old = base({ birth: { text: 'BET 1900 AND 1905' } });
    expect(factsToSend(old, old, NOW)).toEqual({});
    const removed = edited(old, (f) => {
      f.birth.text = '';
    });
    expect(factsToSend(removed, old, NOW)).toEqual({ birth: {} });
    const replaced = edited(old, (f) => {
      f.birth.year = '1903';
    });
    expect(factsToSend(replaced, old, NOW)).toEqual({ birth: { qualifier: 'exact', y: 1903 } });
  });
});

describe('a save whose answer was lost, seen after a reload', () => {
  it('counts as made when the person is stored as the server tidies what was typed', () => {
    const typed = edited(base(), (f) => {
      f.given = 'Zoltánka ';
      f.birthPlace = ' Szeged';
      f.note = 'Egy sor.\n';
    });
    const stored = base({ given: 'Zoltánka', birthPlace: 'Szeged', note: 'Egy sor.' });
    expect(formsEqual(typed, stored)).toBe(false);
    expect(savedAlready(typed, stored, NOW)).toBe(true);
    // Accents written as two characters are stored as one.
    const decomposed = edited(base(), (f) => {
      f.given = 'Zolta\u0301n';
    });
    expect(savedAlready(decomposed, base({ given: 'Zoltán' }), NOW)).toBe(true);
  });

  it('does not count as made when something differs, or the form has a mistake in it', () => {
    const typed = edited(base(), (f) => {
      f.given = 'Zoltánka';
    });
    expect(savedAlready(typed, base(), NOW)).toBe(false);
    const wrong = edited(base(), (f) => {
      f.birth.year = '19x2';
    });
    expect(savedAlready(wrong, base(), NOW)).toBe(false);
  });
});

describe('a newer state of the person (409, an old draft)', () => {
  it('keeps what the family typed and takes every other part from the newer state', () => {
    const old = base();
    const typed = edited(old, (f) => {
      f.given = 'Pista';
    });
    const newer = base({ birthPlace: 'Szeged', given: 'István' });
    const merged = rebase(typed, old, newer);
    expect(merged.given).toBe('Pista');
    expect(merged.birthPlace).toBe('Szeged');
    expect(changedParts(old, newer, NOW)).toEqual(['birthPlace']);
  });

  it('names the parts that changed, in the order of the form', () => {
    const newer = base({ surname: 'Kovacs', deceased: true, death: { y: 1990 }, note: 'Új.' });
    expect(changedParts(base(), newer, NOW)).toEqual(['surname', 'death', 'note']);
    expect(changedParts(base(), base(), NOW)).toEqual([]);
  });

  it("does not count the family's own typing as somebody else's change (a lost answer)", () => {
    const old = base();
    const typed = edited(old, (f) => {
      f.birthPlace = 'Szeged';
    });
    // What is stored now is what was typed: nobody else changed anything.
    expect(changedByOthers(old, base({ birthPlace: 'Szeged' }), typed, NOW)).toEqual([]);
    const newer = base({ birthPlace: 'Szeged', note: 'Új.' });
    expect(changedByOthers(old, newer, typed, NOW)).toEqual(['note']);
  });

  it('says what changed in a sentence, one part or several', () => {
    const strip = (text: string) => text.replace(/[\u2066-\u2069]/g, '');
    expect(strip(staleSentence(['birth'], 'hu'))).toBe(
      'Ennél a személynél azóta ez változott: születés.',
    );
    expect(strip(staleSentence(['surname', 'sex', 'note'], 'hu'))).toBe(
      'Ennél a személynél azóta ezek változtak: vezetéknév, nem (férfi vagy nő) és megjegyzés.',
    );
    expect(staleSentence(['birthPlace', 'note'], 'en')).toBe(
      'For this person, these have changed since: place of birth and note.',
    );
    expect(staleSentence([], 'hu')).toBe(
      'Ennél a személynél nem változott semmi, csak a családfa más részén.',
    );
  });
});

describe('a form read back from a draft', () => {
  it('is recognised whole, and refused when it has another shape', () => {
    expect(isPersonForm(base())).toBe(true);
    expect(isPersonForm({ ...base(), sex: 'X' })).toBe(false);
    expect(isPersonForm({ ...base(), birth: { year: 1946 } })).toBe(false);
    expect(isPersonForm(null)).toBe(false);
  });

  it('compares as typed', () => {
    expect(formsEqual(base(), base())).toBe(true);
    expect(
      formsEqual(
        base(),
        edited(base(), (f) => (f.note = ' ')),
      ),
    ).toBe(false);
  });
});

describe('a "/" in a name (GEDCOM’s surname mark; the server keeps it as a space)', () => {
  it('is noticed in any part, and the preview shows the space the server keeps', () => {
    expect(hasSlash('Kovács', 'Ilona')).toBe(false);
    expect(hasSlash('', '')).toBe(false);
    expect(hasSlash('Kovács/Szabó', 'Ilona')).toBe(true);
    expect(hasSlash('Kovács', 'Ilona/Ica')).toBe(true);
    expect(hasSlash('Kovács Jánosné/')).toBe(true);
    expect(previewName({ surname: 'Kovács/Szabó', given: 'Ilona' }, 'hu')).toBe(
      'Kovács Szabó Ilona',
    );
  });
});
