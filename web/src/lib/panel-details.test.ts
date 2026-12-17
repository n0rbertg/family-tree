import { describe, expect, it } from 'vitest';
import type { PersonDetails } from './api';
import {
  factsOf,
  forget,
  panelNote,
  remember,
  shownNote,
  type PanelFacts,
  type PanelMemory,
} from './panel-details';

const facts = (rev: number, note = ''): PanelFacts => ({ rev, note, change: null });

function answer(rev: number, note: string): PersonDetails {
  return {
    rev,
    person: {
      id: 'I7',
      given: 'Erzsébet',
      surname: 'Kerekes',
      marriedName: '',
      sex: 'F',
      birth: {},
      birthPlace: '',
      death: {},
      deathPlace: '',
      deceased: false,
      note,
      photos: [],
      famc: [],
      fams: [],
    },
    lastChange: null,
  };
}

describe('shownNote', () => {
  it('is empty for no note and for white space only', () => {
    expect(shownNote('')).toBe('');
    expect(shownNote(undefined)).toBe('');
    expect(shownNote(null)).toBe('');
    expect(shownNote('  \n\t \n ')).toBe('');
  });

  it('keeps the lines inside, trims around', () => {
    expect(shownNote('\n  Tanítónő volt.\n\nSzeretett kertészkedni.  \n')).toBe(
      'Tanítónő volt.\n\nSzeretett kertészkedni.',
    );
  });
});

describe('factsOf', () => {
  it('takes the note and the revision of the answer', () => {
    expect(factsOf(answer(9, ' Varrónő. '), 8)).toEqual({ rev: 9, note: 'Varrónő.', change: null });
  });

  it('never says an older revision than it was asked at', () => {
    expect(factsOf(answer(3, ''), 8).rev).toBe(8);
  });
});

describe('the memory of the panel', () => {
  it('keeps each person under their own id', () => {
    let memory: PanelMemory = new Map();
    memory = remember(memory, 'I1', facts(4, 'Az első.'));
    memory = remember(memory, 'I2', facts(4, 'A második.'));
    expect(memory.get('I1')?.note).toBe('Az első.');
    expect(memory.get('I2')?.note).toBe('A második.');
  });

  it('a late answer about an older revision does not replace a newer one', () => {
    let memory: PanelMemory = new Map();
    memory = remember(memory, 'I1', facts(6, 'Új szöveg.'));
    const before = memory;
    memory = remember(memory, 'I1', facts(5, 'Régi szöveg.'));
    expect(memory).toBe(before);
    expect(memory.get('I1')?.note).toBe('Új szöveg.');
    // The same revision again replaces (the person was asked again).
    memory = remember(memory, 'I1', facts(6, 'Még újabb.'));
    expect(memory.get('I1')?.note).toBe('Még újabb.');
  });

  it('lets the least recently shown give way beyond its limit', () => {
    let memory: PanelMemory = new Map();
    memory = remember(memory, 'I1', facts(1), 2);
    memory = remember(memory, 'I2', facts(1), 2);
    memory = remember(memory, 'I1', facts(1), 2);
    memory = remember(memory, 'I3', facts(1), 2);
    expect([...memory.keys()]).toEqual(['I1', 'I3']);
  });

  it('a failed request removes what is out of date, nothing newer', () => {
    const memory: PanelMemory = new Map([
      ['I1', facts(4, 'Régi.')],
      ['I2', facts(6, 'Friss.')],
    ]);
    expect(forget(memory, 'I1', 5).has('I1')).toBe(false);
    expect(forget(memory, 'I2', 5)).toBe(memory);
    expect(forget(memory, 'I2', 6)).toBe(memory);
    expect(forget(memory, 'I9', 6)).toBe(memory);
  });
});

describe('the note the panel shows', () => {
  it('keeps the room of a note the tree announces until its text is in', () => {
    expect(panelNote(undefined, true, 4, false)).toEqual({ text: '', pending: true });
    expect(panelNote(undefined, false, 4, false)).toEqual({ text: '', pending: false });
  });

  it('a failed request leaves no empty room', () => {
    expect(panelNote(undefined, true, 4, true)).toEqual({ text: '', pending: false });
  });

  it('shows what is kept at once, also from an older revision while the note is there', () => {
    expect(panelNote(facts(4, 'Varrónő.'), true, 4, false)).toEqual({
      text: 'Varrónő.',
      pending: false,
    });
    expect(panelNote(facts(3, 'Varrónő.'), true, 4, false)).toEqual({
      text: 'Varrónő.',
      pending: false,
    });
  });

  it('a newer tree without the note hides the old text', () => {
    expect(panelNote(facts(3, 'Varrónő.'), false, 4, false)).toEqual({ text: '', pending: false });
    // An answer as new as the tree is believed, whatever the tree says.
    expect(panelNote(facts(4, 'Varrónő.'), false, 4, false).text).toBe('Varrónő.');
  });

  it('a fresh answer without a note leaves no room', () => {
    expect(panelNote(facts(4, ''), true, 4, false)).toEqual({ text: '', pending: false });
    // An older one without a note: the tree's newer word wins until the answer.
    expect(panelNote(facts(3, ''), true, 4, false)).toEqual({ text: '', pending: true });
  });
});
