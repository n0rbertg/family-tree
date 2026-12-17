import { describe, expect, it } from 'vitest';
import { sampleTree } from '../tree/testing';
import { relationRows, removalSentences } from './relationships';
import { listNames, aboutPerson } from './words';

const tree = sampleTree();
const strip = (text: string) => text.replace(/[⁨⁩]/g, '');

describe('the rows of "Kapcsolatok módosítása"', () => {
  it('lists parents, spouses, children and siblings, each with who leaves which family', () => {
    const rows = relationRows(tree, 'P');
    expect(rows.map((row) => `${row.kind} ${row.familyId} ${row.leaver}`)).toEqual([
      'parents FP P',
      'spouse F1 S',
      'spouse F2 T',
      'child F1 C1',
      'child F1 C2',
      'child F2 C3',
      'child F3 C4',
      'sibling FP A',
    ]);
    const spouse = rows.find((row) => row.kind === 'spouse' && row.leaver === 'S');
    expect(spouse?.children.map((child) => child.id)).toEqual(['C1', 'C2']);
  });

  it('has no row of parents for a group of siblings without parents', () => {
    expect(relationRows(tree, 'O').map((row) => `${row.kind} ${row.leaver}`)).toEqual([
      'sibling O2',
    ]);
    expect(relationRows(tree, 'L')).toEqual([]);
  });

  it('says what a removal means and that nobody is deleted', () => {
    const rows = relationRows(tree, 'P');
    const person = tree.persons.get('P')!;
    const spouse = rows.find((row) => row.kind === 'spouse' && row.leaver === 'S')!;
    expect(removalSentences(spouse, person, 'hu').map(strip)).toEqual([
      'Sipos Villő ezután nem szerepel Vadas Botond házastársaként.',
      'A közös gyermekeik (Vadas Kincső és Vadas Zalán) ezután csak Vadas Botond gyermekeiként szerepelnek.',
      'Senki sem kerül le a családfáról. Ha meggondolja magát, a Visszavonás gombbal visszaállíthatja a kapcsolatot.',
    ]);
    const parents = rows.find((row) => row.kind === 'parents')!;
    expect(strip(removalSentences(parents, person, 'hu')[0]!)).toBe(
      'Vadas Botond ezután nem szerepel Vadas Ambrus és Halmos Piroska gyermekeként.',
    );
    const child = rows.find((row) => row.leaver === 'C4')!;
    expect(strip(removalSentences(child, person, 'en')[0]!)).toBe(
      'Lenke Vadas will no longer be recorded as a child of Botond Vadas.',
    );
    const sibling = rows.find((row) => row.kind === 'sibling')!;
    expect(removalSentences(sibling, person, 'hu').map(strip).slice(0, 2)).toEqual([
      'Vadas Emese ezután nem szerepel Vadas Botond testvéreként.',
      'Így ezután Vadas Ambrus és Halmos Piroska gyermekeként sem szerepel.',
    ]);
  });

  it('says one child in the singular', () => {
    const person = tree.persons.get('P')!;
    const spouse = relationRows(tree, 'P').find((row) => row.kind === 'spouse')!;
    const one = { ...spouse, children: spouse.children.slice(0, 1) };
    expect(strip(removalSentences(one, person, 'hu')[1]!)).toBe(
      'A közös gyermekük (Vadas Kincső) ezután csak Vadas Botond gyermekeként szerepel.',
    );
    expect(strip(removalSentences(one, person, 'en')[1]!)).toBe(
      'Their child (Kincső Vadas) will then be recorded as a child of Botond Vadas only.',
    );
  });
});

describe('names in sentences', () => {
  it('joins names the way each language does, every name set apart', () => {
    const [a, b, c] = ['C1', 'C2', 'C3'].map((id) => tree.persons.get(id)!) as [
      NonNullable<ReturnType<typeof tree.persons.get>>,
      NonNullable<ReturnType<typeof tree.persons.get>>,
      NonNullable<ReturnType<typeof tree.persons.get>>,
    ];
    expect(strip(listNames([a], 'hu'))).toBe('Vadas Kincső');
    expect(strip(listNames([a, b, c], 'hu'))).toBe('Vadas Kincső, Vadas Zalán és Vadas Soma');
    expect(strip(listNames([a, b], 'en'))).toBe('Kincső Vadas and Zalán Vadas');
    expect(listNames([a], 'hu')).toBe('⁨Vadas Kincső⁩');
  });

  it('tells a suggestion apart by the parents, one parent, or the spouse', () => {
    expect(strip(aboutPerson(tree, tree.persons.get('C1')!, 'hu') ?? '')).toBe(
      'Szülei: Vadas Botond és Sipos Villő',
    );
    expect(strip(aboutPerson(tree, tree.persons.get('Q')!, 'hu') ?? '')).toBe(
      'Szülője: Egyed Rozina',
    );
    expect(strip(aboutPerson(tree, tree.persons.get('T')!, 'hu') ?? '')).toBe(
      'Házastársa: Vadas Botond',
    );
    expect(aboutPerson(tree, tree.persons.get('L')!, 'hu')).toBeNull();
  });
});
