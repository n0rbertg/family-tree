import { describe, expect, it } from 'vitest';
import { sampleTree } from '../tree/testing';
import { bearsName, relativesIn, sameNameRelatives } from './twins';

const tree = sampleTree();
const ids = (people: { id: string }[]) => people.map((p) => p.id).sort();

describe('relatives of the same name', () => {
  it('are looked for among the relatives of that relation only', () => {
    expect(ids(relativesIn(tree, 'P', 'child'))).toEqual(['C1', 'C2', 'C3', 'C4']);
    expect(ids(relativesIn(tree, 'P', 'spouse'))).toEqual(['S', 'T']);
    expect(ids(relativesIn(tree, 'P', 'sibling'))).toEqual(['A']);
    expect(ids(relativesIn(tree, 'P', 'father'))).toEqual(['F']);
    expect(ids(relativesIn(tree, 'P', 'mother'))).toEqual(['M']);
    expect(relativesIn(tree, 'nobody', 'child')).toEqual([]);
    expect(relativesIn(tree, 'L', 'sibling')).toEqual([]);
  });

  it('match the name typed whatever the accents, the letter case and the order of the names', () => {
    // Vadas Zalán is a child of Vadas Botond.
    for (const [surname, given] of [
      ['Vadas', 'Zalán'],
      ['vadas', 'zalan'],
      ['  VADAS ', 'Zalan'],
      ['Zalán', 'Vadas'],
      ['', 'Vadas Zalán'],
      ['Zalán Vadas', ''],
    ] as const) {
      expect(
        ids(sameNameRelatives(tree, 'P', 'child', { surname, given })),
        `${surname}|${given}`,
      ).toEqual(['C2']);
    }
  });

  it('are not somebody whose name only begins the same, nor a relative of another relation', () => {
    expect(sameNameRelatives(tree, 'P', 'child', { surname: 'Vadas', given: 'Zal' })).toEqual([]);
    expect(
      sameNameRelatives(tree, 'P', 'child', { surname: 'Vadas', given: 'Zalán Ödön' }),
    ).toEqual([]);
    expect(sameNameRelatives(tree, 'P', 'child', { surname: 'Vadas', given: '' })).toEqual([]);
    expect(sameNameRelatives(tree, 'P', 'child', { surname: '', given: '' })).toEqual([]);
    // Vadas Emese is his sister, not his child.
    expect(sameNameRelatives(tree, 'P', 'child', { surname: 'Vadas', given: 'Emese' })).toEqual([]);
    expect(
      ids(sameNameRelatives(tree, 'P', 'sibling', { surname: 'Vadas', given: 'Emese' })),
    ).toEqual(['A']);
    expect(
      ids(sameNameRelatives(tree, 'P', 'spouse', { surname: 'Major', given: 'Zsófia' })),
    ).toEqual(['T']);
    expect(
      ids(sameNameRelatives(tree, 'P', 'father', { surname: 'Vadas', given: 'Ambrus' })),
    ).toEqual(['F']);
    // A mother is not a father.
    expect(sameNameRelatives(tree, 'P', 'father', { surname: 'Halmos', given: 'Piroska' })).toEqual(
      [],
    );
  });

  it('count a name written as one free text', () => {
    const person = {
      ...tree.persons.get('C2')!,
      names: [{ type: 'birth', full: 'Vadas Zalán' }],
    };
    expect(bearsName(person, 'Vadas', 'Zalán')).toBe(true);
    expect(bearsName(person, 'Zalán', 'Vadas')).toBe(true);
    expect(bearsName(person, 'Vadas', 'Zoltán')).toBe(false);
  });
});
