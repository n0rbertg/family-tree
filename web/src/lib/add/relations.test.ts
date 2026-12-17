import { describe, expect, it } from 'vitest';
import { indexViewModel, type Family, type Person, type Sex } from '../tree/model';
import { sampleTree } from '../tree/testing';
import {
  ancestorsOf,
  blockedFor,
  canAdd,
  childQuestion,
  descendantsOf,
  isRelation,
  offers,
  otherParentFromKey,
  otherParentKey,
  pickedParent,
  prefilledSurname,
  presetSex,
  sexFits,
  singleParentFamilies,
} from './relations';

const tree = sampleTree();

function unavailable(personId: string): Record<string, string | null> {
  return Object.fromEntries(
    offers(tree, personId).map((offer) => [offer.relation, offer.unavailable]),
  );
}

function person(id: string, sex: Sex, surname: string, famc: string[], fams: string[]): Person {
  return {
    id,
    uid: id,
    names: [{ type: 'birth', given: 'Valaki', surname }],
    sex,
    birthYear: null,
    deathYear: null,
    deceased: false,
    photo: null,
    famc,
    fams,
  };
}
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

describe('which relations are offered', () => {
  it('offers everything to somebody without parents', () => {
    expect(unavailable('L')).toEqual({
      father: null,
      mother: null,
      spouse: null,
      child: null,
      sibling: null,
    });
  });

  it('offers no father or mother when both parent places are taken, and says why', () => {
    expect(unavailable('A')).toMatchObject({ father: 'parentsFull', mother: 'parentsFull' });
    expect(canAdd(tree, 'A', 'father')).toBe(false);
    expect(canAdd(tree, 'A', 'sibling')).toBe(true);
  });

  it('offers the missing parent by the sex of the one recorded', () => {
    // Q's only parent is his mother N.
    expect(unavailable('Q')).toMatchObject({ father: null, mother: 'hasMother' });
    const fatherOnly = indexViewModel({
      rev: 1,
      persons: [person('D', 'M', 'Apa', [], ['F']), person('K', 'F', 'Apa', ['F'], [])],
      families: [family('F', ['D', null], ['K'])],
    });
    expect(offers(fatherOnly, 'K').slice(0, 2)).toEqual([
      { relation: 'father', unavailable: 'hasFather' },
      { relation: 'mother', unavailable: null },
    ]);
    // A parent of unknown sex: either place may still be filled.
    const unknown = indexViewModel({
      rev: 1,
      persons: [person('D', 'U', 'Apa', [], ['F']), person('K', 'F', 'Apa', ['F'], [])],
      families: [family('F', ['D', null], ['K'])],
    });
    expect(
      offers(unknown, 'K')
        .slice(0, 2)
        .map((o) => o.unavailable),
    ).toEqual([null, null]);
  });

  it('knows the five relations and presets the sex of a father and a mother only', () => {
    expect(isRelation('sibling')).toBe(true);
    expect(isRelation('cousin')).toBe(false);
    expect([presetSex('father'), presetSex('mother'), presetSex('child')]).toEqual(['M', 'F', 'U']);
  });
});

describe('the surname the form fills in', () => {
  it("gives a father the person's own surname", () => {
    expect(prefilledSurname(tree, 'L', 'father')).toMatchObject({ surname: 'Magányos' });
    expect(prefilledSurname(tree, 'L', 'father').from?.id).toBe('L');
  });

  it('gives a mother and a spouse none', () => {
    expect(prefilledSurname(tree, 'L', 'mother')).toEqual({ surname: '', from: null });
    expect(prefilledSurname(tree, 'P', 'spouse')).toEqual({ surname: '', from: null });
  });

  it("gives a man's child his surname, whoever the mother is", () => {
    expect(prefilledSurname(tree, 'P', 'child', { kind: 'family', familyId: 'F1' })).toMatchObject({
      surname: 'Vadas',
    });
  });

  it("gives a woman's child the father's surname when the other parent is a man", () => {
    const prefill = prefilledSurname(tree, 'S', 'child', { kind: 'family', familyId: 'F1' });
    expect(prefill.surname).toBe('Vadas');
    expect(prefill.from?.id).toBe('P');
  });

  it("gives a woman's child her own surname when the father is not known", () => {
    expect(prefilledSurname(tree, 'N', 'child', { kind: 'unknown' })).toMatchObject({
      surname: 'Egyed',
    });
    expect(prefilledSurname(tree, 'S', 'child', null).surname).toBe('Sipos');
  });

  it("gives a sibling the father's surname, or the person's own without a father", () => {
    // S's father is X (Sipos); Q has a mother only.
    expect(prefilledSurname(tree, 'S', 'sibling').from?.id).toBe('X');
    expect(prefilledSurname(tree, 'Q', 'sibling')).toMatchObject({ surname: 'Egyed' });
  });
});

describe('"Ki a másik szülő?"', () => {
  it('asks when the person has several families, offering every partner and "nem tudjuk"', () => {
    const question = childQuestion(tree, 'P');
    expect(question.kind).toBe('choose');
    expect(question.preset).toBeNull();
    expect(question.choices.map((choice) => choice.partner?.id ?? null)).toEqual(['S', 'T', null]);
    expect(question.choices.map((choice) => otherParentKey(choice.value))).toEqual([
      'F1',
      'F2',
      'unknown',
    ]);
  });

  it('names the one other parent, and still lets it be changed', () => {
    const question = childQuestion(tree, 'S');
    expect(question.kind).toBe('single');
    expect(question.preset).toEqual({ kind: 'family', familyId: 'F1' });
    expect(question.choices).toHaveLength(2);
  });

  it('says "nem ismert" for a single parent, and asks nothing of somebody without a family', () => {
    expect(childQuestion(tree, 'N')).toMatchObject({ kind: 'single', preset: { kind: 'unknown' } });
    expect(childQuestion(tree, 'L')).toMatchObject({ kind: 'none', preset: { kind: 'unknown' } });
  });

  it('reads an answer back from its key, and refuses one that is not offered', () => {
    const question = childQuestion(tree, 'P');
    expect(otherParentFromKey(question, 'F2')).toEqual({ kind: 'family', familyId: 'F2' });
    expect(otherParentFromKey(question, 'unknown')).toEqual({ kind: 'unknown' });
    expect(otherParentFromKey(question, 'F3')).toBeNull();
    expect(otherParentFromKey(question, '')).toBeNull();
  });

  it('takes somebody else of the tree as the other parent ("Valaki más …")', () => {
    const question = childQuestion(tree, 'L');
    const key = otherParentKey({ kind: 'person', personId: 'X' });
    expect(key).toBe('person:X');
    expect(otherParentFromKey(question, key, tree)).toEqual({ kind: 'person', personId: 'X' });
    expect(pickedParent(tree, key)?.id).toBe('X');
    // Somebody who is not in the tree (any more) is no answer.
    expect(otherParentFromKey(question, 'person:I999', tree)).toBeNull();
    expect(pickedParent(tree, 'unknown')).toBeNull();
    // A mother's child gets the surname of the man chosen as the father.
    expect(prefilledSurname(tree, 'N', 'child', { kind: 'person', personId: 'X' }).surname).toBe(
      'Sipos',
    );
    // An ancestor of the parent chosen cannot be linked as the child.
    expect(
      blockedFor(tree, 'N', 'child', { other: { kind: 'person', personId: 'S' } }).has('X'),
    ).toBe(true);
  });
});

describe('"Ő … szülője is?"', () => {
  it('finds the families in which the person is the only parent', () => {
    expect(
      singleParentFamilies(tree, 'P').map((f) => [f.familyId, f.children.map((c) => c.id)]),
    ).toEqual([['F3', ['C4']]]);
    expect(singleParentFamilies(tree, 'N').map((f) => f.familyId)).toEqual(['FN']);
    expect(singleParentFamilies(tree, 'S')).toEqual([]);
  });
});

describe('who could never be linked', () => {
  it('walks up and down the tree', () => {
    expect([...ancestorsOf(tree, ['P'])].sort()).toEqual(['F', 'G1', 'G2', 'G3', 'G4', 'M', 'P']);
    expect([...descendantsOf(tree, ['F'])].sort()).toEqual(['A', 'C1', 'C2', 'C3', 'C4', 'F', 'P']);
  });

  it('a father: not the person, their brothers and sisters, their descendants, nor a parent already there', () => {
    const blocked = blockedFor(tree, 'C1', 'father');
    for (const id of ['C1', 'C2', 'P', 'S']) expect(blocked.has(id), id).toBe(true);
    expect(blocked.has('L')).toBe(false);
    expect(sexFits('father', tree.persons.get('T')!)).toBe(false);
    expect(sexFits('mother', tree.persons.get('T')!)).toBe(true);
    expect(sexFits('father', tree.persons.get('L')!)).toBe(true);
  });

  it('a child: not an ancestor of either parent, nor a child already there', () => {
    const blocked = blockedFor(tree, 'S', 'child', { other: { kind: 'family', familyId: 'F1' } });
    for (const id of ['S', 'X', 'Y', 'P', 'F', 'G1', 'C1', 'C2'])
      expect(blocked.has(id), id).toBe(true);
    expect(blocked.has('L')).toBe(false);
    expect(blocked.has('Q')).toBe(false);
  });

  it('a spouse: not a partner already, an ancestor or a descendant', () => {
    const blocked = blockedFor(tree, 'P', 'spouse');
    for (const id of ['S', 'T', 'F', 'M', 'C1', 'C4']) expect(blocked.has(id), id).toBe(true);
    expect(blocked.has('L')).toBe(false);
    expect(blocked.has('N')).toBe(false);
  });

  it('a sibling: never two people who both have parents (both-have-parents)', () => {
    const blocked = blockedFor(tree, 'A', 'sibling');
    // A has parents: nobody else with parents can join them.
    for (const id of ['P', 'S', 'Q', 'O', 'F', 'G1']) expect(blocked.has(id), id).toBe(true);
    expect(blocked.has('L')).toBe(false);
    expect(blocked.has('N')).toBe(false);
    // L has none: L joins the family of somebody who has.
    const free = blockedFor(tree, 'L', 'sibling');
    expect(free.has('S')).toBe(false);
    expect(free.has('L')).toBe(true);
  });
});
