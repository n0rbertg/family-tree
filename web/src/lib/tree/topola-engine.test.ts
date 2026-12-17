// Golden rules of a layout, whatever the engine: nobody overlaps, the focus
// person sits at the origin, generations are rows, lines end on cards.
import { describe, expect, it } from 'vitest';
import {
  cardMetrics,
  fitLabelCard,
  fitPersonCard,
  fixedMeasurer,
  unknownCardSize,
} from './card-metrics';
import type { Box, CardSubject, LayoutOptions, Link, PersonBox, Size, TreeLayout } from './engine';
import { indexViewModel, type Person, type Sex, type TreeIndex } from './model';
import { sampleTree } from './testing';
import { siblingsOf, topolaEngine } from './topola-engine';
import { hiddenCards, homeTransform, type Transform, type Viewport } from './viewport';

function options(overrides: Partial<LayoutOptions> = {}): LayoutOptions {
  const textScale = overrides.textScale ?? 1;
  const metrics = cardMetrics({ textScale, viewportWidth: 1280 });
  const cardSize = (subject: CardSubject): Size => {
    if (subject.kind === 'person') {
      return fitPersonCard(subject.person, 'hu', 'Ismeretlen', metrics, fixedMeasurer);
    }
    if (subject.kind === 'ghost') return fitLabelCard('+ Apa hozzáadása', metrics, fixedMeasurer);
    return unknownCardSize(metrics);
  };
  return {
    generationsUp: 2,
    generationsDown: 2,
    cardSize,
    textScale,
    ghostParents: true,
    partnerAncestors: false,
    siblings: true,
    ...overrides,
  };
}

function overlapping(boxes: readonly Box[]): string[] {
  const pairs: string[] = [];
  boxes.forEach((a, i) => {
    for (const b of boxes.slice(i + 1)) {
      const x = Math.min(a.x + a.width, b.x + b.width) - Math.max(a.x, b.x);
      const y = Math.min(a.y + a.height, b.y + b.height) - Math.max(a.y, b.y);
      if (x > 0.01 && y > 0.01) pairs.push(`${a.key} / ${b.key}`);
    }
  });
  return pairs;
}

/** Lines that run through a card (their ends may touch one). */
function linesThroughCards(layout: TreeLayout): string[] {
  const found: string[] = [];
  for (const link of layout.links) {
    link.points.slice(1).forEach((to, i) => {
      const from = link.points[i]!;
      for (const card of layout.boxes) {
        const x0 = Math.max(Math.min(from.x, to.x), card.x + 1);
        const x1 = Math.min(Math.max(from.x, to.x), card.x + card.width - 1);
        const y0 = Math.max(Math.min(from.y, to.y), card.y + 1);
        const y1 = Math.min(Math.max(from.y, to.y), card.y + card.height - 1);
        if (x0 <= x1 && y0 <= y1) found.push(`${link.key} through ${card.key}`);
      }
    });
  }
  return found;
}

function people(layout: TreeLayout): PersonBox[] {
  return layout.boxes.filter((box): box is PersonBox => box.kind === 'person');
}

function ids(layout: TreeLayout, generation: number): string[] {
  return people(layout)
    .filter((box) => box.generation === generation)
    .sort((a, b) => a.x - b.x)
    .map((box) => box.personId);
}

const tree = sampleTree();
const everybody = [...tree.persons.keys()];

describe('topola engine', () => {
  it('puts the focus person at the origin and overlaps nobody, for every person', () => {
    for (const textScale of [1, 1.25]) {
      for (const focusId of everybody) {
        const layout = topolaEngine.layout(
          tree,
          focusId,
          options({ textScale, generationsUp: 4, generationsDown: 4 }),
        );
        const focus = people(layout).filter((box) => box.focus);
        expect(
          focus.map((box) => box.personId),
          focusId,
        ).toEqual([focusId]);
        const own = focus[0];
        expect(own && own.x + own.width / 2, focusId).toBeCloseTo(0, 6);
        expect(own && own.y + own.height / 2, focusId).toBeCloseTo(0, 6);
        expect(overlapping(layout.boxes), focusId).toEqual([]);
        expect(layout.problems, focusId).toEqual([]);
        expect(new Set(layout.boxes.map((box) => box.key)).size).toBe(layout.boxes.length);
        expect(new Set(layout.links.map((link) => link.key)).size).toBe(layout.links.length);
      }
    }
  });

  it('draws generations as rows: one y per generation, ancestors above', () => {
    const layout = topolaEngine.layout(tree, 'P', options());
    const rows = new Map<number, Set<number>>();
    for (const box of layout.boxes) {
      const centre = Math.round((box.y + box.height / 2) * 100) / 100;
      rows.set(box.generation, (rows.get(box.generation) ?? new Set()).add(centre));
    }
    const centres = [...rows.entries()].sort((a, b) => a[0] - b[0]);
    for (const [, ys] of centres) expect(ys.size).toBe(1);
    const ordered = centres.map(([, ys]) => [...ys][0] ?? 0);
    expect(ordered).toEqual([...ordered].sort((a, b) => a - b));
    expect(centres.map(([generation]) => generation)).toEqual([-2, -1, 0, 1]);
  });

  it('shows ancestors, partners and descendants of the focus person, and no in-laws by default', () => {
    const layout = topolaEngine.layout(tree, 'P', options());
    expect(ids(layout, -2)).toEqual(['G1', 'G2', 'G3', 'G4']);
    expect(ids(layout, -1)).toEqual(['F', 'M']);
    // The person once, between the first partner and the later ones; the
    // elder sister alone beside them.
    expect(ids(layout, 0)).toEqual(['A', 'S', 'P', 'T']);
    expect(ids(layout, 1).sort()).toEqual(['C1', 'C2', 'C3', 'C4']);
    expect(people(layout).every((box) => box.copies === 1)).toBe(true);
    // The third family has no partner on record: a placeholder, not a person.
    expect(layout.boxes.filter((box) => box.kind === 'unknown').map((box) => box.familyId)).toEqual(
      ['F3'],
    );
    expect(layout.links.filter((link) => link.kind === 'remarriage').length).toBe(2);

    const withInLaws = topolaEngine.layout(tree, 'S', options({ partnerAncestors: true }));
    expect(ids(withInLaws, -1)).toEqual(['X', 'Y', 'F', 'M']);
    const without = topolaEngine.layout(tree, 'S', options());
    expect(ids(without, -1)).toEqual(['X', 'Y']);
  });

  it('respects the number of generations', () => {
    const one = topolaEngine.layout(tree, 'P', options({ generationsUp: 1, generationsDown: 0 }));
    expect([...new Set(one.boxes.map((box) => box.generation))].sort()).toEqual([-1, 0]);
    const none = topolaEngine.layout(tree, 'P', options({ generationsUp: 0, generationsDown: 0 }));
    expect([...new Set(none.boxes.map((box) => box.generation))]).toEqual([0]);
  });

  it('adds ghost cards for the missing parents of the focus person only', () => {
    const ghosts = (focusId: string, ghostParents = true) =>
      topolaEngine
        .layout(tree, focusId, options({ ghostParents }))
        .boxes.flatMap((box) => (box.kind === 'ghost' ? [box] : []))
        .sort((a, b) => a.x - b.x)
        .map((box) => `${box.ghost} of ${box.childId} in ${box.familyId ?? 'a new family'}`);

    // Nobody's child: both parents, no family yet.
    expect(ghosts('L')).toEqual(['father of L in a new family', 'mother of L in a new family']);
    // A parent family without parents (siblings with unknown parents).
    expect(ghosts('O')).toEqual(['father of O in FO', 'mother of O in FO']);
    // A single mother: the father is missing.
    expect(ghosts('Q')).toEqual(['father of Q in FN']);
    // Both parents known: no ghost. The parents' own missing parents get none either.
    expect(ghosts('P')).toEqual([]);
    expect(ghosts('C1')).toEqual([]);
    expect(ghosts('L', false)).toEqual([]);

    const layout = topolaEngine.layout(tree, 'Q', options());
    expect(layout.boxes.every((box) => box.generation <= 0 || box.kind === 'person')).toBe(true);
    expect(layout.links.filter((link) => link.tentative).length).toBeGreaterThan(0);
    expect(ids(layout, -1)).toEqual(['N']);
  });

  it('draws somebody who is an ancestor along two lines twice and counts the copies', () => {
    const layout = topolaEngine.layout(tree, 'Z', options({ generationsUp: 3 }));
    const copies = new Map(people(layout).map((box) => [box.personId, box.copies]));
    expect(copies.get('R1')).toBe(2);
    expect(copies.get('R2')).toBe(2);
    expect(copies.get('U1')).toBe(1);
    expect(copies.get('Z')).toBe(1);
    expect(people(layout).filter((box) => box.personId === 'R1').length).toBe(2);
    expect(ids(layout, -3)).toEqual(['R1', 'R2', 'R1', 'R2']);
    expect(overlapping(layout.boxes)).toEqual([]);
    // With two generations they are not reached, and nobody is marked.
    const near = topolaEngine.layout(tree, 'Z', options({ generationsUp: 2 }));
    expect(people(near).every((box) => box.copies === 1)).toBe(true);
  });

  it('ends every line on a card or on the line between two partners, at both text sizes', () => {
    for (const textScale of [1, 1.25]) {
      for (const [focusId, ghostParents] of [
        ['P', true],
        ['Z', true],
        ['Q', true],
        ['C1', true],
        ['A', true],
        ['O', true],
        ['O', false],
      ] as const) {
        const layout = topolaEngine.layout(
          tree,
          focusId,
          options({ textScale, generationsUp: 3, ghostParents }),
        );
        const touches = (x: number, y: number): boolean =>
          layout.boxes.some(
            (box) =>
              x >= box.x - 0.01 &&
              x <= box.x + box.width + 0.01 &&
              y >= box.y - 0.01 &&
              y <= box.y + box.height + 0.01,
          );
        const where = `${focusId} at ${textScale}`;
        for (const link of layout.links.filter(
          (l) => l.kind === 'descent' || l.kind === 'sibling',
        )) {
          const last = link.points[link.points.length - 1];
          expect(last && touches(last.x, last.y), `${where}: ${link.key}`).toBe(true);
          // Orthogonal: every segment is horizontal or vertical.
          link.points.slice(1).forEach((point, i) => {
            const before = link.points[i];
            expect(
              before && (before.x === point.x || before.y === point.y),
              `${where}: ${link.key}`,
            ).toBe(true);
          });
        }
        for (const link of layout.links.filter((l) => l.kind === 'couple')) {
          expect(link.points.length).toBe(2);
          expect(link.points[0]?.y).toBe(link.points[1]?.y);
        }
        const { bounds } = layout;
        for (const box of layout.boxes) {
          expect(box.x).toBeGreaterThanOrEqual(bounds.x);
          expect(box.x + box.width).toBeLessThanOrEqual(bounds.x + bounds.width + 1e-9);
        }
      }
    }
  });

  it('is deterministic and keeps keys stable when the focus moves to a neighbour', () => {
    const first = topolaEngine.layout(tree, 'P', options());
    expect(topolaEngine.layout(tree, 'P', options())).toEqual(first);
    const fromFather = topolaEngine.layout(tree, 'F', options());
    // Everybody who is in both layouts has the same key in both.
    const keyOf = (layout: TreeLayout): Map<string, string> =>
      new Map(people(layout).map((box) => [box.personId, box.key]));
    const before = keyOf(first);
    const inBoth = [...keyOf(fromFather)].filter(([id]) => before.has(id));
    expect(inBoth.length).toBeGreaterThanOrEqual(6);
    for (const [id, key] of inBoth) expect(key, id).toBe(before.get(id));
  });

  it('gives an empty layout for an unknown person and survives broken data', () => {
    const missing = topolaEngine.layout(tree, 'NOBODY', options());
    expect(missing.boxes).toEqual([]);
    expect(missing.problems).toEqual(['MISSING_START_PERSON']);

    // A is her own grandmother, and a family points at people who do not exist.
    const broken = indexViewModel({
      rev: 1,
      persons: [
        { ...tree.persons.get('A')!, id: 'A', famc: ['FB'], fams: ['FA'] },
        { ...tree.persons.get('P')!, id: 'B', famc: ['FA'], fams: ['FB'] },
      ],
      families: [
        { id: 'FA', partners: ['A', 'GONE'], children: ['B', 'ALSO-GONE'], marrYear: null },
        { id: 'FB', partners: ['B', null], children: ['A'], marrYear: null },
      ],
    });
    const layout = topolaEngine.layout(
      broken,
      'A',
      options({ generationsUp: 6, generationsDown: 6 }),
    );
    expect(people(layout).some((box) => box.focus)).toBe(true);
    expect(layout.problems).toContain('CYCLE_DETECTED');
    expect(layout.problems).toContain('MISSING_PERSON');
    expect(layout.boxes.length).toBeLessThan(20);
    expect(overlapping(layout.boxes)).toEqual([]);
  });
  it('keeps all partners of a person beside them, with the children of every family below', () => {
    const layout = topolaEngine.layout(tree, 'P', options());
    const row = layout.boxes.filter((box) => box.generation === 0).sort((a, b) => a.x - b.x);
    expect(row.map((box) => (box.kind === 'person' ? box.personId : box.kind))).toEqual([
      'A',
      'S',
      'P',
      'T',
      'unknown',
    ]);
    // The sister stands at the usual distance from the group.
    expect(row[1]!.x - (row[0]!.x + row[0]!.width)).toBeCloseTo(28, 6);
    row.splice(0, 1);
    // Side by side, the gap between partners apart: nobody's family stands in between.
    row.slice(1).forEach((box, i) => {
      const before = row[i]!;
      expect(box.x - (before.x + before.width)).toBeCloseTo(16, 6);
    });
    // Every child's line starts at its own parents.
    const box = (id: string): Box =>
      layout.boxes.find((b) => b.kind === 'person' && b.personId === id)!;
    const startOf = (child: string): { x: number; y: number } => {
      const target = box(child);
      const link = layout.links.find((l) => {
        const last = l.points[l.points.length - 1];
        return (
          l.kind === 'descent' &&
          last !== undefined &&
          Math.abs(last.x - (target.x + target.width / 2)) < 0.01 &&
          Math.abs(last.y - target.y) < 0.01
        );
      });
      return link!.points[0]!;
    };
    const between = (a: Box, b: Box): number => (a.x + a.width + b.x) / 2;
    const unknown = row[3]!;
    expect(unknown.kind).toBe('unknown');
    expect(startOf('C1').x).toBeCloseTo(between(box('S'), box('P')), 6);
    expect(startOf('C2').x).toBeCloseTo(between(box('S'), box('P')), 6);
    expect(startOf('C3').x).toBeCloseTo(between(box('P'), box('T')), 6);
    expect(startOf('C4').x).toBeCloseTo(unknown.x + unknown.width / 2, 6);
    expect(startOf('C1').y).toBeCloseTo(0, 6);
    expect(startOf('C4').y).toBeCloseTo(unknown.y + unknown.height, 6);
    // The lines of the unrecorded partner's family are marked as uncertain.
    expect(layout.links.filter((l) => l.kind === 'descent' && l.tentative).length).toBe(1);

    // The same as a child of the focus person: one group in the children's row.
    const fromFather = topolaEngine.layout(tree, 'F', options());
    expect(ids(fromFather, 1)).toEqual(['A', 'S', 'P', 'T']);
    expect(ids(fromFather, 2).sort()).toEqual(['C1', 'C2', 'C3', 'C4']);
    expect(people(fromFather).every((b) => b.copies === 1)).toBe(true);
    // As an ancestor only the family of the line of descent is shown.
    const fromChild = topolaEngine.layout(tree, 'C3', options());
    expect(ids(fromChild, -1)).toEqual(['P', 'T']);
  });

  it('never runs the lines of two families of one person along each other', () => {
    // Three families with 3, 1 and 2 children, and the same with the big family last.
    for (const sizes of [
      [3, 1, 2],
      [1, 2, 3],
      [1, 5],
      [5, 1],
      [2, 2, 2, 2],
    ]) {
      const base = tree.persons.get('P')!;
      const persons: Person[] = [
        { ...base, id: 'X', famc: [], fams: sizes.map((_, f) => `X${f}`) },
      ];
      const families = sizes.map((count, f) => {
        const children = Array.from({ length: count }, (_, c) => `X${f}c${c}`);
        const partner = f === 2 ? null : `X${f}p`;
        if (partner) persons.push({ ...base, id: partner, famc: [], fams: [`X${f}`] });
        for (const child of children) {
          persons.push({ ...base, id: child, famc: [`X${f}`], fams: [] });
        }
        return {
          id: `X${f}`,
          partners: ['X', partner] as [string, string | null],
          children,
          marrYear: null,
        };
      });
      const layout = topolaEngine.layout(
        indexViewModel({ rev: 1, persons, families }),
        'X',
        options({ ghostParents: false }),
      );
      expect(overlapping(layout.boxes), String(sizes)).toEqual([]);
      const descents = layout.links.filter((l) => l.kind === 'descent');
      expect(descents.length).toBe(sizes.reduce((a, b) => a + b, 0));
      // Lines of one family share their start; those of different families
      // may cross but never lie on each other.
      const segments = descents.flatMap((l) =>
        l.points.slice(1).map((to, i) => ({ start: l.points[0]!, from: l.points[i]!, to })),
      );
      for (const a of segments) {
        for (const b of segments) {
          if (a.start.x === b.start.x && a.start.y === b.start.y) continue;
          const horizontal = a.from.y === a.to.y && b.from.y === b.to.y;
          const vertical = a.from.x === a.to.x && b.from.x === b.to.x;
          if (horizontal && Math.abs(a.from.y - b.from.y) < 0.01) {
            const shared =
              Math.min(Math.max(a.from.x, a.to.x), Math.max(b.from.x, b.to.x)) -
              Math.max(Math.min(a.from.x, a.to.x), Math.min(b.from.x, b.to.x));
            expect(shared, `${String(sizes)}: horizontal lines on each other`).toBeLessThan(0.01);
          }
          if (vertical && Math.abs(a.from.x - b.from.x) < 0.01) {
            const shared =
              Math.min(Math.max(a.from.y, a.to.y), Math.max(b.from.y, b.to.y)) -
              Math.max(Math.min(a.from.y, a.to.y), Math.min(b.from.y, b.to.y));
            expect(shared, `${String(sizes)}: vertical lines on each other`).toBeLessThan(0.01);
          }
        }
      }
      // No line runs through a card (the ends touch one).
      for (const segment of segments) {
        for (const card of layout.boxes) {
          const x0 = Math.max(Math.min(segment.from.x, segment.to.x), card.x + 1);
          const x1 = Math.min(Math.max(segment.from.x, segment.to.x), card.x + card.width - 1);
          const y0 = Math.max(Math.min(segment.from.y, segment.to.y), card.y + 1);
          const y1 = Math.min(Math.max(segment.from.y, segment.to.y), card.y + card.height - 1);
          expect(x0 <= x1 && y0 <= y1, `${String(sizes)}: a line through ${card.key}`).toBe(false);
        }
      }
    }
  });

  it('offers "+ add parent" where the one known parent has no recorded sex', () => {
    const base = tree.persons.get('L')!;
    const model = indexViewModel({
      rev: 1,
      persons: [
        { ...base, id: 'KID', famc: ['FU'], fams: [] },
        { ...base, id: 'PARENT', sex: 'U', famc: [], fams: ['FU'] },
      ],
      families: [{ id: 'FU', partners: [null, 'PARENT'], children: ['KID'], marrYear: null }],
    });
    const layout = topolaEngine.layout(model, 'KID', options());
    const ghosts = layout.boxes.flatMap((box) => (box.kind === 'ghost' ? [box] : []));
    expect(ghosts.map((g) => [g.ghost, g.childId, g.familyId])).toEqual([['parent', 'KID', 'FU']]);
    expect(ids(layout, -1)).toEqual(['PARENT']);
    // In the other place of the family as well.
    const other = indexViewModel({
      rev: 1,
      persons: [
        { ...base, id: 'KID', famc: ['FU'], fams: [] },
        { ...base, id: 'PARENT', sex: 'U', famc: [], fams: ['FU'] },
      ],
      families: [{ id: 'FU', partners: ['PARENT', null], children: ['KID'], marrYear: null }],
    });
    expect(
      topolaEngine
        .layout(other, 'KID', options())
        .boxes.flatMap((box) => (box.kind === 'ghost' ? [box.ghost] : [])),
    ).toEqual(['parent']);
  });
  it('puts the parents of somebody with several partners over that person', () => {
    const layout = topolaEngine.layout(tree, 'P', options());
    const box = (id: string): Box =>
      layout.boxes.find((b) => b.kind === 'person' && b.personId === id)!;
    const centre = (b: Box): number => b.x + b.width / 2;
    const parents = layout.boxes.filter((b) => b.generation === -1).sort((a, b) => a.x - b.x);
    expect(parents.length).toBe(2);
    const [father, mother] = parents as [Box, Box];
    // The two parents as a group stand over P, not over the middle of
    // S, P, T and the unrecorded partner.
    expect((father.x + mother.x + mother.width) / 2).toBeCloseTo(centre(box('P')), 6);
    // Their line still comes down on P, and nothing runs through a card.
    const down = layout.links.find((l) => {
      const last = l.points[l.points.length - 1];
      return (
        l.kind === 'descent' &&
        last !== undefined &&
        Math.abs(last.x - centre(box('P'))) < 0.01 &&
        Math.abs(last.y - box('P').y) < 0.01
      );
    });
    expect(down).toBeDefined();
    const first = down!.points[0]!;
    expect(first.x).toBeGreaterThan(father.x + father.width - 0.01);
    expect(first.x).toBeLessThan(mother.x + 0.01);
    for (let i = 1; i < down!.points.length; i++) {
      const a = down!.points[i - 1]!;
      const b = down!.points[i]!;
      expect(a.x === b.x || a.y === b.y, 'the line has only right angles').toBe(true);
    }
    expect(overlapping(layout.boxes)).toEqual([]);
    // The couple line of the parents moved with them.
    const coupleLine = layout.links.find(
      (l) =>
        l.kind === 'couple' && Math.abs((l.points[0]?.x ?? 0) - (father.x + father.width)) < 0.01,
    );
    expect(coupleLine?.points[1]?.x).toBeCloseTo(mother.x, 6);
    // A couple keeps its parents over the two of them.
    const pair = topolaEngine.layout(tree, 'C3', options());
    const up = pair.boxes.filter((b) => b.generation === -1).sort((a, b) => a.x - b.x);
    const row = pair.boxes.filter((b) => b.generation === 0).sort((a, b) => a.x - b.x);
    if (row.length === 2 && up.length === 2) {
      expect((up[0]!.x + up[1]!.x + up[1]!.width) / 2).toBeCloseTo(
        (row[0]!.x + row[1]!.x + row[1]!.width) / 2,
        6,
      );
    }
  });
});

// --- brothers and sisters of the focus person --------------------------------

const GIVEN = [
  'Ádám',
  'Benedek',
  'Csongor',
  'Dorottya',
  'Enikő',
  'Ferenc',
  'Gizella',
  'Huba',
  'Ibolya',
  'Jolán',
  'Kálmán',
  'Lujza',
  'Márton',
  'Nándor',
  'Orsolya',
  'Pálma',
  'Rezső',
  'Sarolta',
  'Tihamér',
  'Vilma',
  'Zénó',
];

type PersonSpec = [id: string, sex: Sex, born: number | null, famc: string[], fams: string[]];
type FamilySpec = [id: string, partners: [string | null, string | null], children: string[]];

/** A made-up family of the Bakó kind; names come from a list, by place. */
function build(persons: readonly PersonSpec[], families: readonly FamilySpec[]): TreeIndex {
  return indexViewModel({
    rev: 1,
    persons: persons.map(([id, sex, born, famc, fams], i) => ({
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given: GIVEN[i % GIVEN.length]!, surname: 'Bakó' }],
      sex,
      birthYear: born,
      deathYear: null,
      deceased: false,
      photo: null,
      famc,
      fams,
    })),
    families: families.map(([id, partners, children]) => ({
      id,
      partners,
      children,
      marrYear: null,
    })),
  });
}

/**
 * Parents AP and AM with `count` children K1, K2, … born two years apart;
 * K`withFamily` has a wife W and three children D1–D3.
 */
function bigFamily(count: number, withFamily: number): TreeIndex {
  const children = Array.from({ length: count }, (_, i) => `K${i + 1}`);
  const persons: PersonSpec[] = [
    ['AP', 'M', 1920, [], ['FA']],
    ['AM', 'F', 1922, [], ['FA']],
    ...children.map((id, i): PersonSpec => [
      id,
      i % 2 === 0 ? 'M' : 'F',
      1950 + 2 * i,
      ['FA'],
      i + 1 === withFamily ? ['FW'] : [],
    ]),
    ['W', 'F', 1960, [], ['FW']],
    ['D1', 'M', 1985, ['FW'], []],
    ['D2', 'F', 1987, ['FW'], []],
    ['D3', 'M', 1990, ['FW'], []],
  ];
  return build(persons, [
    ['FA', ['AP', 'AM'], children],
    ['FW', [`K${withFamily}`, 'W'], ['D1', 'D2', 'D3']],
  ]);
}

function boxOf(layout: TreeLayout, personId: string): PersonBox {
  const found = people(layout).find((box) => box.personId === personId);
  if (!found) throw new Error(`${personId} is not in the layout`);
  return found;
}

/** The line that ends on the top of a card. */
function lineDownTo(layout: TreeLayout, box: Box): Link | undefined {
  return layout.links.find((link) => {
    const last = link.points[link.points.length - 1];
    return (
      last !== undefined &&
      Math.abs(last.x - (box.x + box.width / 2)) < 0.01 &&
      Math.abs(last.y - box.y) < 0.01
    );
  });
}

function windowOf(width: number, height: number): Viewport {
  return { width, height, inset: { top: 0, right: 0, bottom: 0, left: 0 } };
}

function wholeInView(box: Box, view: Transform, size: Viewport): boolean {
  const left = box.x * view.k + view.x;
  const top = box.y * view.k + view.y;
  return (
    left >= 7.5 &&
    left + box.width * view.k <= size.width - 7.5 &&
    top >= 7.5 &&
    top + box.height * view.k <= size.height - 7.5
  );
}

/** The layout without the brothers and sisters and their lines. */
function withoutSiblings(layout: TreeLayout): { boxes: Box[]; links: Link[] } {
  const siblingIds = new Set(
    people(layout)
      .filter((box) => box.sibling)
      .map((box) => box.personId),
  );
  return {
    boxes: layout.boxes.filter((box) => !(box.kind === 'person' && box.sibling)),
    links: layout.links.filter(
      (link) =>
        !(link.kind === 'sibling' || [...siblingIds].some((id) => link.key.endsWith(`|${id}`))),
    ),
  };
}

describe('topola engine: brothers and sisters', () => {
  it('puts the elder ones left of the focus person and the younger ones right, in birth order', () => {
    // K0 1940 (listed last), K1 1950, K2 1955 (focus), K5 1955 (listed after
    // K2), K3 1960, K4 born when nobody knows.
    const model = build(
      [
        ['AP', 'M', 1920, [], ['FA']],
        ['AM', 'F', 1922, [], ['FA']],
        ['K1', 'F', 1950, ['FA'], []],
        ['K2', 'M', 1955, ['FA'], []],
        ['K5', 'F', 1955, ['FA'], []],
        ['K3', 'M', 1960, ['FA'], []],
        ['K4', 'U', null, ['FA'], []],
        ['K0', 'M', 1940, ['FA'], []],
      ],
      [['FA', ['AP', 'AM'], ['K1', 'K2', 'K5', 'K3', 'K4', 'K0']]],
    );
    expect(siblingsOf(model, 'K2')).toEqual({ before: ['K0', 'K1'], after: ['K5', 'K3', 'K4'] });
    const layout = topolaEngine.layout(model, 'K2', options());
    expect(ids(layout, 0)).toEqual(['K0', 'K1', 'K2', 'K5', 'K3', 'K4']);
    expect(ids(layout, -1)).toEqual(['AP', 'AM']);
    expect(overlapping(layout.boxes)).toEqual([]);
    expect(linesThroughCards(layout)).toEqual([]);
    expect(
      people(layout)
        .filter((box) => box.sibling)
        .map((box) => box.personId)
        .sort(),
    ).toEqual(['K0', 'K1', 'K3', 'K4', 'K5']);
    expect(boxOf(layout, 'K2').sibling).toBeUndefined();
    // Every child of the couple hangs from the same place, with the same turn.
    const toFocus = lineDownTo(layout, boxOf(layout, 'K2'))!;
    expect(toFocus.kind).toBe('descent');
    for (const id of ['K0', 'K1', 'K5', 'K3', 'K4']) {
      const line = lineDownTo(layout, boxOf(layout, id));
      expect(line?.kind, id).toBe('descent');
      expect(line?.points[0], id).toEqual(toFocus.points[0]);
      expect(line?.points[1], id).toEqual(toFocus.points[1]);
      expect(line?.points[2]?.y, id).toBeCloseTo(toFocus.points[2]!.y, 6);
      expect(line?.tentative, id).toBe(false);
    }
    // The gaps of a row of single people.
    const row = layout.boxes.filter((box) => box.generation === 0).sort((a, b) => a.x - b.x);
    row.slice(1).forEach((box, i) => {
      expect(box.x - (row[i]!.x + row[i]!.width)).toBeCloseTo(28, 6);
    });

    // Only one side.
    expect(ids(topolaEngine.layout(model, 'K0', options()), 0)).toEqual([
      'K0',
      'K1',
      'K2',
      'K5',
      'K3',
      'K4',
    ]);
    expect(ids(topolaEngine.layout(model, 'K4', options()), 0)).toEqual([
      'K0',
      'K1',
      'K2',
      'K5',
      'K3',
      'K4',
    ]);
    // In the sample tree: Botond's elder sister on his left; from hers, he
    // stands alone on her right, without his partners and children.
    const fromSister = topolaEngine.layout(tree, 'A', options());
    expect(ids(fromSister, 0)).toEqual(['A', 'P']);
    expect(ids(fromSister, 1)).toEqual([]);
    expect(boxOf(fromSister, 'P').sibling).toBe(true);
  });

  it('keeps a partner, children and three siblings apart, lines clear of every card', () => {
    // K2 has a wife and three children; K1 is older, K3 and K4 younger.
    for (const focus of ['K2', 'K1', 'K4']) {
      for (const textScale of [1, 1.25]) {
        for (const generations of [1, 2, 3]) {
          const model = bigFamily(4, 2);
          const layout = topolaEngine.layout(
            model,
            focus,
            options({ textScale, generationsUp: generations, generationsDown: generations }),
          );
          const where = `${focus} at ${textScale}, ${generations} generations`;
          expect(overlapping(layout.boxes), where).toEqual([]);
          expect(linesThroughCards(layout), where).toEqual([]);
          expect(new Set(layout.boxes.map((box) => box.key)).size, where).toBe(layout.boxes.length);
          expect(new Set(layout.links.map((link) => link.key)).size, where).toBe(
            layout.links.length,
          );
          expect(
            ids(layout, 0).filter((id) => id.startsWith('K')),
            where,
          ).toEqual(['K1', 'K2', 'K3', 'K4']);
        }
      }
    }
    const layout = topolaEngine.layout(bigFamily(4, 2), 'K2', options());
    // [K1] [K2 = W] [K3] [K4]: the wife beside him, the brothers outside the couple.
    expect(ids(layout, 0)).toEqual(['K1', 'K2', 'W', 'K3', 'K4']);
    expect(ids(layout, 1)).toEqual(['D1', 'D2', 'D3']);
    // The children hang from the couple, not from a sibling.
    for (const child of ['D1', 'D2', 'D3']) {
      const start = lineDownTo(layout, boxOf(layout, child))!.points[0]!;
      expect(start.x).toBeGreaterThan(boxOf(layout, 'K2').x + boxOf(layout, 'K2').width - 0.01);
      expect(start.x).toBeLessThan(boxOf(layout, 'W').x + 0.01);
    }
    // In reading order in the page: the row from left to right.
    const order = layout.boxes
      .filter((box) => box.generation === 0)
      .map((box) => (box.kind === 'person' ? box.personId : box.kind));
    expect(order).toEqual(['K1', 'K2', 'W', 'K3', 'K4']);
  });

  it('keeps a remarried focus person, the partners and the siblings apart', () => {
    // Botond (P) has an elder sister and three families; add a younger brother.
    const base = tree.persons.get('P')!;
    const persons = [...tree.persons.values()].map((p) => p);
    persons.push({ ...base, id: 'B2', uid: 'uid-B2', birthYear: 1950, famc: ['FP'], fams: [] });
    const families = [...tree.families.values()].map((f) =>
      f.id === 'FP' ? { ...f, children: [...f.children, 'B2'] } : f,
    );
    const model = indexViewModel({ rev: 1, persons, families });
    for (const textScale of [1, 1.25]) {
      const layout = topolaEngine.layout(model, 'P', options({ textScale }));
      const row = layout.boxes.filter((box) => box.generation === 0).sort((a, b) => a.x - b.x);
      expect(row.map((box) => (box.kind === 'person' ? box.personId : box.kind))).toEqual([
        'A',
        'S',
        'P',
        'T',
        'unknown',
        'B2',
      ]);
      expect(overlapping(layout.boxes)).toEqual([]);
      expect(linesThroughCards(layout)).toEqual([]);
      // The parents still stand over Botond himself.
      const parents = layout.boxes.filter((b) => b.generation === -1).sort((a, b) => a.x - b.x);
      const p = boxOf(layout, 'P');
      expect((parents[0]!.x + parents[1]!.x + parents[1]!.width) / 2).toBeCloseTo(
        p.x + p.width / 2,
        6,
      );
      // The brother's line starts where Botond's does.
      expect(lineDownTo(layout, boxOf(layout, 'B2'))?.points[0]).toEqual(
        lineDownTo(layout, p)?.points[0],
      );
    }
  });

  it('keeps the dashed lines to later partners under the line to the younger siblings', () => {
    /** Where a remarriage line crosses another line (not just touches it). */
    const crossings = (layout: TreeLayout): string[] => {
      const segments = (link: Link) =>
        link.points.slice(1).map((to, i) => ({ key: link.key, from: link.points[i]!, to }));
      const remarriages = layout.links.filter((l) => l.kind === 'remarriage').flatMap(segments);
      const others = layout.links.filter((l) => l.kind !== 'remarriage').flatMap(segments);
      const found: string[] = [];
      const inside = (v: number, a: number, b: number): boolean =>
        v > Math.min(a, b) + 0.01 && v < Math.max(a, b) - 0.01;
      for (const a of remarriages) {
        for (const b of others) {
          for (const [h, v] of [
            [a, b],
            [b, a],
          ] as const) {
            if (h.from.y !== h.to.y || v.from.x !== v.to.x) continue;
            if (inside(v.from.x, h.from.x, h.to.x) && inside(h.from.y, v.from.y, v.to.y)) {
              found.push(`${a.key} x ${b.key}`);
            }
          }
        }
      }
      return found;
    };
    for (const families of [3, 4, 5, 6, 8]) {
      for (const parents of ['both', 'none', 'remarried'] as const) {
        const wives = Array.from({ length: families }, (_, i) => `W${i}`);
        const persons: PersonSpec[] = [
          ['AP', 'M', 1920, [], parents === 'remarried' ? ['FA', 'FB'] : ['FA']],
          ['AM', 'F', 1922, [], ['FA']],
          ['AN', 'F', 1924, [], ['FB']],
          ['HB', 'M', 1958, ['FB'], []],
          ['K1', 'M', 1950, ['FA'], wives.map((_, i) => `FW${i}`)],
          ['K2', 'F', 1952, ['FA'], []],
          ['K0', 'F', 1948, ['FA'], []],
          ...wives.map((id, i): PersonSpec => [id, 'F', 1955, [], [`FW${i}`]]),
          ...wives.map((_, i): PersonSpec => [`D${i}`, 'M', 1980, [`FW${i}`], []]),
        ];
        const model = build(persons, [
          ['FA', parents === 'none' ? [null, null] : ['AP', 'AM'], ['K0', 'K1', 'K2']],
          ['FB', parents === 'remarried' ? ['AP', 'AN'] : [null, 'AN'], ['HB']],
          ...wives.map((id, i): FamilySpec => [`FW${i}`, ['K1', id], [`D${i}`]]),
        ]);
        for (const textScale of [1, 1.25]) {
          for (const ghostParents of [true, false]) {
            const layout = topolaEngine.layout(model, 'K1', options({ textScale, ghostParents }));
            const where = `${families} families, parents ${parents}, ${textScale}, ghosts ${ghostParents}`;
            expect(ids(layout, 0).includes('K2'), where).toBe(true);
            expect(crossings(layout), where).toEqual([]);
            expect(linesThroughCards(layout), where).toEqual([]);
            expect(overlapping(layout.boxes), where).toEqual([]);
            // The steps still rise one over the other, each its own height.
            const heights = layout.links
              .filter((l) => l.kind === 'remarriage' && l.points.length === 4)
              .map((l) => l.points[1]!.y);
            expect(new Set(heights).size, where).toBe(heights.length);
            expect(heights.length, where).toBe(Math.max(0, families - 2));
          }
        }
      }
    }
    // Without younger siblings the steps are as they were: 10 px each.
    const alone = build(
      [
        ['AP', 'M', 1920, [], ['FA']],
        ['AM', 'F', 1922, [], ['FA']],
        ['K1', 'M', 1950, ['FA'], ['FW0', 'FW1', 'FW2', 'FW3', 'FW4']],
        ...[0, 1, 2, 3, 4].map((i): PersonSpec => [`W${i}`, 'F', 1955, [], [`FW${i}`]]),
      ],
      [
        ['FA', ['AP', 'AM'], ['K1']],
        ...[0, 1, 2, 3, 4].map((i): FamilySpec => [`FW${i}`, ['K1', `W${i}`], []]),
      ],
    );
    const steps = topolaEngine
      .layout(alone, 'K1', options())
      .links.filter((l) => l.kind === 'remarriage' && l.points.length === 4)
      .map((l) => Math.round(l.points[0]!.y - l.points[1]!.y));
    expect(steps).toEqual([10, 20, 30]);
  });

  it('keeps the focus person and both parents in view in a family of twelve', () => {
    const model = bigFamily(12, 5);
    for (const [width, height, generations] of [
      [1280, 620, 2],
      [390, 560, 1],
    ] as const) {
      for (const textScale of [1, 1.25]) {
        const cardWidth = width;
        const metrics = cardMetrics({ textScale, viewportWidth: cardWidth });
        const layout = topolaEngine.layout(
          model,
          'K5',
          options({
            textScale,
            generationsUp: generations,
            generationsDown: generations,
            cardSize: (subject) =>
              subject.kind === 'person'
                ? fitPersonCard(subject.person, 'hu', '?', metrics, fixedMeasurer)
                : subject.kind === 'ghost'
                  ? fitLabelCard('+ Apa hozzáadása', metrics, fixedMeasurer)
                  : unknownCardSize(metrics),
          }),
        );
        const where = `${width} px at ${textScale}`;
        expect(overlapping(layout.boxes), where).toEqual([]);
        expect(linesThroughCards(layout), where).toEqual([]);
        expect(ids(layout, 0), where).toEqual([
          'K1',
          'K2',
          'K3',
          'K4',
          'K5',
          'W',
          'K6',
          'K7',
          'K8',
          'K9',
          'K10',
          'K11',
          'K12',
        ]);
        const size = windowOf(width, height);
        const view = homeTransform(layout, size);
        for (const id of ['K5', 'W', 'AP', 'AM']) {
          expect(wholeInView(boxOf(layout, id), view, size), `${where}: ${id}`).toBe(true);
        }
        // What is not in view is counted by the edges: every sibling of the
        // rows on the screen that is not whole in view, on its side.
        const hidden = hiddenCards(layout, view, size);
        const outside = (side: 'left' | 'right'): number =>
          layout.boxes.filter((box) => {
            const top = box.y * view.k + view.y;
            const bottom = top + box.height * view.k;
            if (bottom <= 8 || top >= height - 8) return false;
            const left = box.x * view.k + view.x;
            const right = left + box.width * view.k;
            return side === 'left' ? left < 7.5 : left >= 7.5 && right > width - 7.5;
          }).length;
        expect(hidden.left, where).toBe(outside('left'));
        expect(hidden.right, where).toBe(outside('right'));
        const siblingsOut = people(layout).filter(
          (box) => box.sibling && !wholeInView(box, view, size),
        );
        expect(siblingsOut.length, where).toBeGreaterThan(0);
        expect(hidden.left + hidden.right, where).toBeGreaterThanOrEqual(siblingsOut.length);
      }
    }
  });

  it('joins brothers and sisters whose parents are not on record', () => {
    // O and O2 are the children of a family without parents. For somebody
    // who may not add parents: a line over the row from O to O2.
    const viewer = topolaEngine.layout(tree, 'O', options({ ghostParents: false }));
    expect(ids(viewer, 0)).toEqual(['O', 'O2']);
    expect(ids(viewer, -1)).toEqual([]);
    const o = boxOf(viewer, 'O');
    const o2 = boxOf(viewer, 'O2');
    expect(viewer.links.map((link) => [link.kind, link.tentative])).toEqual([['sibling', false]]);
    const [first, up, across, down] = viewer.links[0]!.points;
    expect(first).toEqual({ x: o.x + o.width / 2, y: o.y });
    expect(up!.y).toBeCloseTo(o.y - 28, 6);
    expect(across).toEqual({ x: o2.x + o2.width / 2, y: up!.y });
    expect(down).toEqual({ x: o2.x + o2.width / 2, y: o2.y });
    expect(linesThroughCards(viewer)).toEqual([]);
    // From the other one, the same.
    expect(ids(topolaEngine.layout(tree, 'O2', options({ ghostParents: false })), 0)).toEqual([
      'O',
      'O2',
    ]);
    // For somebody who may: the dashed "+ add" cards above both, and both
    // hang from them with the uncertain line.
    const editor = topolaEngine.layout(tree, 'O', options());
    expect(ids(editor, 0)).toEqual(['O', 'O2']);
    expect(editor.boxes.filter((box) => box.kind === 'ghost').length).toBe(2);
    const toO = lineDownTo(editor, boxOf(editor, 'O'))!;
    const toO2 = lineDownTo(editor, boxOf(editor, 'O2'))!;
    expect(toO2.kind).toBe('descent');
    expect(toO2.tentative).toBe(true);
    expect(toO2.points[0]).toEqual(toO.points[0]);
    expect(overlapping(editor.boxes)).toEqual([]);
    expect(linesThroughCards(editor)).toEqual([]);
  });

  it('leaves the layout of an only child as it was, and adds nothing but the siblings otherwise', () => {
    for (const textScale of [1, 1.25]) {
      for (const generations of [1, 2, 3]) {
        for (const focusId of everybody) {
          const settings = { textScale, generationsUp: generations, generationsDown: generations };
          const before = topolaEngine.layout(
            tree,
            focusId,
            options({ ...settings, siblings: false }),
          );
          const after = topolaEngine.layout(tree, focusId, options(settings));
          const where = `${focusId} at ${textScale}, ${generations} generations`;
          const { before: elder, after: younger } = siblingsOf(tree, focusId);
          if (elder.length + younger.length === 0) {
            expect(after, where).toEqual(before);
            continue;
          }
          // Everybody else where they were, with the same keys, in the same order.
          expect(withoutSiblings(after), where).toEqual({
            boxes: before.boxes,
            links: before.links,
          });
          expect(
            people(after)
              .filter((box) => box.sibling)
              .map((box) => box.personId)
              .sort(),
            where,
          ).toEqual([...elder, ...younger].sort());
        }
      }
    }
    // Without a generation up there are no parents, and no siblings either.
    const flat = topolaEngine.layout(tree, 'P', options({ generationsUp: 0 }));
    expect(people(flat).some((box) => box.sibling)).toBe(false);
  });

  it('leaves out half-brothers and half-sisters (the side panel lists them)', () => {
    // C1 and C2 are children of Botond and Villő; C3 (Zsófia's) and C4 (of an
    // unrecorded mother) are their half-siblings.
    expect(siblingsOf(tree, 'C1')).toEqual({ before: [], after: ['C2'] });
    const layout = topolaEngine.layout(tree, 'C1', options());
    expect(ids(layout, 0)).toEqual(['C1', 'C2']);
    for (const half of ['C3', 'C4', 'T']) {
      expect(people(layout).some((box) => box.personId === half)).toBe(false);
    }
    expect(siblingsOf(tree, 'C3')).toEqual({ before: [], after: [] });
    expect(ids(topolaEngine.layout(tree, 'C3', options()), 0)).toEqual(['C3']);
  });

  it('keeps the keys of the cards when the focus moves from one sibling to another', () => {
    const model = bigFamily(4, 2);
    const first = topolaEngine.layout(model, 'K2', options());
    const second = topolaEngine.layout(model, 'K3', options());
    const keys = (layout: TreeLayout): Map<string, string> =>
      new Map(people(layout).map((box) => [box.personId, box.key]));
    const a = keys(first);
    const b = keys(second);
    // K3 is a sibling in the first layout and the focus person in the
    // second: the same card, so it glides to the middle.
    expect(boxOf(first, 'K3').sibling).toBe(true);
    expect(boxOf(second, 'K3').focus).toBe(true);
    const inBoth = [...b].filter(([id]) => a.has(id));
    expect(inBoth.map(([id]) => id).sort()).toEqual(['AM', 'AP', 'K1', 'K2', 'K3', 'K4']);
    for (const [id, key] of inBoth) expect(key, id).toBe(a.get(id));
    expect(b.get('K3')).toBe('person|K3');
  });

  it('still marks somebody who is in the tree twice, with brothers and sisters about', () => {
    // Zille (Z) gets a younger brother; her great-grandparents R1 and R2
    // are reached along two lines.
    const base = tree.persons.get('Z')!;
    const persons = [
      ...tree.persons.values(),
      { ...base, id: 'Z2', uid: 'uid-Z2', birthYear: 1950 },
    ];
    const families = [...tree.families.values()].map((f) =>
      f.id === 'FK' ? { ...f, children: [...f.children, 'Z2'] } : f,
    );
    const model = indexViewModel({ rev: 1, persons, families });
    const layout = topolaEngine.layout(model, 'Z', options({ generationsUp: 3 }));
    const copies = new Map(people(layout).map((box) => [box.personId, box.copies]));
    expect(copies.get('R1')).toBe(2);
    expect(copies.get('R2')).toBe(2);
    expect(copies.get('Z')).toBe(1);
    expect(copies.get('Z2')).toBe(1);
    expect(ids(layout, 0)).toEqual(['Z', 'Z2']);
    expect(overlapping(layout.boxes)).toEqual([]);
    expect(linesThroughCards(layout)).toEqual([]);
  });
});
