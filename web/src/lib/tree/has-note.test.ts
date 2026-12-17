// `hasNote` (who has a note, so that the side panel can keep its room)
// travels in the tree's model for the side panel only. No layout may read
// it: a note written or removed must not move a single card, in the usual
// view or on the whole map.
import { describe, expect, it } from 'vitest';
import { adaptViewModel } from './adapter';
import type { LayoutOptions } from './engine';
import type { TreeIndex, ViewModel } from './model';
import { topolaEngine } from './topola-engine';
import { wholeLayout } from './whole/layout';
import { cardSizes, fixtureModel } from './whole/testing';

/** The small sample tree through the adapter, with every person's mark set as `mark` says. */
function tree(mark: (id: string) => boolean): TreeIndex {
  const model: ViewModel = structuredClone(fixtureModel('small'));
  for (const person of model.persons) {
    delete person.hasNote;
    if (mark(person.id)) person.hasNote = true;
  }
  return adaptViewModel(model).index;
}

describe('who has a note is not part of any layout', () => {
  const none = tree(() => false);
  const all = tree(() => true);
  const some = tree((id) => Number(id.slice(1)) % 2 === 0);

  it('the sample tree has marks to begin with', () => {
    const marked = fixtureModel('small').persons.filter((p) => p.hasNote === true);
    expect(marked.length).toBeGreaterThan(0);
    expect([...all.persons.values()].every((p) => p.hasNote === true)).toBe(true);
    expect([...none.persons.values()].some((p) => 'hasNote' in p)).toBe(false);
  });

  it('the usual view: the same boxes and lines with and without notes', () => {
    for (const [viewportWidth, textScale] of [
      [1280, 1],
      [390, 1.25],
    ] as const) {
      const opts: LayoutOptions = {
        generationsUp: 2,
        generationsDown: 2,
        cardSize: cardSizes({ textScale, viewportWidth }),
        textScale,
        ghostParents: true,
        partnerAncestors: false,
        siblings: true,
      };
      for (const id of none.persons.keys()) {
        const plain = JSON.stringify(topolaEngine.layout(none, id, opts));
        expect(JSON.stringify(topolaEngine.layout(all, id, opts)), id).toBe(plain);
        expect(JSON.stringify(topolaEngine.layout(some, id, opts)), id).toBe(plain);
      }
    }
  });

  it('the whole map: the same boxes and lines with and without notes', () => {
    for (const textScale of [1, 1.25]) {
      const opts = { cardSize: cardSizes({ textScale, viewportWidth: 1280 }), textScale };
      const plain = wholeLayout(none, opts);
      for (const other of [all, some]) {
        const marked = wholeLayout(other, opts);
        expect(JSON.stringify(marked.boxes)).toBe(JSON.stringify(plain.boxes));
        expect(JSON.stringify(marked.links)).toBe(JSON.stringify(plain.links));
        expect(marked.bounds).toEqual(plain.bounds);
      }
    }
  });
});
