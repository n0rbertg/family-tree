import { describe, expect, it } from 'vitest';
import type { LastChange } from './api';
import type { SavedKind } from './change.svelte';
import { messageKeys, t } from './i18n';
import {
  subjectOfFacts,
  subjectOfLastChange,
  subjectOfSaved,
  undoQuestion,
  type NameOf,
  type UndoSubject,
  type UndoWhat,
} from './undo-confirm';

const NAME = 'Kovács István';

/** The people of an invented tree, in the Hungarian order of names. */
const PEOPLE: Record<string, string> = {
  I1: 'Kovács István',
  I2: 'Kovács Ferenc',
  I30: 'Kovács Dóra',
  I37: 'Kovács Máté',
  I28: 'Kovács Zoltán',
  I34: 'Hegedűs Ágnes',
  I35: 'Kovács Bence',
  I17: 'Szentgyörgyvölgyi-Nagy Maximilián Benedek',
  I22: 'Gyurkó Piroska',
};
const names: NameOf = (id) => PEOPLE[id] ?? null;

/** Names as the sentence holds them: set apart for the bidirectional algorithm. */
const I = (text: string) =>
  [...Object.values(PEOPLE), 'Kovács Zsófia']
    .sort((a, b) => b.length - a.length)
    .reduce((s, name) => s.replaceAll(name, `⁨${name}⁩`), text);

const line = (over: Partial<LastChange> = {}): LastChange => ({
  seq: 7,
  time: '2026-12-14T09:00:00Z',
  account: 'a9c0a3c0430',
  name: 'Nagy Réka',
  mine: true,
  kind: 'change',
  op: 'edit-person',
  canUndo: true,
  ...over,
});

const words = (subject: UndoSubject, lang: 'hu' | 'en' = 'hu') => undoQuestion(subject, lang);
const what = (subject: UndoSubject, lang: 'hu' | 'en' = 'hu') => words(subject, lang).what;
/** The question of the line of `owner` for the change. */
const ofLine = (change: LastChange, owner: string, lang: 'hu' | 'en' = 'hu') =>
  subjectOfLastChange(change, { id: owner, name: PEOPLE[owner] ?? '' }, names, lang);

/** Every kind. */
const KINDS: Record<UndoWhat, true> = {
  saved: true,
  relations: true,
  deleted: true,
  deletedUnnamed: true,
  added: true,
  addedTo: true,
  addedUnnamed: true,
  linked: true,
  linkedTo: true,
  childBack: true,
  partnerBack: true,
  siblingBack: true,
  marriage: true,
  photoAdded: true,
  photoRemoved: true,
  photoMain: true,
  photoOrder: true,
  photo: true,
  photos: true,
  other: true,
};
const ALL = Object.keys(KINDS) as UndoWhat[];

describe('the question before an undo of a photo (the photo screens)', () => {
  // The bar of "Fénykép hozzáadása" and of a photo's own screen: the screen
  // passes the operation, so a new main photo and a new order are said apart.
  const bar = (kind: SavedKind, op?: string) =>
    subjectOfSaved(
      { kind, name: NAME, facts: op === undefined ? undefined : { op, subject: { person: 'I1' } } },
      names,
      'hu',
    );

  it('says that an added photo comes off the page, and nothing else goes', () => {
    for (const subject of [bar('photo', 'add-photo'), bar('photo')]) {
      expect(what(subject, 'hu')).toBe(
        I('Az ekkor hozzáadott fénykép lekerül Kovács István adatlapjáról.'),
      );
      expect(what(subject, 'en')).toBe(
        I('The photo added then is taken off the page of Kovács István.'),
      );
      expect(words(subject, 'hu').after).toBe(
        'Ezt utána nem lehet visszacsinálni: ha mégis kell a fénykép, újra hozzá kell adnia.',
      );
    }
  });

  it('says that a removed photo comes back to the page', () => {
    for (const subject of [bar('photoRemoved', 'remove-photo'), bar('photoRemoved')]) {
      expect(subject.what).toBe('photoRemoved');
      expect(what(subject, 'hu')).toBe(
        I('Az ekkor levett fénykép visszakerül Kovács István adatlapjára.'),
      );
      expect(what(subject, 'en')).toBe(
        I('The photo taken off then comes back to the page of Kovács István.'),
      );
      expect(words(subject, 'en').after).toBe(
        'This cannot be reversed afterwards: if the photo must go after all, you will have to take it off again.',
      );
    }
  });

  it('tells a new main photo from a new order', () => {
    expect(bar('photos', 'set-main-photo')).toEqual({ what: 'photoMain', name: NAME });
    expect(what(bar('photos', 'set-main-photo'), 'hu')).toBe(
      I('Kovács István fő fényképe ismét az lesz, amelyik előtte volt.'),
    );
    expect(bar('photos', 'order-photos')).toEqual({ what: 'photoOrder', name: NAME });
    expect(what(bar('photos', 'order-photos'), 'en')).toBe(
      I('The photos of Kovács István go back to their earlier order.'),
    );
    // Without the operation (kept from an older page): both said together.
    expect(what(bar('photos'), 'hu')).toBe(
      I(
        'Kovács István fényképeinek sorrendje és fő fényképe visszaáll a módosítás előtti állapotra.',
      ),
    );
    for (const subject of [bar('photos'), bar('photos', 'order-photos')]) {
      expect(words(subject, 'hu').after).toBe(
        'Ezt utána nem lehet visszacsinálni: ha mégis így kell, újra be kell állítania.',
      );
    }
  });

  it('says the same on the "Utolsó módosítás" line as on the bar', () => {
    const op = 'add-photo';
    const saved = {
      seq: 7,
      kind: 'photo' as const,
      name: NAME,
      line: false,
      facts: { op, subject: { person: 'I1' } },
    };
    const own = { id: 'I1', name: NAME };
    const change = line({ seq: 7, op });
    expect(subjectOfLastChange(change, own, names, 'hu', saved)).toEqual(
      subjectOfLastChange(change, own, names, 'hu', null),
    );
  });
});

describe('the question before an undo, from the "Mentve" bar', () => {
  const cases: [SavedKind, string, string][] = [
    [
      'added',
      'Kovács István lekerül a családfáról, mert ezzel a hozzáadását vonja vissza.',
      'Kovács István will be taken off the family tree, because this undoes adding them.',
    ],
    [
      'saved',
      'Kovács István adatai visszaállnak a mentés előtti állapotra.',
      'The details of Kovács István go back to how they were before you saved.',
    ],
    [
      'deleted',
      'Kovács István visszakerül a családfára, a kapcsolataival együtt.',
      'Kovács István comes back to the family tree, with all their relationships.',
    ],
    [
      'relations',
      'Kovács István kapcsolatai visszaállnak a módosítás előtti állapotra.',
      'The relationships of Kovács István go back to how they were before the change.',
    ],
    [
      'linked',
      'Kovács István a családfán marad, csak az a kapcsolata szűnik meg, amelyet ekkor hozott létre.',
      'Kovács István stays on the family tree; only the link made then is removed.',
    ],
  ];

  for (const [kind, hu, en] of cases) {
    it(`says what "${kind}" takes back, in both languages`, () => {
      const subject = subjectOfSaved({ kind, name: NAME }, names, 'hu');
      expect(subject).toEqual({ what: kind, name: NAME });
      expect(what(subject, 'hu')).toBe(I(hu));
      expect(what(subject, 'en')).toBe(I(en));
    });
  }

  it('asks the same question and tells that an undo cannot be undone', () => {
    const hu = words({ what: 'added', name: NAME }, 'hu');
    expect(hu.title).toBe('Biztosan visszavonja?');
    expect(hu.after).toBe(
      'Ezt utána nem lehet visszacsinálni: amit most visszavon, azt később újra be kell írnia.',
    );
    const en = words({ what: 'added', name: NAME }, 'en');
    expect(en.title).toBe('Undo this change?');
    expect(en.after).toMatch(/^This cannot be reversed afterwards/);
  });

  it('closes with what doing the change again would take, true for its kind', () => {
    const after = (subject: UndoSubject) => words(subject, 'hu').after;
    const typeAgain =
      'Ezt utána nem lehet visszacsinálni: amit most visszavon, azt később újra be kell írnia.';
    expect(after({ what: 'saved', name: NAME })).toBe(typeAgain);
    expect(after({ what: 'added', name: NAME })).toBe(typeAgain);
    expect(after({ what: 'deleted', name: NAME })).toBe(
      'Ezt utána nem lehet visszacsinálni: ha mégis törölni kell, a törlést újra el kell végeznie.',
    );
    expect(after({ what: 'linked', name: NAME })).toBe(
      'Ezt utána nem lehet visszacsinálni: ha mégis kell ez a kapcsolat, újra létre kell hoznia.',
    );
    expect(after({ what: 'childBack', name: NAME, others: ['Kovács Zoltán'] })).toBe(
      'Ezt utána nem lehet visszacsinálni: ha mégis meg kell szüntetni ezt a kapcsolatot, újra törölnie kell.',
    );
    expect(after({ what: 'photoRemoved', name: NAME })).toBe(
      'Ezt utána nem lehet visszacsinálni: ha mégsem kell a fénykép, újra le kell vennie.',
    );
    // Nothing is said to be typed in again where nothing would be.
    const typed: UndoWhat[] = ['saved', 'added', 'addedTo', 'addedUnnamed', 'marriage'];
    for (const kind of ALL.filter((k) => !typed.includes(k))) {
      expect(after({ what: kind, name: NAME, others: ['Kovács Zoltán'] })).not.toContain(
        'be kell írnia',
      );
      expect(words({ what: kind, name: NAME, others: ['x'] }, 'en').after).not.toMatch(
        /entered again/,
      );
    }
  });

  it('without a name, says it in general words', () => {
    expect(what({ what: 'added', name: '' })).toBe('Ezzel az utolsó módosítását vonja vissza.');
    expect(what({ what: 'saved', name: '  ' }, 'en')).toBe('This takes back your latest change.');
  });

  it('puts the names in as they are: no suffix is glued to them', () => {
    const odd = 'Szentgyörgyvölgyi-Nagy Bendegúz';
    for (const kind of ALL) {
      for (const lang of ['hu', 'en'] as const) {
        const sentence = what({ what: kind, name: odd, others: [odd] }, lang);
        const rests = sentence.split(`⁨${odd}⁩`).slice(1);
        expect(rests.length).toBeGreaterThan(0);
        // Each name stands as a whole word: then a space, a comma or the end of the sentence.
        for (const rest of rests) expect(rest).toMatch(/^(\s|,|\.(\s|$))/);
      }
    }
  });

  it('a relationship removed on the relations screen: who comes back to whom', () => {
    const subject = subjectOfSaved(
      {
        kind: 'relations',
        name: 'Kovács Zoltán',
        facts: {
          op: 'remove-relationship',
          subject: {
            person: 'I37',
            family: { id: 'F12', partners: ['I28', 'I34'], children: ['I35', 'I37'] },
          },
        },
      },
      names,
      'hu',
    );
    expect(what(subject)).toBe(
      I('Kovács Máté ismét Kovács Zoltán és Hegedűs Ágnes gyermekeként szerepel.'),
    );
    expect(what(subject, 'en')).toBe(
      I('Kovács Máté will be recorded again as a child of Kovács Zoltán and Hegedűs Ágnes.'),
    );
  });
});

describe('the question before an undo, from the "Utolsó módosítás" line', () => {
  it('reads the operation of the change', () => {
    const kind = (change: LastChange) => ofLine(change, 'I1').what;
    expect(kind(line({ op: 'edit-person' }))).toBe('saved');
    expect(kind(line({ op: 'remove-relationship' }))).toBe('relations');
    expect(kind(line({ op: 'set-marriage' }))).toBe('relations');
    expect(kind(line({ op: 'add-photo' }))).toBe('photoAdded');
    expect(kind(line({ op: 'remove-photo' }))).toBe('photoRemoved');
    expect(kind(line({ op: 'set-main-photo' }))).toBe('photoMain');
    expect(kind(line({ op: 'order-photos' }))).toBe('photoOrder');
    expect(kind(line({ op: 'revert' }))).toBe('other');
    expect(kind(line({ op: undefined }))).toBe('other');
  });

  it('a new father, undone from the child’s line: the father is named and goes', () => {
    const change = line({ op: 'add-parent', subject: { person: 'I2', created: true } });
    expect(what(ofLine(change, 'I30'))).toBe(
      I(
        'Kovács Ferenc lekerül a családfáról, mert ezzel a hozzáadását vonja vissza. Kovács Dóra a családfán marad.',
      ),
    );
    expect(what(ofLine(change, 'I30', 'en'), 'en')).toBe(
      I(
        'Kovács Ferenc will be taken off the family tree, because this undoes adding them. Kovács Dóra stays on the family tree.',
      ),
    );
    // On his own line: he goes.
    expect(what(ofLine(change, 'I2'))).toBe(
      I('Kovács Ferenc lekerül a családfáról, mert ezzel a hozzáadását vonja vissza.'),
    );
    expect(words(ofLine(change, 'I30')).after).toBe(t('hu', 'undo.confirm.after'));
  });

  it('a person linked: both stay, and nobody is said to be added', () => {
    const change = line({ op: 'add-spouse', subject: { person: 'I17' } });
    expect(what(ofLine(change, 'I17'))).toBe(
      I(
        'Szentgyörgyvölgyi-Nagy Maximilián Benedek a családfán marad, csak az a kapcsolata szűnik meg, amelyet ekkor hozott létre.',
      ),
    );
    expect(what(ofLine(change, 'I22'))).toBe(
      I(
        'Szentgyörgyvölgyi-Nagy Maximilián Benedek és Gyurkó Piroska a családfán marad, csak az ekkor létrehozott kapcsolatuk szűnik meg.',
      ),
    );
    for (const owner of ['I17', 'I22']) {
      const asked = words(ofLine(change, owner));
      expect(asked.what).not.toMatch(/felvett|lekerül|Ha ez/);
      expect(asked.after).toBe(t('hu', 'undo.confirm.after.linked'));
    }
  });

  it('a new relative the page cannot name: said without a condition', () => {
    const change = line({ op: 'add-child', subject: { person: 'I99', created: true } });
    expect(what(ofLine(change, 'I28'))).toBe(
      I('Az ekkor hozzáadott új rokon lekerül a családfáról. Kovács Zoltán a családfán marad.'),
    );
  });

  it('a relationship removed: who comes back to whom, from the family as it was', () => {
    const family = { id: 'F12', partners: ['I28', 'I34'], children: ['I35', 'I37'] };
    const child = line({ op: 'remove-relationship', subject: { person: 'I37', family } });
    for (const owner of ['I37', 'I28']) {
      expect(what(ofLine(child, owner))).toBe(
        I('Kovács Máté ismét Kovács Zoltán és Hegedűs Ágnes gyermekeként szerepel.'),
      );
    }
    expect(words(ofLine(child, 'I37')).after).toBe(t('hu', 'undo.confirm.after.removed'));
    const spouse = line({ op: 'remove-relationship', subject: { person: 'I34', family } });
    expect(what(ofLine(spouse, 'I28'))).toBe(
      I('Hegedűs Ágnes ismét Kovács Zoltán házastársaként szerepel.'),
    );
    const siblings = line({
      op: 'remove-relationship',
      subject: { person: 'I37', family: { id: 'F20', partners: [], children: ['I35', 'I37'] } },
    });
    expect(what(ofLine(siblings, 'I35'))).toBe(
      I('Kovács Máté ismét Kovács Bence testvéreként szerepel.'),
    );
    // Without the family: the general sentence.
    expect(ofLine(line({ op: 'remove-relationship', subject: { person: 'I37' } }), 'I37')).toEqual({
      what: 'relations',
      name: 'Kovács Máté',
    });
  });

  it('a marriage: names the couple', () => {
    const change = line({
      op: 'set-marriage',
      subject: { family: { id: 'F12', partners: ['I28', 'I34'], children: [] } },
    });
    expect(what(ofLine(change, 'I28'))).toBe(
      I(
        'Kovács Zoltán és Hegedűs Ágnes házasságkötésének adatai visszaállnak a módosítás előtti állapotra.',
      ),
    );
  });

  it('a person deleted, on a relative’s line: names who comes back', () => {
    const change = line({
      op: 'delete-person',
      subject: { person: 'I40', given: 'Zsófia', surname: 'Kovács' },
    });
    const hu = words(ofLine(change, 'I28'));
    expect(hu.what).toBe(I('Kovács Zsófia visszakerül a családfára, a kapcsolataival együtt.'));
    expect(hu.after).toBe(t('hu', 'undo.confirm.after.deleted'));
    expect(what(ofLine(change, 'I28', 'en'), 'en')).toBe(
      '⁨Zsófia Kovács⁩ comes back to the family tree, with all their relationships.',
    );
    const unnamed = words(ofLine(line({ op: 'delete-person' }), 'I28'));
    expect(unnamed.what).toBe(
      I(
        'Kovács Zoltán egyik rokona, akit ekkor törölt, visszakerül a családfára, a kapcsolataival együtt.',
      ),
    );
    expect(unnamed.after).toBe(t('hu', 'undo.confirm.after.deleted'));
  });

  it('a deleted person’s name from an imported file cannot turn the sentence round', () => {
    // The server returns the name as the file has it; a file made elsewhere
    // may carry an override and a "pop isolate" that would end the name's
    // isolation early and reverse the rest of the sentence.
    const change = line({
      op: 'delete-person',
      subject: { person: 'I40', given: 'Zsófia⁩‮', surname: '⁦Kovács‬' },
    });
    expect(words(ofLine(change, 'I28')).what).toBe(
      I('Kovács Zsófia visszakerül a családfára, a kapcsolataival együtt.'),
    );
  });

  it('uses the bar’s words when the bar holds the same change', () => {
    const saved = { seq: 7, kind: 'added' as const, name: 'Kovács Mihály', line: false };
    const change = line({ op: 'add-parent', subject: { person: 'I2', created: true } });
    const dora = { id: 'I30', name: 'Kovács Dóra' };
    expect(subjectOfLastChange(change, dora, names, 'hu', saved)).toEqual({
      what: 'added',
      name: 'Kovács Mihály',
    });
    // Another change, or a bar put up by an undo of the line: the line's own words.
    expect(subjectOfLastChange(change, dora, names, 'hu', { ...saved, seq: 6 }).what).toBe(
      'addedTo',
    );
    const own = { id: 'I1', name: NAME };
    expect(subjectOfLastChange(line(), own, names, 'hu', { ...saved, line: true }).what).toBe(
      'saved',
    );
  });

  it('for the bar (no line), names the person added', () => {
    expect(
      subjectOfFacts(
        { op: 'add-child', subject: { person: 'I2', created: true } },
        { id: null, name: '' },
        names,
        'hu',
      ),
    ).toEqual({ what: 'added', name: 'Kovács Ferenc' });
  });

  it('has a sentence and a closing in both languages for every kind', () => {
    for (const kind of ALL) {
      for (const lang of ['hu', 'en'] as const) {
        const asked = words({ what: kind, name: NAME, others: ['Kovács Zoltán'] }, lang);
        expect(asked.what).toContain(NAME);
        expect(asked.what).not.toMatch(/\{/);
        expect(asked.after).toMatch(/\S/);
      }
    }
    // The sentence with a condition the reader could not check is gone.
    expect(messageKeys('hu')).not.toContain('undo.confirm.relative');
    expect(what({ what: 'photoAdded', name: NAME })).toBe(
      I('Az ekkor hozzáadott fénykép lekerül Kovács István adatlapjáról.'),
    );
  });
});
