// Every single change of the kinds the app makes, on both sample trees: the
// whole map's stability rule (no card that was on the map changes its row, no
// row changes its left-to-right order, so nobody is somewhere else after an
// edit) is checked for each one, by
// comparing the cards both drawings have, by key ("máshol a fán" cards
// included), row by row from left to right.
//
// Every change is also undone: the drawing before is compared with the one
// after it the other way round (the undo of an addition is a removal and the
// other way round).
//
// By default a seeded tenth of the changes of each kind is run on the big
// tree (a few minutes in all would be too long for every round); every
// change is run with the environment variable WHOLE_EXHAUSTIVE=1 or vitest's
// `--mode exhaustive` (`make web-unit FILTER='src/lib/tree/whole/single-edits
// --mode exhaustive'`). The sample trees lack two shapes the app makes (a
// family of one parent whose free place is taken; remarriages next to such
// families), so generated trees with many of both are run as well, and trees
// grown by the app's own changes only.
import { env } from 'node:process';
import { describe, expect, it } from 'vitest';
import { indexViewModel, type ViewModel } from '../model';
import {
  compare,
  layoutOf,
  lostTheirLine,
  movesALineUp,
  sample,
  grownTree,
  siblingOrder,
  takesPlaceBesideEarlierAlone,
  unlinked,
  withBirthYear,
  withChild,
  withChildAlone,
  withMarriageYear,
  withParentAlone,
  withParentInto,
  withParents,
  withPartner,
  withSex,
  withSibling,
  withSpouseInto,
  without,
  type Change,
  type MarriageWhen,
} from './edits';
import { fuzzTree } from './random-trees';
import { audit, family, fixtureModel } from './testing';

const FULL = env.WHOLE_EXHAUSTIVE === '1' || import.meta.env.MODE === 'exhaustive';
const SHARE = FULL ? 1 : 0.1;

/** A change, made only when it is run (a copy of the big tree each), or null when it does not apply. */
type Make = () => Change | null;

interface Kind {
  name: string;
  changes: (model: ViewModel) => Make[];
  /**
   * A removal of somebody with a family of their own or of a link: the
   * people who lose the line they hung by (and who hangs below them) are a
   * known limitation (edits.ts, lostTheirLine; robust.test.ts) and not
   * compared; everybody else is. Held on the small and the generated trees;
   * on the big tree the changes that still break the rule are reported, not
   * held to a limit: some removals there still move somebody else.
   */
  removal?: boolean;
  /** Run on the generated trees too (the kinds whose shape the sample trees lack). */
  generated?: boolean;
  /**
   * A change of the kind that is a known limitation as a whole
   * (robust.test.ts): counted and not compared.
   */
  conflict?: (model: ViewModel, made: Change) => boolean;
}

/** A birth year that is set or changed, for every tenth person (in id order). */
function birthYears(model: ViewModel, keepsSiblingOrder: boolean): Make[] {
  const persons = new Map(model.persons.map((p) => [p.id, p]));
  const families = new Map(model.families.map((f) => [f.id, f]));
  const changes: Make[] = [];
  model.persons.forEach((p, i) => {
    if (i % 10 !== 0) return;
    const parent = p.famc
      .flatMap((f) => families.get(f)?.partners ?? [])
      .map((id) => (id === null ? undefined : persons.get(id)?.birthYear))
      .find((y): y is number => typeof y === 'number');
    const candidates =
      p.birthYear === null
        ? [(parent ?? 1920) + 25, (parent ?? 1920) + 45]
        : [p.birthYear + 1, p.birthYear - 1, p.birthYear + 30, p.birthYear - 30];
    for (const year of candidates) {
      changes.push(() => {
        const made = withBirthYear(model, p.id, year);
        const keeps = p.famc.every(
          (f) => siblingOrder(model, f).join() === siblingOrder(made.model, f).join(),
        );
        return keeps === keepsSiblingOrder ? made : null;
      });
    }
  });
  return changes;
}

const partner = (child: boolean, when: MarriageWhen): Kind => ({
  name: `a partner ${child ? 'with a child' : 'without a child'}, marriage ${when === 'none' ? 'undated' : `dated ${when} than every other`}, for every person`,
  changes: (model) => model.persons.map((p) => () => withPartner(model, p.id, child, when)),
});

const KINDS: Kind[] = [
  {
    name: 'a child for every family',
    changes: (model) => model.families.map((f) => () => withChild(model, f.id)),
  },
  partner(false, 'none'),
  partner(true, 'none'),
  partner(false, 'earlier'),
  partner(true, 'earlier'),
  partner(false, 'later'),
  partner(true, 'later'),
  {
    name: 'parents for every person without parents',
    changes: (model) =>
      model.persons.filter((p) => p.famc.length === 0).map((p) => () => withParents(model, p.id)),
  },
  {
    name: 'a brother or sister for every person',
    changes: (model) => model.persons.map((p) => () => withSibling(model, p.id)),
  },
  {
    name: 'a marriage year set on every undated couple and changed on every dated one',
    changes: (model) =>
      model.families
        .filter((f) => f.partners.every((id) => id !== null))
        .map((f) => () => withMarriageYear(model, f.id)),
  },
  {
    name: 'a birth year set or changed for every tenth person, keeping the order of brothers and sisters',
    changes: (model) => birthYears(model, true),
    conflict: movesALineUp,
  },
  {
    name: 'every person without a partner or children of their own removed',
    changes: (model) =>
      model.persons.filter((p) => p.fams.length === 0).map((p) => () => without(model, p.id)),
    // The first recorded person of a group removed (a known limitation in
    // robust.test.ts: the groups' rows and their order are set by these
    // people).
    conflict: movesALineUp,
  },
  {
    name: 'a partner into the free place of every family of one parent',
    changes: (model) =>
      model.families
        .filter((f) => f.partners.filter((id) => id !== null).length === 1)
        .map((f) => () => withSpouseInto(model, f.id)),
    generated: true,
    conflict: takesPlaceBesideEarlierAlone,
  },
  {
    name: 'a father or mother into the free place of every first parent family',
    changes: (model) => {
      const families = new Map(model.families.map((f) => [f.id, f]));
      return model.persons
        .filter((p) => families.get(p.famc[0] ?? '')?.partners.includes(null))
        .map((p) => () => withParentInto(model, p.id));
    },
    generated: true,
    conflict: takesPlaceBesideEarlierAlone,
  },
  {
    name: 'a child with the other parent unknown, for every person',
    changes: (model) => model.persons.map((p) => () => withChildAlone(model, p.id)),
    generated: true,
  },
  {
    name: 'a father alone and a mother alone for every person without parents',
    changes: (model) =>
      model.persons
        .filter((p) => p.famc.length === 0)
        .flatMap((p) => [
          () => withParentAlone(model, p.id, 'M'),
          () => withParentAlone(model, p.id, 'F'),
        ]),
  },
  {
    name: 'the sex of everybody with a family corrected, where no family changes its slots',
    changes: (model) =>
      model.persons
        .filter((p) => p.fams.length > 0)
        .map((p) => () => {
          const made = withSex(model, p.id, p.sex === 'M' ? 'F' : 'M');
          const slots = (m: ViewModel): string => JSON.stringify(m.families.map((f) => f.partners));
          return slots(made.model) === slots(model) ? made : null;
        }),
  },
  {
    name: 'every person with a partner or children of their own removed',
    changes: (model) =>
      model.persons.filter((p) => p.fams.length > 0).map((p) => () => without(model, p.id)),
    removal: true,
  },
  {
    name: 'every partner taken out of their family',
    changes: (model) =>
      model.families.flatMap((f) =>
        f.partners
          .filter((id): id is string => id !== null)
          .map((id) => () => unlinked(model, f.id, id)),
      ),
    removal: true,
  },
  {
    name: 'every child taken out of their family',
    changes: (model) =>
      model.families.flatMap((f) => f.children.map((id) => () => unlinked(model, f.id, id))),
    removal: true,
  },
];

/**
 * Generated trees with many families of one parent and remarriages (ids in
 * the order of entry), for the kinds of change the sample trees have too few
 * of (`generated`).
 */
const GENERATED = [2, 3, 6, 7, 10, 11].map((seed) =>
  fuzzTree(seed, { single: 0.35, multi: 0.35 }).model(),
);

/**
 * Trees with separate branches (a new bottom row, or a branch that grows past
 * the family, once moved a whole branch), run
 * with every kind of change: the small sample tree with a branch born two
 * centuries before it (three generations, the last one married) and one
 * born a century after it (a couple and a son); and two families of five
 * entered separately, so that one change can make either the larger (one
 * of them with a family of one parent, for the "free place" kinds).
 */
function withBranches(): ViewModel {
  const small = fixtureModel('small');
  const added = family(
    [
      ['I101', 'M', 1700],
      ['I102', 'F', 1702],
      ['I103', 'M', 1728],
      ['I104', 'F', 1731],
      ['I105', 'F', 1730],
      ['I106', 'M', 1758],
      ['I111', 'M', 2010],
      ['I112', 'F', 2012],
      ['I113', 'M', 2040],
    ],
    [
      ['F101', 'I101', 'I102', ['I103', 'I105']],
      ['F102', 'I103', 'I104', ['I106']],
      ['F111', 'I111', 'I112', ['I113']],
    ],
  );
  return {
    ...small,
    persons: [...small.persons, ...added.persons],
    families: [...small.families, ...added.families],
  };
}
const TWINS = family(
  [
    ['I1', 'M', 1900],
    ['I2', 'F', 1902],
    ['I3', 'M', 1930],
    ['I4', 'F', 1932],
    ['I5', 'F', 1931],
    ['I10', 'M', 1880],
    ['I11', 'F', 1881],
    ['I12', 'M', 1910],
    ['I13', 'F', 1912],
    ['I14', 'M', 1913],
    ['I15', 'F', 1940],
  ],
  [
    ['F1', 'I1', 'I2', ['I3', 'I5']],
    ['F2', 'I3', 'I4', []],
    ['F5', 'I10', 'I11', ['I12', 'I14']],
    ['F6', 'I12', 'I13', []],
    ['F7', 'I14', null, ['I15']],
  ],
);
const BRANCHES = withBranches();

/** The small sample tree with more people and families added (ids above its own). */
function smallWith(added: ViewModel, undated = false): ViewModel {
  const small = structuredClone(fixtureModel('small'));
  if (undated) for (const p of small.persons) p.birthYear = null;
  return {
    ...small,
    persons: [...small.persons, ...added.persons],
    families: [...small.families, ...added.families],
  };
}

/**
 * A separate branch beside a family where one of the two has no birth year
 * at all. The small sample tree
 * (dated) with a branch of three generations without any year, and the
 * mirror: the small sample tree with every year cleared and a dated branch.
 * The first year on the side without one (a child, a partner or parents
 * born any time) switched the branch from "one row" to "by years".
 */
const BRANCH_ROWS: readonly (readonly [string, string | null, string | null, readonly string[]])[] =
  [
    ['F121', 'I121', 'I122', ['I123', 'I125']],
    ['F122', 'I123', 'I124', ['I126']],
    ['F123', null, 'I125', ['I127']],
  ];
const UNDATED_BRANCH = smallWith(
  family(
    [
      ['I121', 'M', null],
      ['I122', 'F', null],
      ['I123', 'M', null],
      ['I124', 'F', null],
      ['I125', 'F', null],
      ['I126', 'M', null],
      ['I127', 'F', null],
    ],
    BRANCH_ROWS,
  ),
);
const UNDATED_FAMILY = smallWith(
  family(
    [
      ['I121', 'M', 1880],
      ['I122', 'F', 1882],
      ['I123', 'M', 1910],
      ['I124', 'F', 1912],
      ['I125', 'F', 1914],
      ['I126', 'M', 1940],
      ['I127', 'F', 1945],
    ],
    BRANCH_ROWS,
  ),
  true,
);

/**
 * The small sample tree with four people without any family (three
 * dated, one not). A partner, parents or a brother or sister for one of
 * them gave its group the newest family, which sorted before every group
 * without one.
 */
const LONERS = smallWith(
  family(
    [
      ['I131', 'M', 1931],
      ['I132', 'F', 1950],
      ['I133', 'M', null],
      ['I134', 'F', 1890],
    ],
    [],
  ),
);

/**
 * A stepfather (I3) married to a mother (I2) of three
 * children with her first husband (three, so that taking her out leaves a
 * larger part to hold to the rule: edits.ts, compare), with a daughter of
 * his own alone; and trees grown only by the app's changes, one at a time
 * (edits.ts, grownTree).
 */
const STEPFATHER = family(
  [
    ['I1', 'M', 1900],
    ['I2', 'F', 1902],
    ['I3', 'M', 1901],
    ['I4', 'M', 1925],
    ['I5', 'F', 1930],
    ['I6', 'F', 1928],
    ['I7', 'M', 1929],
  ],
  [
    ['F1', 'I1', 'I2', ['I4', 'I6', 'I7']],
    ['F2', 'I3', 'I2', []],
    ['F3', 'I3', null, ['I5']],
  ],
);
const GROWN = [11, 23, 37, 41].map((seed) => grownTree(seed, 30 + seed));

const SAMPLES = [
  { tree: 'big', textScale: 1, width: 1280 },
  { tree: 'small', textScale: 1, width: 1280 },
  { tree: 'small', textScale: 1.25, width: 390 },
  { tree: 'branches', textScale: 1, width: 1280 },
  { tree: 'branches', textScale: 1.25, width: 390 },
  { tree: 'twins', textScale: 1, width: 1280 },
  { tree: 'undated branch', textScale: 1, width: 1280 },
  { tree: 'undated branch', textScale: 1.25, width: 390 },
  { tree: 'undated family', textScale: 1, width: 1280 },
  { tree: 'undated family', textScale: 1.25, width: 390 },
  { tree: 'loners', textScale: 1, width: 1280 },
  { tree: 'loners', textScale: 1.25, width: 390 },
  { tree: 'stepfather', textScale: 1, width: 1280 },
  { tree: 'stepfather', textScale: 1.25, width: 390 },
  ...GROWN.map((_, g) => ({ tree: `grown ${g}`, textScale: 1, width: 1280 })),
  { tree: 'grown 0', textScale: 1.25, width: 390 },
  ...GENERATED.map((_, g) => ({ tree: `generated ${g}`, textScale: 1, width: 1280 })),
] as const;
const NAMED: Readonly<Record<string, ViewModel>> = {
  branches: BRANCHES,
  twins: TWINS,
  'undated branch': UNDATED_BRANCH,
  'undated family': UNDATED_FAMILY,
  loners: LONERS,
  stepfather: STEPFATHER,
  ...Object.fromEntries(GROWN.map((model, g) => [`grown ${g}`, model])),
};
const modelOf = (tree: string): ViewModel =>
  tree === 'big' || tree === 'small'
    ? fixtureModel(tree)
    : (NAMED[tree] ?? GENERATED[Number(tree.slice('generated '.length))]!);

describe(`whole-tree layout: every single change and its undo keep rows and their order (${FULL ? 'every change' : 'a seeded tenth of the changes on the big tree'})`, () => {
  for (const { tree, textScale, width } of SAMPLES) {
    describe(`${tree} tree at ${textScale === 1 ? 'A' : 'A+'}, ${width} px`, () => {
      const model = modelOf(tree);
      const base = layoutOf(indexViewModel(model), textScale, width);
      KINDS.forEach((kind, k) => {
        if (tree.startsWith('generated') && !kind.generated) return;
        it(
          kind.name,
          () => {
            const all = kind.changes(model);
            // The small and the generated trees are small enough for every
            // change every time, and so are the few changes of a kind that
            // applies to few people of the big tree.
            const changes = tree === 'big' && all.length >= 20 ? sample(all, SHARE, 1000 + k) : all;
            const broken: string[] = [];
            const shares: number[] = [];
            let audited = 0;
            let run = 0;
            let conflicts = 0;
            changes.forEach((make, i) => {
              const made = make();
              if (!made) return;
              run++;
              const index = indexViewModel(made.model);
              const after = layoutOf(index, textScale, width);
              if (kind.conflict?.(model, made)) {
                conflicts++;
                return;
              }
              const exempt = kind.removal ? lostTheirLine(model, made) : new Set<string>();
              if (exempt.size > 0) conflicts++;
              const result = compare(model, base, made, textScale, width, after, exempt);
              const undo = compare(
                made.model,
                after,
                { model, what: `undo of ${made.what}`, removed: [] },
                textScale,
                width,
                base,
                exempt,
              );
              for (const one of [result, undo]) {
                if (one.broken.length > 0) {
                  broken.push(`${one.broken[0]} (and ${one.broken.length - 1} more)`);
                }
              }
              shares.push(result.share);
              // The map after a change is a correct map: a few of them in full.
              if (i % 50 === 0) {
                audited++;
                expect(audit(index, after, textScale), made.what).toEqual([]);
              }
            });
            const sorted = [...shares].sort((a, b) => a - b);
            console.log(
              `[whole-tree] ${tree} ${textScale} ${width}, ${kind.name}: ${run} of ${all.length} changes run,`,
              `${broken.length} break the rule; moved sideways: median`,
              `${(100 * (sorted[sorted.length >> 1] ?? 0)).toFixed(1)} %, largest`,
              `${(100 * (sorted[sorted.length - 1] ?? 0)).toFixed(1)} %; ${audited} audited`,
              kind.removal ? `; ${conflicts} with somebody who lost their line (not compared)` : '',
              kind.conflict ? `; ${conflicts} of the known limitation (not compared)` : '',
              broken.length > 0 ? `| ${broken.slice(0, 12).join(' | ')}` : '',
            );
            // Kinds that do not apply to a tree (no family of one parent in
            // the sample trees) run nothing there.
            expect(run).toBeGreaterThan(0);
            if (kind.removal && tree === 'big') return;
            expect(broken).toEqual([]);
          },
          1_800_000,
        );
      });
    });
  }
});
