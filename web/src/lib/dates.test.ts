import { describe, expect, it } from 'vitest';
import type { ApiDate } from './api';
import { DAGGER, formatDate, formatMoment } from './dates';

/** Every precision and qualifier the API can send, with what each language writes. */
const CASES: [ApiDate, string, string][] = [
  [{ qualifier: 'exact', y: 1946, m: 3, d: 3 }, '1946. március 3.', '3 March 1946'],
  [{ y: 1946, m: 3, d: 3 }, '1946. március 3.', '3 March 1946'],
  [{ qualifier: 'exact', y: 1946, m: 3 }, '1946. március', 'March 1946'],
  [{ qualifier: 'exact', y: 1946 }, '1946', '1946'],
  [{ qualifier: 'about', y: 1946 }, '1946 körül', 'about 1946'],
  [{ qualifier: 'about', y: 1946, m: 3 }, '1946. március körül', 'about March 1946'],
  [{ qualifier: 'about', y: 1946, m: 3, d: 3 }, '1946. március 3. körül', 'about 3 March 1946'],
  [{ qualifier: 'before', y: 1930 }, '1930 előtt', 'before 1930'],
  [
    { qualifier: 'before', y: 1930, m: 12, d: 24 },
    '1930. december 24. előtt',
    'before 24 December 1930',
  ],
  [{ qualifier: 'after', y: 2000, m: 12 }, '2000. december után', 'after December 2000'],
  [{ qualifier: 'after', y: 2000 }, '2000 után', 'after 2000'],
  [{ y: 812 }, '812', '812'],
];

/** Dates another program wrote (`{text}`), in the forms of GEDCOM 5.5.1. */
const TEXTS: [string, string, string][] = [
  ['BET 1900 AND 1905', '1900 és 1905 között', 'between 1900 and 1905'],
  [
    'BET 3 MAR 1900 AND APR 1901',
    '1900. március 3. és 1901. április között',
    'between 3 March 1900 and April 1901',
  ],
  ['bet 1900 and 1905', '1900 és 1905 között', 'between 1900 and 1905'],
  ['FROM 1940 TO 1945', '1940 – 1945', 'from 1940 to 1945'],
  ['FROM 1940', '1940 – …', 'from 1940'],
  ['TO 1945', '… – 1945', 'until 1945'],
  ['INT 1946 (húsvét után)', '1946 (húsvét után)', '1946 (húsvét után)'],
  ['INT ABT MAR 1946 ()', '1946. március körül', 'about March 1946'],
  ['(a háború alatt)', 'a háború alatt', 'a háború alatt'],
  ['Abt. 3 Mar. 1946', '1946. március 3. körül', 'about 3 March 1946'],
  ['EST 1890', '1890 körül', 'about 1890'],
  ['@#DGREGORIAN@ 5 JUN 1890', '1890. június 5.', '5 June 1890'],
  // Not written out: another calendar, a double year, a range in a range, free text.
  ['@#DJULIAN@ 5 JUN 1690', '@#DJULIAN@ 5 JUN 1690', '@#DJULIAN@ 5 JUN 1690'],
  ['1700/01', '1700/01', '1700/01'],
  ['BET ABT 1900 AND 1905', 'BET ABT 1900 AND 1905', 'BET ABT 1900 AND 1905'],
  ['BET 1900', 'BET 1900', 'BET 1900'],
  ['karácsony táján', 'karácsony táján', 'karácsony táján'],
];

describe('dates in words', () => {
  it.each(CASES)('writes %j as "%s" and "%s"', (date, hu, en) => {
    expect(formatDate(date, 'hu')).toBe(hu);
    expect(formatDate(date, 'en')).toBe(en);
  });

  it.each(TEXTS)('writes the GEDCOM date "%s" as "%s" and "%s"', (text, hu, en) => {
    expect(formatDate({ text }, 'hu')).toBe(hu);
    expect(formatDate({ text }, 'en')).toBe(en);
  });

  it('writes nothing for no date', () => {
    expect(formatDate({}, 'hu')).toBe('');
    expect(formatDate({ text: '  ' }, 'hu')).toBe('');
    expect(formatDate(null, 'en')).toBe('');
    expect(formatDate(undefined, 'en')).toBe('');
  });

  it('leaves out a month or day it cannot name', () => {
    expect(formatDate({ y: 1946, m: 13, d: 3 }, 'hu')).toBe('1946');
    expect(formatDate({ y: 1946, d: 3 }, 'en')).toBe('1946');
  });
});

describe('the time of the last change', () => {
  // The browser's own time zone: these are local times.
  const now = new Date(2026, 11, 13, 15, 30);
  const at = (y: number, m: number, d: number, h: number, min: number) =>
    new Date(y, m - 1, d, h, min).toISOString();

  it('says today and yesterday in words', () => {
    expect(formatMoment(at(2026, 12, 13, 10, 42), 'hu', now)).toBe('ma 10:42');
    expect(formatMoment(at(2026, 12, 13, 9, 5), 'en', now)).toBe('today 9:05');
    expect(formatMoment(at(2026, 12, 12, 18, 5), 'hu', now)).toBe('tegnap 18:05');
    expect(formatMoment(at(2026, 12, 12, 0, 0), 'en', now)).toBe('yesterday 0:00');
  });

  it('gives the date before that', () => {
    expect(formatMoment(at(2026, 12, 11, 9, 5), 'hu', now)).toBe('2026. december 11. 9:05');
    expect(formatMoment(at(2025, 1, 2, 23, 59), 'en', now)).toBe('2 January 2025, 23:59');
  });

  it('crosses the turn of a month', () => {
    const first = new Date(2027, 0, 1, 8, 0);
    expect(formatMoment(at(2026, 12, 31, 22, 15), 'hu', first)).toBe('tegnap 22:15');
  });

  it('writes nothing for a time it cannot read', () => {
    expect(formatMoment('nem idő', 'hu', now)).toBe('');
  });
});

describe('the dagger of a death date', () => {
  it('stands against the date, inside the words of a qualifier', () => {
    expect(formatDate({ qualifier: 'exact', y: 1999, m: 3, d: 3 }, 'hu', DAGGER)).toBe(
      '†1999. március 3.',
    );
    expect(formatDate({ qualifier: 'exact', y: 1999, m: 3, d: 3 }, 'en', DAGGER)).toBe(
      '†3 March 1999',
    );
    expect(formatDate({ qualifier: 'after', y: 2000 }, 'hu', DAGGER)).toBe('†2000 után');
    expect(formatDate({ qualifier: 'after', y: 2000 }, 'en', DAGGER)).toBe('after †2000');
    expect(formatDate({ qualifier: 'about', y: 1946 }, 'en', DAGGER)).toBe('about †1946');
    expect(formatDate({ text: 'ABT 1946' }, 'en', DAGGER)).toBe('about †1946');
  });

  it('is left out of a range or a phrase', () => {
    expect(formatDate({ text: 'BET 1900 AND 1905' }, 'hu', DAGGER)).toBe('1900 és 1905 között');
    expect(formatDate({ text: '(a háború alatt)' }, 'hu', DAGGER)).toBe('a háború alatt');
  });
});
