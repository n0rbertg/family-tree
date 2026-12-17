// The standard view must not change by a byte when the whole-tree view is
// added. The layouts of every person of both sample trees, and of the small
// test tree, are hashed here; the digests were computed from the untouched
// engine before the whole-tree view was added. A digest that
// changes means the standard layout changed: that needs its own decision,
// not a new number pasted in here.
import { createHash } from 'node:crypto';
import { describe, expect, it } from 'vitest';
import type { LayoutOptions } from './engine';
import type { TreeIndex } from './model';
import { sampleTree } from './testing';
import { topolaEngine } from './topola-engine';
import { anchors, cardSizes, fixture, type FixtureName } from './whole/testing';

interface Variant {
  name: string;
  viewportWidth: number;
  textScale: number;
  generations: number;
  ghostParents: boolean;
}

/** What the view asks for on a desktop and on a phone (TreeView.svelte). */
const EVERY_PERSON: Variant[] = [
  { name: 'desktop A 2/2', viewportWidth: 1280, textScale: 1, generations: 2, ghostParents: true },
  {
    name: 'desktop A+ 3/3',
    viewportWidth: 1280,
    textScale: 1.25,
    generations: 3,
    ghostParents: true,
  },
  { name: 'phone A 1/1', viewportWidth: 390, textScale: 1, generations: 1, ghostParents: true },
  { name: 'phone A+ 1/1', viewportWidth: 390, textScale: 1.25, generations: 1, ghostParents: true },
];

/** More variants for the named people: 2 and 3 generations, phone and desktop, A and A+. */
const NAMED: Variant[] = [];
for (const generations of [2, 3]) {
  for (const viewportWidth of [390, 1280]) {
    for (const textScale of [1, 1.25]) {
      NAMED.push({
        name: `${viewportWidth} ${textScale} ${generations}/${generations}`,
        viewportWidth,
        textScale,
        generations,
        ghostParents: true,
      });
    }
  }
}
NAMED.push({
  name: 'viewer 1280 1 2/2',
  viewportWidth: 1280,
  textScale: 1,
  generations: 2,
  ghostParents: false,
});

function options(variant: Variant): LayoutOptions {
  return {
    generationsUp: variant.generations,
    generationsDown: variant.generations,
    cardSize: cardSizes({ textScale: variant.textScale, viewportWidth: variant.viewportWidth }),
    textScale: variant.textScale,
    ghostParents: variant.ghostParents,
    partnerAncestors: false,
    siblings: true,
  };
}

function digest(index: TreeIndex, people: readonly string[], variants: readonly Variant[]): string {
  const hash = createHash('sha256');
  for (const variant of variants) {
    const opts = options(variant);
    for (const id of people) {
      hash.update(`${variant.name}|${id}|`);
      hash.update(JSON.stringify(topolaEngine.layout(index, id, opts)));
      hash.update('\n');
    }
  }
  return hash.digest('hex');
}

function everybody(index: TreeIndex): string[] {
  return [...index.persons.keys()].sort();
}

function named(name: FixtureName): string[] {
  return [...new Set(Object.values(anchors(name)).flat())].sort();
}

/**
 * Computed before the whole-tree view was added (see the top of the file).
 * "big, every person" was computed again when the fixture generator's list
 * of first names lost one name (one more invented name took its place): the
 * standard layout places some cards by data that includes the names, so the
 * digest follows the sample data. With the old name put back into the new sample, the engine
 * gave the old digest exactly, so the engine itself did not change.
 */
const GOLDEN: Record<string, string> = {
  'sample, every person, named variants':
    'e62a9f1b9ac8bb425ea7d7238d8f94d9b8c20f9ce0fe150a9d836c55170d7984',
  'small, every person': '801c0b9e47864df77417c477bef9390a47a7c96542a0b1759b1ffadc2a33122b',
  'small, every person, named variants':
    '9be0c65b064ddebe18c4268589ca1f9b0756978a79c078c03c6e3c99f98e2c30',
  'big, every person': '0332f1f9cb22195b7fd002fba9e236737ccf49374cdec9cd66a8e227d6920b12',
  'big, anchors, named variants':
    '0fb5e03affc050ef93dd942ba81b8fe0da2fd098f082d9a565ad8818418bfd8b',
};

describe('the standard layout is unchanged', () => {
  const check = (name: string, value: string): void => {
    expect.soft(value, name).toBe(GOLDEN[name]);
  };

  it('for the small test tree', () => {
    const tree = sampleTree();
    check('sample, every person, named variants', digest(tree, everybody(tree), NAMED));
  });

  it('for every person of the small sample tree', () => {
    const small = fixture('small');
    expect(small.persons.size).toBe(41);
    check('small, every person', digest(small, everybody(small), EVERY_PERSON));
    check('small, every person, named variants', digest(small, everybody(small), NAMED));
  });

  it('for every person of the big sample tree', { timeout: 600_000 }, () => {
    const big = fixture('big');
    expect(big.persons.size).toBe(2000);
    check('big, every person', digest(big, everybody(big), EVERY_PERSON));
    check('big, anchors, named variants', digest(big, named('big'), NAMED));
  });
});
