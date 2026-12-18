import { describe, expect, it } from 'vitest';
import { indexViewModel, type Family, type Person, type TreeIndex } from '../tree/model';
import {
  bornTooLongAgo,
  latestBirth,
  livingDefault,
  newRelativeLatestBirth,
  type LifetimeContext,
} from './lifetime';
import type { Relation } from './relations';

/** A fixed "today": the boundary year is 2026 - 110 = 1916 (not deceased), 1915 is. */
const YEAR = 2026;

interface Dates {
  born?: number;
  died?: number;
}

/** A small invented tree from lines "child of family", "partner in family". */
function tree(
  people: Record<string, Dates & { famc?: string[]; fams?: string[] }>,
  families: Record<
    string,
    { partners?: [string | null, string | null]; children?: string[]; married?: number }
  >,
): TreeIndex {
  const persons: Person[] = Object.entries(people).map(([id, p]) => ({
    id,
    uid: `uid-${id}`,
    names: [{ type: 'birth', given: id, surname: 'Bakonyi' }],
    sex: 'U',
    birthYear: p.born ?? null,
    deathYear: p.died ?? null,
    deceased: p.died !== undefined,
    photo: null,
    famc: p.famc ?? [],
    fams: p.fams ?? [],
  }));
  const fams: Family[] = Object.entries(families).map(([id, f]) => ({
    id,
    partners: f.partners ?? [null, null],
    children: f.children ?? [],
    marrYear: f.married ?? null,
  }));
  return indexViewModel({ rev: 1, persons, families: fams });
}

/** The form's first answer for a new relative of `of`. */
function deceased(
  index: TreeIndex,
  of: string,
  relation: Relation,
  context: LifetimeContext = {},
  typed: number | null = null,
): boolean {
  return livingDefault(newRelativeLatestBirth(index, of, relation, context), typed, YEAR).deceased;
}

/** One person alone with these dates. */
const alone = (dates: Dates) => tree({ P: dates }, {});

/** P is the only child of a family with partner Q (Q's dates given), P undated unless given. */
function withParent(parent: Dates, child: Dates = {}): TreeIndex {
  return tree(
    { Q: { ...parent, fams: ['F1'] }, P: { ...child, famc: ['F1'] } },
    { F1: { partners: ['Q', null], children: ['P'] } },
  );
}

/** A line of undated people P → C1 → C2 → … → Cn, the last one born in `born`. */
function line(generations: number, born: number): TreeIndex {
  const people: Record<string, Dates & { famc?: string[]; fams?: string[] }> = {};
  const families: Record<string, { partners: [string, null]; children: string[] }> = {};
  const ids = ['P', ...Array.from({ length: generations }, (_, i) => `C${i + 1}`)];
  ids.forEach((id, i) => {
    const next = ids[i + 1];
    people[id] = {
      ...(i === ids.length - 1 ? { born } : {}),
      ...(i > 0 ? { famc: [`F${i}`] } : {}),
      ...(next ? { fams: [`F${i + 1}`] } : {}),
    };
    if (next) families[`F${i + 1}`] = { partners: [id, null], children: [next] };
  });
  return tree(people, families);
}

describe('the server’s rule, more than 110 years', () => {
  it('counts the year exactly 110 years back as not deceased', () => {
    expect(bornTooLongAgo(1916, YEAR)).toBe(false);
    expect(bornTooLongAgo(1915, YEAR)).toBe(true);
    expect(bornTooLongAgo(2000, YEAR)).toBe(false);
  });
});

describe('the latest birth of a person of the tree', () => {
  it('is their own birth year, else their death, a marriage or a child', () => {
    expect(latestBirth(alone({ born: 1900, died: 1950 }), 'P')).toBe(1900);
    expect(latestBirth(alone({ died: 1950 }), 'P')).toBe(1950);
    expect(latestBirth(alone({}), 'P')).toBeNull();
    expect(latestBirth(alone({}), 'nobody')).toBeNull();
    const married = tree({ P: { fams: ['F1'] } }, { F1: { partners: ['P', null], married: 1900 } });
    expect(latestBirth(married, 'P')).toBe(1888);
    // Two steps down: a grandchild born 1905.
    expect(latestBirth(line(2, 1905), 'P')).toBe(1881);
    // A child with its own birth year is not looked through further.
    const dated = tree(
      {
        P: { fams: ['F1'] },
        C: { born: 1950, famc: ['F1'], fams: ['F2'] },
        G: { born: 1900, famc: ['F2'] },
      },
      {
        F1: { partners: ['P', null], children: ['C'] },
        F2: { partners: ['C', null], children: ['G'] },
      },
    );
    expect(latestBirth(dated, 'P')).toBe(1938);
  });

  it('takes the earliest of everything it finds', () => {
    const index = tree(
      {
        P: { died: 1930, fams: ['F1'] },
        A: { born: 1880, famc: ['F1'] },
        B: { born: 1870, famc: ['F1'] },
      },
      { F1: { partners: ['P', null], children: ['A', 'B'], married: 1875 } },
    );
    expect(latestBirth(index, 'P')).toBe(1858);
  });

  it('ends on a loop in the family links', () => {
    // A damaged tree: P is the child of their own child.
    const index = tree(
      { P: { famc: ['F2'], fams: ['F1'] }, C: { famc: ['F1'], fams: ['F2'] } },
      {
        F1: { partners: ['P', null], children: ['C'] },
        F2: { partners: ['C', null], children: ['P'] },
      },
    );
    expect(latestBirth(index, 'P')).toBeNull();
    expect(deceased(index, 'P', 'father')).toBe(false);
  });

  it('looks down at most six generations', () => {
    expect(latestBirth(line(6, 1950), 'P')).toBe(1950 - 72);
    expect(latestBirth(line(7, 1900), 'P')).toBeNull();
    // Without the limit this would be a parent born before 1804.
    expect(deceased(line(7, 1900), 'P', 'father')).toBe(false);
    expect(deceased(line(6, 1900), 'P', 'father')).toBe(true);
  });
});

describe('the first answer for a new relative', () => {
  const cases: [string, TreeIndex, Relation, boolean, LifetimeContext?][] = [
    ['parent of someone born 1851', alone({ born: 1851 }), 'father', true],
    ['parent of someone undated whose child was born 1905', line(1, 1905), 'mother', true],
    ['parent of someone born 1990', alone({ born: 1990 }), 'father', false],
    // 1928 - 12 = 1916: exactly 110 years, not deceased; 1927 - 12 = 1915 is.
    ['parent of someone born 1928', alone({ born: 1928 }), 'father', false],
    ['parent of someone born 1927', alone({ born: 1927 }), 'father', true],
    ['child of someone born 1812', alone({ born: 1812 }), 'child', true],
    ['child of someone born 1950', alone({ born: 1950 }), 'child', false],
    // 1846 + 70 = 1916 / 1845 + 70 = 1915.
    ['child of someone born 1846', alone({ born: 1846 }), 'child', false],
    ['child of someone born 1845', alone({ born: 1845 }), 'child', true],
    ['child of a parent who died in 1890', alone({ died: 1890 }), 'child', true],
    ['child of a parent who died in 1960', alone({ died: 1960 }), 'child', false],
    ['spouse of someone born 1860', alone({ born: 1860 }), 'spouse', true],
    ['spouse of someone born 1890', alone({ born: 1890 }), 'spouse', false],
    // 1876 + 40 = 1916 / 1875 + 40 = 1915.
    ['spouse of someone born 1876', alone({ born: 1876 }), 'spouse', false],
    ['spouse of someone born 1875', alone({ born: 1875 }), 'spouse', true],
    ['sibling of someone born 1860', alone({ born: 1860 }), 'sibling', true],
    ['sibling of someone born 1950', alone({ born: 1950 }), 'sibling', false],
    ['sibling, undated, whose parent died in 1880', withParent({ died: 1880 }), 'sibling', true],
    ['sibling, undated, whose parent was born 1830', withParent({ born: 1830 }), 'sibling', true],
    ['sibling, undated, whose parent was born 1920', withParent({ born: 1920 }), 'sibling', false],
    ['anybody of someone without any date', alone({}), 'father', false],
    ['a child of someone without any date', alone({}), 'child', false],
    ['a spouse of someone without any date', alone({}), 'spouse', false],
    ['a sibling of someone without any date', alone({}), 'sibling', false],
  ];
  it.each(cases)('%s', (_, index, relation, expected, context) => {
    expect(deceased(index, 'P', relation, context ?? {})).toBe(expected);
  });

  it('a parent is also older than the other children of the family they join', () => {
    const index = tree(
      {
        P: { famc: ['F1'] },
        B: { born: 1880, famc: ['F1'] },
      },
      { F1: { partners: [null, null], children: ['P', 'B'] } },
    );
    expect(newRelativeLatestBirth(index, 'P', 'mother')).toBe(1868);
    expect(deceased(index, 'P', 'mother')).toBe(true);
  });

  it('a child also follows the other parent chosen', () => {
    const index = tree(
      {
        P: { born: 1960, fams: ['F1'] },
        S: { died: 1880, fams: ['F1'] },
        R: { born: 1950 },
      },
      { F1: { partners: ['P', 'S'], children: [] } },
    );
    expect(deceased(index, 'P', 'child')).toBe(false);
    expect(deceased(index, 'P', 'child', { other: { kind: 'unknown' } })).toBe(false);
    expect(deceased(index, 'P', 'child', { other: { kind: 'family', familyId: 'F1' } })).toBe(true);
    expect(deceased(index, 'P', 'child', { other: { kind: 'person', personId: 'R' } })).toBe(false);
    expect(
      newRelativeLatestBirth(index, 'P', 'child', { other: { kind: 'family', familyId: 'F1' } }),
    ).toBe(1881);
  });

  it('a spouse who is also the parent of the person’s children is older than they are', () => {
    const index = tree(
      { P: { fams: ['F1'] }, C: { born: 1890, famc: ['F1'] } },
      { F1: { partners: ['P', null], children: ['C'] } },
    );
    // P's own latest birth already says 1878, so the spouse is at most 1918.
    expect(newRelativeLatestBirth(index, 'P', 'spouse')).toBe(1918);
    expect(deceased(index, 'P', 'spouse')).toBe(false);
    expect(deceased(index, 'P', 'spouse', { joins: 'no' })).toBe(false);
    expect(newRelativeLatestBirth(index, 'P', 'spouse', { joins: 'F1' })).toBe(1878);
    expect(deceased(index, 'P', 'spouse', { joins: 'F1' })).toBe(true);
  });

  it('knows nothing of somebody who is not in the tree', () => {
    expect(newRelativeLatestBirth(alone({ born: 1800 }), 'nobody', 'father')).toBeNull();
  });
});

describe('a birth year typed', () => {
  it('decides instead of the tree, in both directions', () => {
    const old = alone({ born: 1851 });
    expect(deceased(old, 'P', 'father')).toBe(true);
    expect(deceased(old, 'P', 'father', {}, 1990)).toBe(false);
    const young = alone({ born: 1990 });
    expect(deceased(young, 'P', 'father')).toBe(false);
    expect(deceased(young, 'P', 'father', {}, 1890)).toBe(true);
    expect(livingDefault(null, 1916, YEAR)).toEqual({ deceased: false, reason: 'typed' });
    expect(livingDefault(null, 1915, YEAR)).toEqual({ deceased: true, reason: 'typed' });
  });

  it('says where the answer comes from', () => {
    expect(livingDefault(1800, null, YEAR)).toEqual({ deceased: true, reason: 'tree' });
    expect(livingDefault(2000, null, YEAR)).toEqual({ deceased: false, reason: 'tree' });
    expect(livingDefault(null, null, YEAR)).toEqual({ deceased: false, reason: 'none' });
  });
});
