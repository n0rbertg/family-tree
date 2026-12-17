// The whole-tree layout on made-up families: a seeded fuzz over hundreds of
// random genealogies, checked by reading the drawing (geometry.ts) and by the
// layout's own promises (audit in testing.ts), and the small families in
// which cards once landed on top of each other, lines started from the wrong
// place, lines were drawn on top of each other or a couple moved to other
// parents.
import { describe, expect, it } from 'vitest';
import type { Box } from '../engine';
import { indexViewModel, type Person, type TreeIndex, type ViewModel } from '../model';
import {
  compare,
  isInLaw,
  linkedParent,
  linkedSpouses,
  unlinked,
  withBirthYear,
  withChild,
  withParentInto,
  withParents,
  withPartner,
  withSex,
  withSibling,
  withSpouseInto,
  without,
  type Change,
} from './edits';
import { geometryErrors } from './geometry';
import { wholeLayout } from './layout';
import { fuzzTree, TreeBuilder } from './random-trees';
import {
  audit,
  card,
  cardSizes,
  family,
  fixtureModel,
  link,
  makeTree,
  personBoxes,
} from './testing';
import type { WholeLayout } from './types';

function layoutOf(index: TreeIndex, textScale = 1, viewportWidth = 1280): WholeLayout {
  return wholeLayout(index, {
    cardSize: cardSizes({ textScale, viewportWidth }),
    textScale,
  });
}

function everything(index: TreeIndex, textScale = 1, viewportWidth = 1280): string[] {
  const layout = layoutOf(index, textScale, viewportWidth);
  return [...geometryErrors(index, layout, textScale), ...audit(index, layout, textScale)];
}

describe('whole-tree layout: random family trees', () => {
  it('draws 600 random trees with nothing on top of anything and every relation right', () => {
    const failed: string[] = [];
    for (let seed = 1; seed <= 300; seed++) {
      for (const plain of [false, true]) {
        // `plain`: no families of one parent or without parents.
        const index = fuzzTree(seed, plain ? { phantom: 0, single: 0 } : {}).index();
        const scale = seed % 5 === 0 ? 1.25 : 1;
        const errors = everything(index, scale, scale === 1 ? 1280 : 390);
        if (errors.length > 0) failed.push(`seed ${seed}${plain ? ' plain' : ''}: ${errors[0]}`);
      }
    }
    expect(failed).toEqual([]);
  }, 120_000);
});

describe('whole-tree layout: families that went wrong before', () => {
  it('a later husband’s ancestors stand beside the wife’s family, not on top of it', () => {
    // Ilona's grandfather Ferenc had a son alone and a son with Anna. Ilona
    // married Csaba (his father on record), then Elemér (father and
    // grandfather on record), then a man nobody knows. Elemér's grandfather
    // Jenő stands in Ferenc's row: he used to be drawn on top of Ferenc.
    const tree = makeTree(
      [
        ['I3', 'Ferenc', 'Kovácsi', 'M', 1828],
        ['I12', 'Gábor', 'Kovácsi', 'M', 1856],
        ['I14', 'Anna', 'Szabady', 'F', 1830],
        ['I15', 'Imre', 'Kovácsi', 'M', 1858],
        ['I40', 'Ilona', 'Kovácsi', 'F', 1887],
        ['I143', 'Csaba', 'Vargha', 'M', 1885],
        ['I146', 'Dénes', 'Vargha', 'M', 1855],
        ['I152', 'Elemér', 'Molnáry', 'M', 1884],
        ['I154', 'Huba', 'Molnáry', 'M', 1856],
        ['I158', 'Jenő', 'Molnáry', 'M', 1828],
      ],
      [
        ['F3', ['I3', null], ['I12']],
        ['F4', ['I3', 'I14'], ['I15']],
        ['F11', ['I12', null], ['I40']],
        ['F40', ['I143', 'I40'], [], 1905],
        ['F41', ['I146', null], ['I143']],
        ['F50', ['I152', 'I40'], [], 1912],
        ['F51', ['I154', null], ['I152']],
        ['F52', ['I158', null], ['I154']],
        ['F56', [null, 'I40'], [], 1920],
      ],
    );
    const layout = layoutOf(tree);
    expect(geometryErrors(tree, layout)).toEqual([]);
    expect(audit(tree, layout, 1)).toEqual([]);
    expect(card(layout, 'I158').generation).toBe(card(layout, 'I3').generation);
  });

  it('a second wife does not move a man from under his own parents', () => {
    const build = (secondWife: boolean): TreeIndex => {
      const b = new TreeBuilder();
      const [father, mother] = [b.person('M', 1870), b.person('F', 1872)];
      const man = b.person('M', 1900);
      const sister = b.person('F', 1902);
      b.family(father, mother, [man, sister]);
      const [herFather, herMother] = [b.person('M', 1871), b.person('F', 1873)];
      const wife = b.person('F', 1903);
      b.family(herFather, herMother, [wife]);
      b.family(man, wife, b.children(2, 1925), 1922);
      if (secondWife) b.family(man, b.person('F', 1910), [], 1940);
      return b.index();
    };
    const before = layoutOf(build(false));
    const after = layoutOf(build(true));
    for (const layout of [before, after]) {
      // I3 hangs under his parents (F1); his wife I7's parents (F2) are joined by a line.
      expect(link(layout, 'descent|F1|I3')).toBeDefined();
      expect(link(layout, 'descent|F2|I7')).toBeUndefined();
    }
    expect(geometryErrors(build(true), after)).toEqual([]);
    // Nobody changes places with anybody.
    const order = (layout: WholeLayout, keep: (box: Box) => boolean): string[] =>
      layout.boxes.filter(keep).map((box) => `${box.generation}:${box.key}`);
    const old = new Set(before.boxes.map((box) => box.key));
    expect(order(after, (box) => old.has(box.key))).toEqual(order(before, () => true));
  });

  it('a widow who marries again: the two lines over the cards stand at two heights', () => {
    // I1 married I2, I3 and I4; I3 married I5 after I1's death.
    const b = new TreeBuilder(4);
    const man = b.person('M', 1900);
    const [w1, w2, w3] = [b.person('F', 1901), b.person('F', 1902), b.person('F', 1903)];
    b.family(man, w1, [], 1920);
    b.family(man, w2, [], 1925);
    b.family(man, w3, [], 1930);
    b.family(b.person('M', 1899), w2, [], 1940);
    const tree = b.index();
    const layout = layoutOf(tree);
    expect(geometryErrors(tree, layout)).toEqual([]);
    // Three lines over the cards (husbands left, wives right: I5, I1, then
    // I2, I3, I4): to I3 and I4 from I1, to I3 from I5. Lines over each
    // other stand at different heights.
    const arcs = layout.links.filter((l) => l.kind === 'remarriage');
    expect(arcs.length).toBe(3);
    const span = (l: (typeof arcs)[number]): [number, number] => {
      const xs = l.points.map((p) => p.x);
      return [Math.min(...xs), Math.max(...xs)];
    };
    for (const a of arcs) {
      for (const b of arcs) {
        if (a === b) continue;
        const [[a0, a1], [b0, b1]] = [span(a), span(b)];
        if (a0 < b1 && b0 < a1) expect(a.points[1]!.y).not.toBe(b.points[1]!.y);
      }
    }
  });

  it('a line over the cards does not end where the partner’s parents’ line ends', () => {
    const b = new TreeBuilder(3);
    const man = b.person('M', 1900);
    const [w1, w2, w3] = [b.person('F', 1901), b.person('F', 1902), b.person('F', 1903)];
    b.family(man, w1, [], 1920);
    b.family(man, w2, [], 1925);
    b.family(man, w3, [], 1930);
    b.family(b.person('M', 1870), b.person('F', 1871), [w3]);
    const tree = b.index();
    const layout = layoutOf(tree);
    expect(geometryErrors(tree, layout)).toEqual([]);
    expect(audit(tree, layout, 1)).toEqual([]);
  });

  it('a family without parents whose child hangs elsewhere: a reference card, no line from nowhere', () => {
    const tree = makeTree(
      [
        ['I1', 'Bence', 'Kovácsi', 'M', 1900],
        ['I2', 'Anna', 'Szabady', 'F', 1902],
        ['I3', 'Csaba', 'Kovácsi', 'M', 1925],
      ],
      [
        ['F1', ['I1', 'I2'], ['I3']],
        ['F2', [null, null], ['I3']],
      ],
    );
    const layout = layoutOf(tree);
    expect(geometryErrors(tree, layout)).toEqual([]);
    expect(audit(tree, layout, 1)).toEqual([]);
    expect(layout.boxes.some((box) => box.key === 'ref|F2|I3')).toBe(true);
    expect(link(layout, 'cross|F2|I3')).toBeUndefined();
  });
});

// One change as the server makes it (edits.ts): the kinds in turn.
type ChangeKind =
  | 'child'
  | 'partner'
  | 'partner with a child'
  | 'parents'
  | 'parents of an in-law'
  | 'leaf removed';
const KINDS: readonly ChangeKind[] = [
  'child',
  'partner',
  'partner with a child',
  'parents',
  'parents of an in-law',
  'leaf removed',
];

function change(model: ViewModel, kind: ChangeKind, random: () => number): Change | null {
  const pick = <T>(items: readonly T[]): T | undefined =>
    items[Math.floor(random() * items.length)];
  switch (kind) {
    case 'child': {
      const family = pick(model.families);
      return family ? withChild(model, family.id) : null;
    }
    case 'partner':
    case 'partner with a child': {
      const partner = pick(model.persons);
      return partner ? withPartner(model, partner.id, kind === 'partner with a child') : null;
    }
    case 'parents':
    case 'parents of an in-law': {
      const candidates = model.persons.filter(
        (p) => p.famc.length === 0 && (kind === 'parents') !== isInLaw(model, p),
      );
      const child = pick(candidates);
      if (!child) return null;
      const made = withParents(model, child.id);
      return { ...made, what: `${kind} for ${child.id}` };
    }
    case 'leaf removed': {
      const gone = pick(model.persons.filter((p) => p.fams.length === 0));
      return gone ? without(model, gone.id) : null;
    }
  }
}

/** `count` seeded random changes, the kinds in turn. */
function stability(
  model: ViewModel,
  textScale: number,
  viewportWidth: number,
  seed: number,
  count: number,
): { broken: string[]; report: string[]; shares: number[] } {
  const base = layoutOf(indexViewModel(model), textScale, viewportWidth);
  let state = seed;
  const random = (): number => {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    return state / 4294967296;
  };
  const broken: string[] = [];
  const report: string[] = [];
  const shares: number[] = [];
  for (let t = 0; t < count; t++) {
    const made = change(model, KINDS[t % KINDS.length]!, random);
    if (!made) continue;
    const result = compare(model, base, made, textScale, viewportWidth);
    broken.push(...result.broken);
    shares.push(result.share);
    report.push(`${made.what} ${(100 * result.share).toFixed(1)} %`);
  }
  return { broken, report, shares };
}

/** Every change of `changes`, each compared with the tree before it. */
function each(
  model: ViewModel,
  changes: readonly Change[],
  textScale: number,
  viewportWidth: number,
): string[] {
  const base = layoutOf(indexViewModel(model), textScale, viewportWidth);
  return changes.flatMap((made) => compare(model, base, made, textScale, viewportWidth).broken);
}

describe('whole-tree layout: one change at a time keeps rows and their order', () => {
  it('36 seeded random changes to the big sample tree, three times over', () => {
    const model = fixtureModel('big');
    for (const seed of [99, 4242, 12345]) {
      const { broken, report, shares } = stability(model, 1, 1280, seed, 36);
      console.log(
        `[whole-tree] seed ${seed}, cards that moved sideways after one change:`,
        report.join('; '),
      );
      // Only reported, not a limit (see big.test.ts): packing is rigid, and a
      // change in the middle of the map moves what lies on one side of it.
      // What binds is that no card changes its row or its place in the row.
      const sorted = [...shares].sort((a, b) => a - b);
      console.log(
        `[whole-tree] seed ${seed}, of ${sorted.length} changes: median ${(100 * sorted[sorted.length >> 1]!).toFixed(1)} %,`,
        `largest ${(100 * sorted[sorted.length - 1]!).toFixed(1)} %, ${sorted.filter((v) => v > 0.3).length} over 30 %`,
      );
      expect(shares.length).toBe(36);
      expect(broken).toEqual([]);
    }
  }, 240_000);

  it('parents for every one of the 499 people of the big sample tree who have none', () => {
    // The kind of change that carried branches across the map: parents for
    // a root of the map (I57, Vadász Csilla), for the first recorded partner
    // of a couple that hangs under the other partner's parents (I130, Tóth
    // György), for a man's third wife when he hangs under his first wife's
    // parents (I21), for somebody of a separate branch (I52). Each one moved
    // a tree that was joined to the map only by a "máshol a fán" card (the
    // parents of I131) or the rows of a branch.
    const model = fixtureModel('big');
    const without = model.persons.filter((p) => p.famc.length === 0).map((p) => p.id);
    expect(without.length).toBe(499);
    for (const id of ['I57', 'I130', 'I21', 'I52']) expect(without).toContain(id);
    const broken = each(
      model,
      without.map((id) => withParents(model, id)),
      1,
      1280,
    );
    expect(broken).toEqual([]);
  }, 240_000);

  it('a second child for a couple of a line of ancestors above an in-law moves nothing', () => {
    // Was once a defect: the parents of an in-law were
    // cut from their line at its first couple with two or more children, so
    // a second child there (a child for F89, the top couple above I310; a
    // partner with a child for I1288) moved the cut and carried the branch
    // across the map. The cut now depends on the order of record only
    // (forest.ts, detach).
    const model = fixtureModel('big');
    const broken = each(
      model,
      [withChild(model, 'F89'), withChild(model, 'F43'), withPartner(model, 'I1288', true)],
      1,
      1280,
    );
    expect(broken).toEqual([]);
  });

  // A known limitation, kept as an expected failure: a birth year that changes
  // the order of brothers and sisters must change the order of their row,
  // because children stand oldest first, left to right (audit (5) in
  // testing.ts). Both promises cannot hold for such a
  // change; the order of birth wins. The smallest family: a couple with two
  // children, the younger one's birth year set before the elder's. Every
  // birth year that keeps the order of brothers and sisters moves nobody
  // (single-edits.test.ts).
  it.fails(
    'known limitation: a birth year that turns two brothers round turns their row round',
    () => {
      const tree = (born: number) =>
        makeTree(
          [
            ['I1', 'Bence', 'Kovácsi', 'M', 1920],
            ['I2', 'Anna', 'Szabady', 'F', 1922],
            ['I3', 'Csaba', 'Kovácsi', 'M', 1950],
            ['I4', 'Dénes', 'Kovácsi', 'M', born],
          ],
          [['F1', ['I1', 'I2'], ['I3', 'I4']]],
        );
      const row = (layout: WholeLayout): string[] =>
        layout.boxes.filter((box) => box.generation === 1).map((box) => box.key);
      expect(row(layoutOf(tree(1948)))).toEqual(row(layoutOf(tree(1952))));
    },
  );

  it('60 seeded random changes to the small sample tree, at A and at A+ on a phone', () => {
    for (const [scale, width, seed] of [
      [1, 1280, 7],
      [1.25, 390, 11],
    ] as const) {
      const { broken, shares } = stability(fixtureModel('small'), scale, width, seed, 60);
      expect(shares.length).toBe(60);
      expect(broken).toEqual([]);
    }
  });

  it('every change of the kinds that add somebody, on the small sample tree, at A and at A+', () => {
    // Parents for everybody without parents (an in-law or not), a partner
    // with and without a child for everybody, a child for every family.
    const model = fixtureModel('small');
    const changes: Change[] = [
      ...model.persons.filter((p) => p.famc.length === 0).map((p) => withParents(model, p.id)),
      ...model.persons.flatMap((p) => [
        withPartner(model, p.id, false),
        withPartner(model, p.id, true),
      ]),
      ...model.families.map((f) => withChild(model, f.id)),
    ];
    expect(changes.length).toBeGreaterThan(100);
    for (const [scale, width] of [
      [1, 1280],
      [1.25, 390],
    ] as const) {
      expect(each(model, changes, scale, width)).toEqual([]);
    }
  });

  it('parents for the first recorded partner of a couple: the couple stays under her parents', () => {
    // I17 (Szentgyörgyvölgyi-Nagy Maximilián) married I5 (Kovács Erzsébet),
    // a daughter of F1; now his parents are added. The couple keeps hanging
    // under F1, his parents stand beside it.
    const model = fixtureModel('small');
    const m: ViewModel = structuredClone(model);
    const person = (id: string, sex: 'M' | 'F', birthYear: number, given: string): Person => ({
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given, surname: 'Szentgyörgyvölgyi-Nagy' }],
      sex,
      birthYear,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: [],
      fams: ['F15'],
    });
    m.persons.push(person('I42', 'M', 1900, 'Dömötör'), person('I43', 'F', 1904, 'Emőke'));
    m.families.push({ id: 'F15', partners: ['I42', 'I43'], children: ['I17'], marrYear: null });
    m.persons.find((p) => p.id === 'I17')!.famc.push('F15');
    for (const [scale, width] of [
      [1, 1280],
      [1.25, 390],
    ] as const) {
      const before = layoutOf(indexViewModel(model), scale, width);
      const after = layoutOf(indexViewModel(m), scale, width);
      expect(link(after, 'descent|F1|I5')).toBeDefined();
      expect(after.boxes.some((box) => box.key.startsWith('ref|F1|'))).toBe(false);
      // His parents' line is a short line or a "máshol a fán" card under
      // them; every card that was there keeps its row and its place in it.
      const joined =
        link(after, 'cross|F15|I17') !== undefined ||
        after.boxes.some((box) => box.key === 'ref|F15|I17');
      expect(joined).toBe(true);
      const old = new Set(before.boxes.map((box) => box.key));
      const row = (layout: WholeLayout, generation: number): string[] =>
        layout.boxes
          .filter((box) => box.generation === generation && old.has(box.key))
          .map((box) => box.key);
      for (let r = 0; r < before.rows; r++) expect(row(after, r)).toEqual(row(before, r));
      expect(geometryErrors(indexViewModel(m), after, scale)).toEqual([]);
      expect(audit(indexViewModel(m), after, scale)).toEqual([]);
    }
  });

  it('a removed child who was all that joined his mother to the family: she alone moves', () => {
    // I32 (Kovács Bence) is the only child of F11, whose one parent is I33
    // (Orsós Tímea). Without him F11 goes (fewer than two members) and I33
    // has no relative on record: a separate branch of one, in the row of
    // her birth year, to the right of the family (a disconnected group stands
    // as a branch of its own). Nobody else changes row or place in a row.
    const model = fixtureModel('small');
    const m: ViewModel = structuredClone(model);
    m.persons = m.persons.filter((p) => p.id !== 'I32');
    m.families = m.families.filter((f) => f.id !== 'F11');
    for (const f of m.families) f.children = f.children.filter((c) => c !== 'I32');
    m.persons.find((p) => p.id === 'I33')!.fams = [];
    for (const [scale, width] of [
      [1, 1280],
      [1.25, 390],
    ] as const) {
      const before = layoutOf(indexViewModel(model), scale, width);
      const after = layoutOf(indexViewModel(m), scale, width);
      const keep = (key: string): boolean => !/\|I3[23]$/.test(key);
      const row = (layout: WholeLayout, generation: number): string[] =>
        layout.boxes.filter((b) => b.generation === generation && keep(b.key)).map((b) => b.key);
      for (let r = 0; r < before.rows; r++) expect(row(after, r)).toEqual(row(before, r));
      const mother = card(after, 'I33');
      expect(mother.generation).toBe(card(after, 'I30').generation);
      expect(after.labels).toEqual([]);
      expect(mother.x).toBeGreaterThan(Math.max(...personBoxes(before).map((b) => b.x)));
      expect(audit(indexViewModel(m), after, scale)).toEqual([]);
    }
  });
});

/**
 * What breaks the rule after `made`, and after its undo, at A on 1,280 px in
 * Hungarian and at A+ on 390 px in English.
 */
function breaksInBoth(model: ViewModel, made: Change): string[] {
  return (
    [
      [1, 1280, 'hu'],
      [1.25, 390, 'en'],
    ] as const
  ).flatMap(([scale, width, lang]) => {
    const layout = (m: ViewModel): WholeLayout =>
      wholeLayout(indexViewModel(m), {
        cardSize: cardSizes({ textScale: scale, viewportWidth: width, lang }),
        textScale: scale,
      });
    const before = layout(model);
    const after = layout(made.model);
    const undo = { model, what: `undo of ${made.what}`, removed: [] };
    return [
      ...compare(model, before, made, scale, width, after).broken,
      ...compare(made.model, after, undo, scale, width, before).broken,
    ].map((line) => `${lang} ${scale}: ${line}`);
  });
}

/** What breaks the rule after `made`, and after its undo, at A on 1,280 px and at A+ on 390 px. */
function breaks(model: ViewModel, made: Change): string[] {
  return (
    [
      [1, 1280],
      [1.25, 390],
    ] as const
  ).flatMap(([scale, width]) => {
    const before = layoutOf(indexViewModel(model), scale, width);
    const after = layoutOf(indexViewModel(made.model), scale, width);
    const undo = { model, what: `undo of ${made.what}`, removed: [] };
    return [
      ...compare(model, before, made, scale, width, after).broken,
      ...compare(made.model, after, undo, scale, width, before).broken,
    ];
  });
}

describe('whole-tree layout: changes that once moved cards', () => {
  // A man with a family of one parent (a daughter) and a wife (a son).
  const remarried = family(
    [
      ['I1', 'M', 1950],
      ['I2', 'F', 1975],
      ['I3', 'F', 1952],
      ['I4', 'M', 1980],
    ],
    [
      ['F1', 'I1', null, ['I2']],
      ['F2', 'I1', 'I3', ['I4']],
    ],
  );

  it('a partner who takes the free place of an older family of one parent turns nobody round', () => {
    // The app's "also the parent of X?" With the first couple in the middle
    // the older family became the first couple and I3 moved to I1's left.
    expect(breaks(remarried, withSpouseInto(remarried, 'F1')!)).toEqual([]);
  });

  it('a father in the free place of a mother’s older family turns nobody round', () => {
    const model = family(
      [
        ['I1', 'F', 1950],
        ['I2', 'F', 1975],
        ['I3', 'M', 1948],
        ['I4', 'M', 1980],
      ],
      [
        ['F1', null, 'I1', ['I2']],
        ['F2', 'I3', 'I1', ['I4']],
      ],
    );
    expect(breaks(model, withParentInto(model, 'I2')!)).toEqual([]);
  });

  it('removing the first wife of a man who married again turns nobody round', () => {
    // Both of his marriages with a child; she is removed from the tree, or
    // only from the family. Her son stays, under his father's line.
    const model = family(
      [
        ['I1', 'M', 1950],
        ['I2', 'F', 1951],
        ['I3', 'F', 1955],
        ['I4', 'M', 1975],
        ['I5', 'F', 1985],
        ['I6', 'M', 1920],
        ['I7', 'F', 1922],
      ],
      [
        ['F1', 'I1', 'I2', ['I4']],
        ['F2', 'I1', 'I3', ['I5']],
        ['F3', 'I6', 'I7', ['I1']],
      ],
    );
    expect(breaks(model, without(model, 'I2'))).toEqual([]);
    expect(breaks(model, unlinked(model, 'F1', 'I2'))).toEqual([]);
    // The later wife without a child of her own: her family goes with her.
    const childless = structuredClone(model);
    childless.families = childless.families.filter((f) => f.id !== 'F2');
    childless.persons = childless.persons.filter((p) => p.id !== 'I5');
    childless.families.push({ id: 'F2', partners: ['I1', 'I3'], children: [], marrYear: null });
    expect(breaks(childless, without(childless, 'I3'))).toEqual([]);
  });

  it('a change in the main family moves no separate branch to another row', () => {
    // A separate couple with a son, born between the main family's rows.
    // With the median birth year of each row of the main family, a child
    // born in 1950 there, a birth year changed there, or the separate
    // branch's first year cleared moved it a row down. (Now the branch is
    // lined up by its first recorded person, I20, with a year or without:
    // clearing his own year is a known limitation, below; clearing anybody
    // else's moves nobody.)
    const model = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1930],
        ['I4', 'F', 1931],
        ['I5', 'M', 1960],
        ['I20', 'M', 1945],
        ['I21', 'F', 1946],
        ['I22', 'M', 1975],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F2', 'I3', 'I4', ['I5']],
        ['F9', 'I20', 'I21', ['I22']],
      ],
    );
    const child = withChild(model, 'F2');
    child.model.persons.at(-1)!.birthYear = 1950;
    expect(breaks(model, child)).toEqual([]);
    expect(breaks(model, withBirthYear(model, 'I5', 1955))).toEqual([]);
    for (const id of ['I21', 'I22', 'I2', 'I5']) {
      const cleared = withBirthYear(model, id, 0);
      cleared.model.persons.find((p) => p.id === id)!.birthYear = null;
      expect(breaks(model, cleared), id).toEqual([]);
    }
  });

  it('a new bottom row in the main family or in a separate branch moves no branch', () => {
    // With the branch's offset clamped to the rows the two groups had, a
    // child that gave either a new bottom row moved the whole branch a row.
    // A1: a branch born a century after the main family, which gets a third row.
    const younger = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1930],
        ['I4', 'F', 1932],
        ['I20', 'M', 2000],
        ['I21', 'F', 2001],
        ['I22', 'M', 2025],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F9', 'I20', 'I21', ['I22']],
        ['F10', 'I3', 'I4', []],
      ],
    );
    expect(breaks(younger, withChild(younger, 'F10'))).toEqual([]);
    expect(breaks(younger, withChild(younger, 'F9'))).toEqual([]);
    // B1: a branch born two centuries before, which gets a third row.
    const older = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1930],
        ['I4', 'F', 1931],
        ['I5', 'M', 1960],
        ['I20', 'M', 1700],
        ['I21', 'F', 1701],
        ['I22', 'M', 1730],
        ['I23', 'F', 1731],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F2', 'I3', 'I4', ['I5']],
        ['F9', 'I20', 'I21', ['I22']],
        ['F10', 'I22', 'I23', []],
      ],
    );
    expect(breaks(older, withChild(older, 'F10'))).toEqual([]);
    expect(breaks(older, withChild(older, 'F2'))).toEqual([]);
    expect(breaks(older, withParents(older, 'I20'))).toEqual([]);
    // Nobody's birth year known: the two first recorded people stand in one
    // row, so parents on top of the main family move no branch either.
    const undated = structuredClone(older);
    for (const p of undated.persons) p.birthYear = null;
    expect(breaks(undated, withParents(undated, 'I1'))).toEqual([]);
    expect(breaks(undated, withChild(undated, 'F2'))).toEqual([]);
    expect(breaks(undated, withChild(undated, 'F10'))).toEqual([]);
    // The branch stands by its years: two centuries above the main family.
    const layout = layoutOf(indexViewModel(older));
    expect(card(layout, 'I1').generation - card(layout, 'I20').generation).toBe(7);
  });

  it('a separate branch that grows past the main family does not take its place', () => {
    // Two families of four, entered separately. With the largest group first,
    // a child for the separate one made it the family: placed first, and
    // every row with cards of both turned round.
    const of = (born: number): ViewModel =>
      family(
        [
          ['I1', 'M', 1900],
          ['I2', 'F', 1902],
          ['I3', 'M', 1930],
          ['I4', 'F', 1931],
          ['I10', 'M', born],
          ['I11', 'F', born + 1],
          ['I12', 'M', born + 30],
          ['I13', 'F', born + 32],
        ],
        [
          ['F1', 'I1', 'I2', ['I3', 'I4']],
          ['F5', 'I10', 'I11', ['I12', 'I13']],
        ],
      );
    for (const born of [1905, 1850]) {
      const model = of(born);
      expect(breaks(model, withChild(model, 'F5')), `${born}`).toEqual([]);
      expect(breaks(model, withParents(model, 'I10')), `${born}`).toEqual([]);
      // The family recorded first stays the family, left of the branch.
      const layout = layoutOf(indexViewModel(withChild(model, 'F5').model));
      expect(card(layout, 'I1').x).toBeLessThan(card(layout, 'I10').x);
    }
  });

  it('a first dated person in an undated branch, or in an undated family, moves no branch', () => {
    // A separate branch was lined up by years only when both sides had
    // somebody with a known birth year; otherwise its first recorded person
    // stood in the row of the family's. So the first year on either side
    // switched the rule and moved every card of the branch, by up to 12
    // rows. Now each side is lined up by its first recorded person, with a
    // year or without: years count only when both of those two have one.
    const branchUndated = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1930],
        ['I20', 'M', null],
        ['I21', 'F', null],
        ['I22', 'M', null],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F9', 'I20', 'I21', ['I22']],
      ],
    );
    const dated = (made: Change, year: number): Change => {
      made.model.persons.at(-1)!.birthYear = year;
      return { ...made, what: `${made.what}, born ${year}` };
    };
    const familyUndated = family(
      [
        ['I1', 'M', null],
        ['I2', 'F', null],
        ['I3', 'M', null],
        ['I20', 'M', 1900],
        ['I21', 'F', 1902],
        ['I22', 'M', 1930],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F9', 'I20', 'I21', ['I22']],
      ],
    );
    const found = {
      // C1 and C1b: a child of the branch, born long before or after the family.
      C1: breaksInBoth(branchUndated, dated(withChild(branchUndated, 'F9'), 1700)),
      C1b: breaksInBoth(branchUndated, dated(withChild(branchUndated, 'F9'), 1990)),
      // C1c: a partner for the branch's son.
      C1c: breaksInBoth(branchUndated, dated(withPartner(branchUndated, 'I22', false), 1850)),
      // C2: the mirror, the family undated and the branch dated; a child of the family.
      C2: breaksInBoth(familyUndated, dated(withChild(familyUndated, 'F1'), 1700)),
      C2b: breaksInBoth(familyUndated, dated(withChild(familyUndated, 'F1'), 1960)),
    };
    expect(found).toEqual({ C1: [], C1b: [], C1c: [], C2: [], C2b: [] });
  });

  it('a partner or parents for one of several people without a family move none past the others', () => {
    // Groups without any family stood after all others by their own id,
    // and a group with a family by its lowest family id: a partner for I52
    // gave it the newest family, which sorted before every group without
    // one, so I52 jumped ahead of I50 and I51. Now every group stands by
    // the smallest person id it holds, which no addition changes.
    const loners = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1930],
        ['I50', 'M', 1931],
        ['I51', 'F', 1932],
        ['I52', 'M', 1933],
      ],
      [['F1', 'I1', 'I2', ['I3']]],
    );
    const found = {
      // D1: a partner for the last of them; D2: parents for the middle one.
      D1: breaksInBoth(loners, withPartner(loners, 'I52', false)),
      D2: breaksInBoth(loners, withParents(loners, 'I51')),
      // And a partner with a child, and a brother (a family without parents).
      D3: breaksInBoth(loners, withPartner(loners, 'I52', true)),
      D4: breaksInBoth(loners, withSibling(loners, 'I51')),
    };
    expect(found).toEqual({ D1: [], D2: [], D3: [], D4: [] });
  });

  it('a mother for a stepfather’s own child alone moves it past nobody', () => {
    // I3 married I2 (F2), who has a son I4 with I1 (F1); then I3 had a
    // daughter I5 alone (F3): her line starts at his card, left of I4's.
    // A mother for her (the free place of F3, a new I6 at the far right)
    // moved F3's line to I6's card, so I5 went right of I4. Now a family of
    // one parent whose free place is taken by somebody who does not come to
    // stand beside the parent keeps its line at the parent's card.
    const model = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1901],
        ['I4', 'M', 1925],
        ['I5', 'F', 1930],
      ],
      [
        ['F1', 'I1', 'I2', ['I4']],
        ['F2', 'I3', 'I2', []],
        ['F3', 'I3', null, ['I5']],
      ],
    );
    expect({
      mother: breaksInBoth(model, withParentInto(model, 'I5')!),
      partner: breaksInBoth(model, withSpouseInto(model, 'F3')!),
    }).toEqual({ mother: [], partner: [] });
  });

  it('the free place of a family of one parent taken, after earlier children of that parent with a partner (once a known limitation)', () => {
    // I1 had a son with his wife I2 (F1), then a daughter alone (F2). A
    // mother for her (the free place of F2, I5) moved F2's line from I1's
    // card to hers, beyond I2: the daughter went right of the son. Taken the
    // other way round (F1 of one parent, F2 the couple, a wife into F1) the
    // same families come out, with the son first before, so this was kept as
    // a known limitation. The record tells the two apart: the partner who took
    // the free place was entered after the family's first child (I5 after
    // I4 here; in the other, I2 before the couple's son), and in this one a
    // card entered before her (I2) stands between her and I1. Both hold now.
    const model = family(
      [
        ['I1', 'M', 1950],
        ['I2', 'F', 1951],
        ['I3', 'M', 1975],
        ['I4', 'F', 1980],
      ],
      [
        ['F1', 'I1', 'I2', ['I3']],
        ['F2', 'I1', null, ['I4']],
      ],
    );
    const other = family(
      [
        ['I1', 'M', 1950],
        ['I2', 'F', 1951],
        ['I3', 'M', 1975],
        ['I4', 'F', 1980],
      ],
      [
        ['F1', 'I1', null, ['I3']],
        ['F2', 'I1', 'I2', ['I4']],
      ],
    );
    expect({
      later: breaksInBoth(model, withSpouseInto(model, 'F2')!),
      mother: breaksInBoth(model, withParentInto(model, 'I4')!),
      earlier: breaksInBoth(other, withSpouseInto(other, 'F1')!),
    }).toEqual({ later: [], mother: [], earlier: [] });
  });

  it('parents for the root of the family keep the guests of its guests in order (trees grown by the app)', () => {
    // I1 (son of I5 alone) married I6, who has a later husband I7 (son of
    // I8 alone; I8 and I22 are children of a family without parents) and a
    // father I17 alone. I7's line (I8, and above her the family of I8 and
    // I22) stands beside I5 as a guest, and so does I17. The family of I8
    // and I22 starts above I8's row: it went right after I8, before I17;
    // with parents for I5 it goes beside them, after I17.
    const guestOfGuest = family(
      [
        ['I1', 'M', 1900],
        ['I5', 'F', 1873],
        ['I6', 'F', 1899],
        ['I7', 'M', 1901],
        ['I8', 'F', 1874],
        ['I17', 'M', 1872],
        ['I22', 'F', 1872],
      ],
      [
        ['F2', 'I1', 'I6', []],
        ['F3', null, 'I5', ['I1']],
        ['F4', 'I7', 'I6', []],
        ['F5', null, 'I8', ['I7']],
        ['F9', null, null, ['I8', 'I22']],
        ['F12', 'I17', null, ['I6']],
      ],
    );
    // The same two rows up: I2's father I5 (a guest beside I1's father I4)
    // has a mother I9 alone, whose father I14 (with a son I16) stands above
    // her; I5's wife I22 has a father I35 alone.
    const twoUp = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I4', 'M', 1873],
        ['I5', 'M', 1875],
        ['I9', 'F', 1848],
        ['I14', 'M', 1821],
        ['I16', 'M', 1848],
        ['I22', 'F', 1877],
        ['I35', 'M', 1850],
      ],
      [
        ['F1', 'I1', 'I2', []],
        ['F2', 'I4', null, ['I1']],
        ['F3', 'I5', null, ['I2']],
        ['F6', null, 'I9', ['I5']],
        ['F10', 'I14', null, ['I9']],
        ['F11', 'I14', null, ['I16']],
        ['F14', 'I5', 'I22', []],
        ['F23', 'I35', null, ['I22']],
      ],
    );
    expect({
      parents: breaksInBoth(guestOfGuest, withParents(guestOfGuest, 'I5')),
      sibling: breaksInBoth(guestOfGuest, withSibling(guestOfGuest, 'I5')),
      twoUp: breaksInBoth(twoUp, withParents(twoUp, 'I4')),
    }).toEqual({ parents: [], sibling: [], twoUp: [] });
  });

  it('parents for one partner do not take a couple from the other one’s second parent family (audit of the ordering keys)', () => {
    // I7 is a child of F1 and of F2 (born to I1 and I2, brought up by their
    // son I3 and his wife). F1 stands two rows above him, so he and his wife
    // I10 hang under F2, his famc[1]. Parents for I10 have a new family
    // (recorded after everything), at her famc[0]: when the position in each
    // member's own famc came before the order of record, that 0 beat I7's 1
    // and the couple moved under the new parents, past I9 in its row.
    const model = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1925],
        ['I4', 'F', 1926],
        ['I5', 'M', 1930],
        ['I6', 'F', 1931],
        ['I7', 'M', 1952],
        ['I8', 'F', 1950],
        ['I9', 'M', 1955],
        ['I10', 'F', 1953],
      ],
      [
        ['F1', 'I1', 'I2', ['I3', 'I5', 'I7']],
        ['F2', 'I3', 'I4', ['I8', 'I7']],
        ['F3', 'I5', 'I6', ['I9']],
        ['F4', 'I7', 'I10', []],
      ],
    );
    expect(breaksInBoth(model, withParents(model, 'I10'))).toEqual([]);
  });

  it('the check holds the rest of the family to the rule when a removal splits it', () => {
    // I32 was all that joined his mother I33 to the small tree. She may
    // stand elsewhere afterwards; nobody else may. Two cards of row 1 of the
    // family turned round by hand must be found (before, a split let the
    // whole remaining family off).
    const model = fixtureModel('small');
    const made = without(model, 'I32');
    const before = layoutOf(indexViewModel(model));
    const after = layoutOf(indexViewModel(made.model));
    expect(compare(model, before, made, 1, 1280, after).broken).toEqual([]);
    const boxes = [...after.boxes];
    const [i, j] = [
      boxes.findIndex((b) => b.key === 'person|I3'),
      boxes.findIndex((b) => b.key === 'person|I4'),
    ];
    [boxes[i], boxes[j]] = [boxes[j]!, boxes[i]!];
    const turned = { ...after, boxes };
    expect(compare(model, before, made, 1, 1280, turned).broken.length).toBeGreaterThan(0);
  });

  // Known limitations, each kept as an expected failure with the smallest
  // family in which it shows. Each is a change after which the map is still
  // right (everyone once, lines right) but arranged differently than before,
  // because no rule taken from the record can keep both trees in place.

  it.fails(
    'known limitation: removing the partner whose parents a couple hangs under moves the other one',
    () => {
      // C (son of A and B) married E, the middle one of three children of G
      // and H; the couple hangs under C's parents (the HUSB of the record).
      // C removed: E now hangs under her own parents, and children stand
      // oldest first (promise 5), so she stands between her brothers, where
      // she did not before. Nothing on record says where she stood. Taking
      // C out of his family as a child, or as E's partner, does the same.
      const model = family(
        [
          ['A', 'M', 1900],
          ['B', 'F', 1902],
          ['C', 'M', 1930],
          ['G', 'M', 1901],
          ['H', 'F', 1903],
          ['S1', 'M', 1928],
          ['E', 'F', 1931],
          ['S2', 'M', 1934],
          ['K', 'M', 1960],
        ],
        [
          ['F1', 'A', 'B', ['C']],
          ['F2', 'C', 'E', ['K']],
          ['F3', 'G', 'H', ['S1', 'E', 'S2']],
        ],
      );
      expect(breaks(model, without(model, 'C'))).toEqual([]);
    },
  );

  it.fails(
    'known limitation: removing the later wife of a man whose marriages both have children',
    () => {
      // Her family stays (her son is in it) with one parent: its line now
      // starts at the father's card, left of his first marriage's line, so
      // her son stands left of his half-brother. Removing the first wife
      // instead keeps every place (the test above); no order of the cards
      // keeps both, as a couple of two stands as its record has them.
      const model = family(
        [
          ['I1', 'M', 1950],
          ['I2', 'F', 1951],
          ['I3', 'F', 1955],
          ['I4', 'M', 1975],
          ['I5', 'M', 1985],
        ],
        [
          ['F1', 'I1', 'I2', ['I4']],
          ['F2', 'I1', 'I3', ['I5']],
        ],
      );
      expect(breaks(model, without(model, 'I3'))).toEqual([]);
    },
  );

  it.fails(
    'known limitation: the free place of the later of two families of one parent taken, by somebody who stands beside the parent',
    () => {
      // I1 had a son alone (F1), then a daughter alone (F2): both lines start
      // at his card, the one recorded first nearest his partners' side (the
      // right), so the daughter stands left of the son. A mother for the
      // daughter (the free place of F2) stands beside him, and F2's line goes
      // to the gap between the two, right of his card: past F1's. A mother
      // for the son instead (the free place of F1, below) keeps every place.
      // Both changes start from the same tree and each needs the family it
      // takes nearest the gap: no order at the card keeps both (edits.ts,
      // takesPlaceBesideEarlierAlone). The app keeps one family of one parent
      // per person; a person has two only after a removal or in a file made
      // elsewhere.
      const model = family(
        [
          ['I1', 'M', 1950],
          ['I3', 'M', 1975],
          ['I4', 'F', 1980],
        ],
        [
          ['F1', 'I1', null, ['I3']],
          ['F2', 'I1', null, ['I4']],
        ],
      );
      expect(breaks(model, withSpouseInto(model, 'F2')!)).toEqual([]);
    },
  );

  it('the free place of the earlier of two families of one parent taken, beside the parent, keeps every place', () => {
    const model = family(
      [
        ['I1', 'M', 1950],
        ['I3', 'M', 1975],
        ['I4', 'F', 1980],
      ],
      [
        ['F1', 'I1', null, ['I3']],
        ['F2', 'I1', null, ['I4']],
      ],
    );
    expect(breaks(model, withSpouseInto(model, 'F1')!)).toEqual([]);
    expect(breaks(model, withParentInto(model, 'I3')!)).toEqual([]);
  });

  it.fails(
    'known limitation: the birth year of the person a separate branch is lined up by',
    () => {
      // The separate couple stands in the row of its birth years, measured
      // from the main family's first recorded person with a year (I1) to
      // the branch's (I20). Thirty years more for I1 must move the branch a
      // row up against the family, or it would no longer stand by its years.
      // Every other year set or changed moves nobody (single-edits.test.ts).
      const model = family(
        [
          ['I1', 'M', 1900],
          ['I2', 'F', 1902],
          ['I3', 'M', 1930],
          ['I20', 'M', 1931],
          ['I21', 'F', 1932],
        ],
        [
          ['F1', 'I1', 'I2', ['I3']],
          ['F9', 'I20', 'I21', []],
        ],
      );
      expect(breaks(model, withBirthYear(model, 'I1', 1930))).toEqual([]);
    },
  );

  it.fails(
    'known limitation: the birth year of the person a separate branch is lined up by, cleared',
    () => {
      // The same with I20's year cleared: the branch has no year to stand by
      // any more and goes to the family's first row (each side is lined up by
      // its first recorded person, years only when both have one). It must
      // move, or it would not have stood by its years before. Its other
      // people's years count for nothing (see "a change in the main family
      // moves no separate branch to another row" above).
      const model = family(
        [
          ['I1', 'M', 1900],
          ['I2', 'F', 1902],
          ['I3', 'M', 1930],
          ['I20', 'M', 1960],
          ['I21', 'F', 1962],
        ],
        [
          ['F1', 'I1', 'I2', ['I3']],
          ['F9', 'I20', 'I21', []],
        ],
      );
      const cleared = withBirthYear(model, 'I20', 0);
      cleared.model.persons.find((p) => p.id === 'I20')!.birthYear = null;
      expect(breaks(model, cleared)).toEqual([]);
    },
  );

  it.fails(
    'known limitation: a sex corrected so that a couple changes slots turns it round',
    () => {
      // Two men as recorded, the HUSB one corrected to a woman: the server
      // exchanges the two in the record (normalizeSlots), and a couple stands
      // as its record has them (HUSB left, units.ts).
      const model = family(
        [
          ['I1', 'M', 1950],
          ['I2', 'M', 1952],
          ['I3', 'F', 1980],
        ],
        [['F1', 'I1', 'I2', ['I3']]],
      );
      expect(breaks(model, withSex(model, 'I1', 'F'))).toEqual([]);
    },
  );

  it.fails('known limitation: two cousins already on the map made partners', () => {
    // Partners stand side by side; I8 stood between the two cousins, so
    // somebody has to move.
    const model = family(
      [
        ['I1', 'M', 1900],
        ['I2', 'F', 1902],
        ['I3', 'M', 1925],
        ['I4', 'F', 1927],
        ['I5', 'F', 1926],
        ['I6', 'M', 1924],
        ['I7', 'M', 1950],
        ['I8', 'F', 1952],
        ['I9', 'M', 1951],
        ['I10', 'F', 1953],
      ],
      [
        ['F1', 'I1', 'I2', ['I3', 'I4']],
        ['F2', 'I3', 'I5', ['I7', 'I8']],
        ['F3', 'I6', 'I4', ['I9', 'I10']],
      ],
    );
    expect(breaks(model, linkedSpouses(model, 'I7', 'I10'))).toEqual([]);
  });

  it.fails(
    'known limitation: somebody already on the map made the parent of one partner of a couple',
    () => {
      // C and E married (F3); C's mother A and E's father G each have a
      // family of one parent with two children, recorded before. Made the
      // parent of C, A takes C into her family (the server reuses it); made
      // the parent of E, G does the same. Both changes end in the same
      // tree, in which the couple hangs under one of the two families; in
      // the tree before the other change it hung under the other one (the
      // only parents it had), among that family's children by birth year.
      // So one of the two moves it, whatever the rule.
      const both = family(
        [
          ['A', 'F', 1900],
          ['G', 'M', 1901],
          ['X1', 'M', 1928],
          ['X2', 'F', 1934],
          ['Y1', 'M', 1928],
          ['Y2', 'F', 1934],
          ['C', 'M', 1931],
          ['E', 'F', 1932],
        ],
        [
          ['F1', null, 'A', ['X1', 'C', 'X2']],
          ['F2', 'G', null, ['Y1', 'E', 'Y2']],
          ['F3', 'C', 'E', []],
        ],
      );
      const unlinkedFrom = (child: string, familyId: string): ViewModel => {
        const m = structuredClone(both);
        const f = m.families.find((x) => x.id === familyId)!;
        f.children = f.children.filter((c) => c !== child);
        const p = m.persons.find((x) => x.id === child)!;
        p.famc = [];
        return m;
      };
      const noC = unlinkedFrom('C', 'F1');
      const noE = unlinkedFrom('E', 'F2');
      expect([
        ...breaks(noC, linkedParent(noC, 'C', 'A')),
        ...breaks(noE, linkedParent(noE, 'E', 'G')),
      ]).toEqual([]);
    },
  );

  it.fails(
    'known limitation: the only child of a family of one parent removed, when that parent has parents and a partner',
    () => {
      // I1 had a son I2 alone (F1), then married I9 (F4); his parents (F2)
      // were recorded after F1, hers (F3) before F4: so the couple hangs
      // under hers (parents recorded after a member's first family come
      // last, so that adding them moves nobody). I2 removed: F1 goes (one
      // member left), and the tree is the one in which F1 never was: both
      // partners' parents were recorded before their first family, and the
      // couple hangs under the first recorded partner's (the layout's rule
      // for a tie, forest.ts). Nothing on record says that a
      // family once stood before F4; the two rules disagree on this removal.
      const model = family(
        [
          ['I1', 'M', 1950],
          ['I2', 'M', 1972],
          ['I3', 'M', 1920],
          ['I4', 'F', 1922],
          ['I5', 'M', 1948],
          ['I7', 'M', 1921],
          ['I8', 'F', 1923],
          ['I9', 'F', 1952],
          ['I10', 'F', 1949],
          ['I11', 'M', 1980],
        ],
        [
          ['F1', 'I1', null, ['I2']],
          ['F2', 'I3', 'I4', ['I5', 'I1']],
          ['F3', 'I7', 'I8', ['I10', 'I9']],
          ['F4', 'I1', 'I9', ['I11']],
        ],
      );
      expect(breaks(model, without(model, 'I2'))).toEqual([]);
    },
  );

  it.fails(
    'known limitation: the first recorded person of a separate branch removed: the branches stand by the next one',
    () => {
      // Two separate branches beside the family: I10 (a child, entered
      // first; his parents I30 and I31 were added later) and I20 alone.
      // Branches stand in the order of record, by the first recorded person
      // of each (units.ts): I10 before I20. Without I10 the first branch's
      // first recorded person is I30, after I20, and the tree is the one in
      // which I30 and I31 were entered after I20: there I20 stands first,
      // and a partner or a child added to either must not change that (see
      // "a partner or parents for one of several people without a family"
      // above). So this removal must turn the two branches round.
      const model = family(
        [
          ['I1', 'M', 1900],
          ['I2', 'F', 1902],
          ['I3', 'M', 1930],
          ['I10', 'M', 1960],
          ['I20', 'F', 1931],
          ['I30', 'M', 1930],
          ['I31', 'F', 1932],
        ],
        [
          ['F1', 'I1', 'I2', ['I3']],
          ['F10', 'I30', 'I31', ['I10']],
        ],
      );
      expect(breaks(model, without(model, 'I10'))).toEqual([]);
    },
  );
});
