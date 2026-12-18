import { describe, expect, it } from 'vitest';
import { sampleTree } from '../tree/testing';
import {
  addRequest,
  copyDraft,
  deathTyped,
  draftFromRequest,
  emptyFields,
  isAddBody,
  isAddDraft,
  newFacts,
  openQuestions,
  readAddDraft,
  sameDraft,
  typedBirthForLiving,
  typedYear,
  validateFields,
  validateNew,
  type AddDraft,
} from './form';
import { childQuestion, singleParentFamilies } from './relations';

const now = { y: 2026, m: 12, d: 14 };
const tree = sampleTree();

function draft(): AddDraft {
  return {
    fields: emptyFields('Vadas', 'M'),
    other: '',
    joins: '',
    surnameTyped: false,
    livingChosen: true,
  };
}

describe('the fields of a new relative', () => {
  it('sends only what was filled in', () => {
    const fields = emptyFields('Vadas', 'U');
    fields.given = '  Ábel  ';
    expect(newFacts(fields, now)).toEqual({ given: 'Ábel', surname: 'Vadas' });
    fields.sex = 'M';
    fields.birth = { year: '1946', month: '3', day: '', qualifier: 'about', text: '' };
    fields.deceased = true;
    expect(newFacts(fields, now)).toEqual({
      given: 'Ábel',
      surname: 'Vadas',
      sex: 'M',
      birth: { qualifier: 'about', y: 1946, m: 3 },
      deceased: true,
    });
    fields.death = { year: '2001', month: '', day: '', qualifier: 'exact', text: '' };
    expect(newFacts(fields, now).death).toEqual({ qualifier: 'exact', y: 2001 });
  });

  it('a death is sent only for somebody marked deceased', () => {
    const fields = emptyFields('Vadas', 'U');
    fields.given = 'Ábel';
    fields.death = { year: '2001', month: '', day: '', qualifier: 'exact', text: '' };
    expect(newFacts(fields, now)).not.toHaveProperty('death');
    expect(newFacts(fields, now)).not.toHaveProperty('deceased');
  });

  it('checks the fields as the edit form does', () => {
    const fields = emptyFields('', 'U');
    expect(validateFields(fields, now, 'hu')).toHaveProperty('name');
    fields.given = 'Ábel';
    fields.birth.year = '19x6';
    expect(validateFields(fields, now, 'hu')).toEqual({ birth: { key: 'edit.error.badYear' } });
    fields.birth.year = '1946';
    expect(validateFields(fields, now, 'hu')).toEqual({});
    expect(typedYear(fields)).toBe(1946);
    fields.birth.year = '19';
    expect(typedYear(fields)).toBeNull();
  });

  it('reads for "Életben van?" only a whole four-digit year that is not "after"', () => {
    const fields = emptyFields('Vadas', 'U');
    expect(typedBirthForLiving(fields)).toBeNull();
    // Typed key by key: nothing until the fourth digit.
    for (const partial of ['1', '19', '198']) {
      fields.birth.year = partial;
      expect(typedBirthForLiving(fields)).toBeNull();
    }
    fields.birth.year = ' 1985 ';
    expect(typedBirthForLiving(fields)).toBe(1985);
    // The duplicate search still weighs a three-digit year.
    fields.birth.year = '998';
    expect(typedYear(fields)).toBe(998);
    expect(typedBirthForLiving(fields)).toBeNull();
    fields.birth.year = '1900';
    for (const qualifier of ['exact', 'about', 'before'] as const) {
      fields.birth.qualifier = qualifier;
      expect(typedBirthForLiving(fields)).toBe(1900);
    }
    // "After 1900" says only the earliest year.
    fields.birth.qualifier = 'after';
    expect(typedBirthForLiving(fields)).toBeNull();
  });

  it('counts a death date typed under "Elhunyt" as an answer', () => {
    const fields = emptyFields('Vadas', 'U', true);
    expect(deathTyped(fields)).toBe(false);
    fields.death.year = '1960';
    expect(deathTyped(fields)).toBe(true);
    fields.death = { year: '', month: '', day: '', qualifier: 'about', text: '' };
    expect(deathTyped(fields)).toBe(true);
    // Not shown, not sent, not an answer.
    fields.deceased = false;
    expect(deathTyped(fields)).toBe(false);
  });
});

describe('the request', () => {
  it('a new child with the other parent chosen, or not known', () => {
    expect(
      addRequest(
        4,
        'child',
        { facts: { given: 'Ábel' } },
        { other: { kind: 'family', familyId: 'F2' } },
      ),
    ).toEqual({ rev: 4, relation: 'child', new: { given: 'Ábel' }, family: 'F2' });
    expect(
      addRequest(4, 'child', { facts: { given: 'Ábel' } }, { other: { kind: 'unknown' } }),
    ).toEqual({
      rev: 4,
      relation: 'child',
      new: { given: 'Ábel' },
      otherParentUnknown: true,
    });
  });

  it('an existing person instead of a new one', () => {
    expect(addRequest(9, 'father', { existing: 'I3' }, {})).toEqual({
      rev: 9,
      relation: 'father',
      existing: 'I3',
    });
  });

  it('a spouse joins the single-parent family only when the answer was yes', () => {
    expect(addRequest(2, 'spouse', { existing: 'L' }, { joins: 'F3' })).toMatchObject({
      family: 'F3',
    });
    expect(addRequest(2, 'spouse', { existing: 'L' }, { joins: 'no' })).not.toHaveProperty(
      'family',
    );
    // The other parent belongs to a child only.
    expect(
      addRequest(2, 'sibling', { existing: 'L' }, { other: { kind: 'unknown' }, joins: 'F3' }),
    ).toEqual({ rev: 2, relation: 'sibling', existing: 'L' });
  });
});

describe('the questions still open', () => {
  it('"Ki a másik szülő?" until one of the offered answers is chosen', () => {
    const question = childQuestion(tree, 'P');
    const open = draft();
    expect(openQuestions('child', open, question, [])).toEqual({ other: true, joins: false });
    open.other = 'F2';
    expect(openQuestions('child', open, question, []).other).toBe(false);
    open.other = 'unknown';
    expect(openQuestions('child', open, question, []).other).toBe(false);
    open.other = 'F9';
    expect(openQuestions('child', open, question, []).other).toBe(true);
  });

  it('"Ő … szülője is?" until yes or no', () => {
    const single = singleParentFamilies(tree, 'P');
    const open = draft();
    expect(openQuestions('spouse', open, null, single).joins).toBe(true);
    open.joins = 'no';
    expect(openQuestions('spouse', open, null, single).joins).toBe(false);
    open.joins = 'F3';
    expect(openQuestions('spouse', open, null, single).joins).toBe(false);
    expect(openQuestions('spouse', draft(), null, []).joins).toBe(false);
  });
});

describe('drafts', () => {
  it('tells a changed draft from the form as it opened, ignoring a hidden death', () => {
    const start = draft();
    const typed = copyDraft(start);
    expect(sameDraft(start, typed)).toBe(true);
    typed.fields.death.year = '1999';
    expect(sameDraft(start, typed)).toBe(true);
    typed.fields.deceased = true;
    expect(sameDraft(start, typed)).toBe(false);
    const other = copyDraft(start);
    other.other = 'F1';
    expect(sameDraft(start, other)).toBe(false);
    // A copy is deep.
    expect(start.fields.death.year).toBe('');
  });

  it('does not count an answer to "Életben van?" that the form chose by itself', () => {
    const start = { ...draft(), livingChosen: false };
    const flipped = copyDraft(start);
    flipped.fields.deceased = true;
    expect(sameDraft(start, flipped)).toBe(true);
    // A death typed under it is typed, though.
    flipped.fields.death.year = '1901';
    expect(sameDraft(start, flipped)).toBe(false);
    // Once the family answers, the answer counts, even the same one.
    const chosen = copyDraft(start);
    chosen.livingChosen = true;
    expect(sameDraft(start, chosen)).toBe(false);
  });

  it('takes the answer of a draft kept by an earlier version as the family’s own', () => {
    const whole = draft();
    const old = { fields: whole.fields, other: '', joins: '', surnameTyped: false };
    expect(isAddDraft(old)).toBe(true);
    expect(readAddDraft(old)?.livingChosen).toBe(true);
    expect(readAddDraft(JSON.parse(JSON.stringify(old)))?.fields.deceased).toBe(false);
    expect(readAddDraft({ ...draft(), livingChosen: false })?.livingChosen).toBe(false);
    expect(readAddDraft({ ...draft(), livingChosen: 'no' })).toBeNull();
    expect(readAddDraft(null)).toBeNull();
  });

  it('accepts only a whole draft of this form', () => {
    expect(isAddDraft(draft())).toBe(true);
    expect(isAddDraft({ ...draft(), other: 3 })).toBe(false);
    expect(
      isAddDraft({ fields: { given: 'Ábel' }, other: '', joins: '', surnameTyped: false }),
    ).toBe(false);
    expect(isAddDraft(null)).toBe(false);
  });
});

describe('a press kept from before', () => {
  it('accepts only a body the form for that relation sends', () => {
    const child = isAddBody('child');
    expect(
      child({ rev: 1, relation: 'child', new: { given: 'Bendegúz', surname: 'Kovács' } }),
    ).toBe(true);
    expect(child({ rev: 1, relation: 'child', existing: 'I7', family: 'F2' })).toBe(true);
    expect(
      child({ relation: 'child', new: { surname: 'Kovács', sex: 'M', birth: { y: 2001 } } }),
    ).toBe(true);
    for (const body of [
      'x',
      null,
      [1],
      { relation: 'child' },
      { relation: 'spouse', new: { given: 'Ödön' } },
      { relation: 'child', new: { given: 'Ödön' }, existing: 'I7' },
      { relation: 'child', new: {} },
      { relation: 'child', new: { given: '' } },
      { relation: 'child', new: { given: 3 } },
      { relation: 'child', new: { given: 'Ödön', sex: 'X' } },
      { relation: 'child', new: { given: 'Ödön', birth: 'tegnap' } },
      { relation: 'child', existing: '' },
      { relation: 'child', existing: 'I7', family: 4 },
      { relation: 'child', existing: 'I7', otherParentUnknown: 'yes' },
    ]) {
      expect(child(body), JSON.stringify(body)).toBe(false);
    }
  });

  it('fills the form with what it sends, the answers included', () => {
    const base = draft();
    const filled = draftFromRequest(
      {
        rev: 3,
        relation: 'child',
        new: {
          given: 'Bendegúz',
          surname: 'Kovács',
          sex: 'M',
          birth: { qualifier: 'about', y: 2001 },
          deceased: true,
        },
        family: 'F2',
      },
      base,
    );
    expect(filled.fields).toEqual({
      surname: 'Kovács',
      given: 'Bendegúz',
      sex: 'M',
      birth: { year: '2001', month: '', day: '', qualifier: 'about', text: '' },
      deceased: true,
      death: { year: '', month: '', day: '', qualifier: 'exact', text: '' },
    });
    expect(filled.other).toBe('F2');
    expect(filled.surnameTyped).toBe(true);
    // What was sent is not chosen for again.
    expect(
      draftFromRequest(
        { rev: 3, relation: 'child', new: { given: 'B' } },
        { ...base, livingChosen: false },
      ).livingChosen,
    ).toBe(true);
    expect(
      draftFromRequest({ rev: 3, relation: 'child', new: { given: 'B' }, otherParent: 'I9' }, base)
        .other,
    ).toBe('person:I9');
    expect(
      draftFromRequest(
        { rev: 3, relation: 'child', new: { given: 'B' }, otherParentUnknown: true },
        base,
      ).other,
    ).toBe('unknown');
    // A spouse: the family joined, or "no" when the form had asked.
    expect(
      draftFromRequest({ rev: 3, relation: 'spouse', new: { given: 'Ö' }, family: 'F9' }, base)
        .joins,
    ).toBe('F9');
    expect(
      draftFromRequest(
        { rev: 3, relation: 'spouse', new: { given: 'Ö' } },
        { ...base, joins: 'F9' },
      ).joins,
    ).toBe('no');
    // Linking somebody: the fields stay as they were.
    const typed = { ...base, fields: { ...base.fields, given: 'Ábel' } };
    expect(
      draftFromRequest({ rev: 3, relation: 'spouse', existing: 'I7' }, typed).fields.given,
    ).toBe('Ábel');
  });
});

describe('a surname the form filled in', () => {
  it('is not a name on its own: the given name is asked for', () => {
    const fields = emptyFields('Vadas', 'M');
    expect(validateFields(fields, now, 'hu')).toEqual({});
    expect(validateNew(fields, now, 'hu', 'Vadas', false)).toEqual({
      given: { key: 'add.error.needGiven' },
    });
    // Typed over (even to the same), typed a given name, or nothing filled in: as before.
    expect(validateNew(fields, now, 'hu', 'Vadas', true)).toEqual({});
    expect(validateNew({ ...fields, given: 'Ábel' }, now, 'hu', 'Vadas', false)).toEqual({});
    expect(validateNew({ ...fields, surname: 'Halmos' }, now, 'hu', 'Vadas', false)).toEqual({});
    expect(validateNew(emptyFields('', 'U'), now, 'hu', '', false)).toHaveProperty('name');
  });

  it('sends somebody of the tree as the other parent of a child', () => {
    expect(
      addRequest(
        4,
        'child',
        { facts: { given: 'Ábel' } },
        { other: { kind: 'person', personId: 'X' } },
      ),
    ).toEqual({ rev: 4, relation: 'child', new: { given: 'Ábel' }, otherParent: 'X' });
    const d = draft();
    d.other = 'person:X';
    expect(openQuestions('child', d, childQuestion(tree, 'P'), []).other).toBe(false);
    d.other = 'pick';
    expect(openQuestions('child', d, childQuestion(tree, 'P'), []).other).toBe(true);
  });
});
