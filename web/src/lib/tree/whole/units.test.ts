// The order of a unit's families (units.ts, arrangeFamilies): where the line
// to each family's children starts, left to right.
import { describe, expect, it } from 'vitest';
import { indexViewModel, type ViewModel } from '../model';
import { family } from './testing';
import { buildUnits } from './units';

function permutations<T>(items: readonly T[]): T[][] {
  if (items.length <= 1) return [[...items]];
  return items.flatMap((item, i) =>
    permutations([...items.slice(0, i), ...items.slice(i + 1)]).map((rest) => [item, ...rest]),
  );
}

/** The families of the unit of `person`, for every order of the record's families. */
function familiesInEveryOrder(model: ViewModel, person: string): string[][] {
  return permutations(model.families).map((families) => {
    const graph = buildUnits(indexViewModel({ ...model, families }));
    return graph.units[graph.unitOf.get(person)!]!.families;
  });
}

describe('whole-tree layout: the order of a unit’s families', () => {
  // I3 had two children alone (F5, F7) and one with I2 (F6), who has a son
  // with I1 (F1). I3 stands left of I1 and I2; F5 and F7 start at his card,
  // F6 at his card too, on the side that faces I2.
  const persons = [
    ['I1', 'M', 1900],
    ['I2', 'F', 1902],
    ['I3', 'M', 1901],
    ['I4', 'M', 1925],
    ['I5', 'F', 1926],
    ['I6', 'M', 1930],
    ['I7', 'F', 1935],
  ] as const;
  const withCouple = family(persons, [
    ['F1', 'I1', 'I2', ['I4']],
    ['F5', 'I3', null, ['I5']],
    ['F6', 'I3', 'I2', ['I6']],
    ['F7', 'I3', null, ['I7']],
  ]);
  const withoutCouple = family(
    persons.filter(([id]) => id !== 'I6'),
    [
      ['F1', 'I1', 'I2', ['I4']],
      ['F5', 'I3', null, ['I5']],
      ['F7', 'I3', null, ['I7']],
    ],
  );

  it('is one order whatever the order of the record', () => {
    // Newest first for families of one parent on the left and oldest first
    // for the others made a ring (F5 < F6, F6 < F7, F7 < F5), so the result
    // depended on the order the families came in.
    const orders = familiesInEveryOrder(withCouple, 'I3');
    expect(new Set(orders.map((order) => order.join()))).toEqual(new Set(['F7,F5,F6,F1']));
  });

  it('keeps a man’s families of one parent in their order with and without a couple beside them', () => {
    // On the left side the one recorded first stands nearest his partners:
    // F7 before F5, whether F6 is there or not (without it he is a unit of
    // his own).
    expect(new Set(familiesInEveryOrder(withoutCouple, 'I3').map((o) => o.join()))).toEqual(
      new Set(['F7,F5']),
    );
  });
});
