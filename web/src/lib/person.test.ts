import { describe, expect, it } from 'vitest';
import { marriageLines } from './person';

describe('the marriages under the spouses', () => {
  it('writes the date of each marriage under its spouse', () => {
    const lines = marriageLines(
      [
        {
          id: 'F1',
          partner: 'I2',
          children: [],
          married: true,
          marriage: { qualifier: 'exact', y: 1938, m: 5, d: 4 },
        },
        {
          id: 'F2',
          partner: 'I3',
          children: [],
          married: true,
          marriage: { qualifier: 'about', y: 1950 },
        },
        { id: 'F3', partner: 'I4', children: [], married: true, marriage: {} },
        { id: 'F4', partner: 'I5', children: [], married: false, marriage: {} },
        { id: 'F5', partner: null, children: ['I6'], married: false, marriage: {} },
      ],
      'hu',
    );
    expect([...lines]).toEqual([
      ['I2', 'Házasságkötés: 1938.\u00a0május\u00a04.'],
      ['I3', 'Házasságkötés: 1950\u00a0körül'],
    ]);
    expect(
      marriageLines(
        [{ id: 'F1', partner: 'I2', children: [], married: true, marriage: { y: 1938, m: 5 } }],
        'en',
      ).get('I2'),
    ).toBe('Married: May\u00a01938');
  });

  it('keeps the date on one line, so that it never breaks after the year', () => {
    const line = marriageLines(
      [
        {
          id: 'F1',
          partner: 'I2',
          children: [],
          married: true,
          marriage: { qualifier: 'exact', y: 1985, m: 8, d: 24 },
        },
      ],
      'hu',
    ).get('I2');
    // The only ordinary space is the one after the label.
    expect(line?.split(' ')).toEqual(['Házasságkötés:', '1985.\u00a0augusztus\u00a024.']);
  });

  it('has nothing without families', () => {
    expect(marriageLines(undefined, 'hu').size).toBe(0);
  });
});
