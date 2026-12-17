import { describe, expect, it } from 'vitest';
import {
  cardMetrics,
  fitLabelCard,
  fitPersonCard,
  fixedMeasurer,
  shortenName,
  truncate,
} from './card-metrics';
import { rectOf, type Box, type TreeLayout } from './engine';
import { fullName, initials, nameLines, yearsText } from './names';
import { sampleTree } from './testing';
import { anchorTransform } from './whole/keep';
import {
  constrain,
  contains,
  drawnRect,
  ensureVisible,
  fitTransform,
  hiddenCards,
  homeTransform,
  intersects,
  minScale,
  revealTransform,
  shownRect,
  type Transform,
  type Viewport,
} from './viewport';

const tree = sampleTree();
const botond = tree.persons.get('P')!;

function viewport(width: number, height: number): Viewport {
  return { width, height, inset: { top: 0, right: 0, bottom: 0, left: 0 } };
}

/** A row of `count` people, 160 wide and 20 apart, the focus person first. */
function row(count: number): TreeLayout {
  const boxes = Array.from({ length: count }, (_, i) => ({
    key: `n${i}`,
    kind: 'person' as const,
    personId: `I${i}`,
    focus: i === 0,
    copies: 1,
    generation: i === 0 ? 0 : 1,
    x: i === 0 ? -80 : (i - 1) * 180 - 80,
    y: i === 0 ? -41 : 97,
    width: 160,
    height: 82,
  }));
  const right = Math.max(...boxes.map((box) => box.x + box.width));
  return {
    engine: 'test',
    boxes,
    links: [],
    bounds: { x: -80, y: -41, width: right + 80, height: 220 },
    problems: [],
  };
}

/** A layout from boxes given as [key, generation, x, width, kind?]; the focus person is `me`. */
function boxesLayout(
  specs: readonly (readonly [string, number, number, number, ('ghost' | 'unknown' | 'sibling')?])[],
): TreeLayout {
  const boxes = specs.map(([key, generation, x, width, kind]): Box => {
    const base = { key, generation, x, y: generation * 140 - 41, width, height: 82 };
    if (kind === 'ghost') {
      return { ...base, kind, ghost: 'father', childId: 'me', familyId: null };
    }
    if (kind === 'unknown') return { ...base, kind, familyId: 'F' };
    if (kind === 'sibling') {
      return { ...base, kind: 'person', personId: key, focus: false, copies: 1, sibling: true };
    }
    return { ...base, kind: 'person', personId: key, focus: key === 'me', copies: 1 };
  });
  return { engine: 'test', boxes, links: [], bounds: rectOf(boxes), problems: [] };
}

/** Whether a box is completely inside the usable part of the window. */
function inView(box: Box, view: Transform, size: Viewport): boolean {
  const left = box.x * view.k + view.x;
  const top = box.y * view.k + view.y;
  return (
    left >= 7.5 &&
    left + box.width * view.k <= size.width - 7.5 &&
    top >= 7.5 &&
    top + box.height * view.k <= size.height - 7.5
  );
}

describe('names', () => {
  it('orders the name by language', () => {
    expect(nameLines(botond, 'hu')).toEqual(['Vadas', 'Botond']);
    expect(nameLines(botond, 'en')).toEqual(['Botond', 'Vadas']);
    expect(fullName(botond, 'hu')).toBe('Vadas Botond');
    expect(initials(botond, 'hu')).toBe('VB');
    expect(
      initials({ ...botond, names: [{ type: 'birth', given: 'ödön', surname: 'őri' }] }, 'hu'),
    ).toBe('ŐÖ');
  });

  it('copes with partial and missing names', () => {
    expect(nameLines({ ...botond, names: [{ type: 'birth', given: 'Botond' }] }, 'hu')).toEqual([
      'Botond',
    ]);
    expect(
      nameLines({ ...botond, names: [{ type: 'married', full: 'Vadas Botondné' }] }, 'en'),
    ).toEqual(['Vadas Botondné']);
    expect(nameLines({ ...botond, names: [] }, 'hu')).toEqual([]);
  });

  it('marks the dead with a cross, never with a guess', () => {
    expect(yearsText({ ...botond, birthYear: 1946 })).toBe('1946');
    expect(yearsText({ ...botond, birthYear: 1946, deathYear: 2019, deceased: true })).toBe(
      '1946–\u200a†2019',
    );
    expect(yearsText({ ...botond, birthYear: 1910, deceased: true })).toBe('1910–\u200a†');
    expect(yearsText({ ...botond, birthYear: null, deceased: true })).toBe('†');
    expect(yearsText({ ...botond, birthYear: null, deathYear: 1950, deceased: true })).toBe(
      '†1950',
    );
    expect(yearsText({ ...botond, birthYear: null })).toBe('');
  });
});

describe('card metrics', () => {
  it('keeps cards at least 150 x 72 px with 18 px text, and scales with A+', () => {
    for (const viewportWidth of [390, 1280]) {
      const normal = cardMetrics({ textScale: 1, viewportWidth });
      const large = cardMetrics({ textScale: 1.25, viewportWidth });
      expect(normal.fontPx).toBe(18);
      expect(large.fontPx).toBe(22.5);
      expect(normal.height).toBeGreaterThanOrEqual(72);
      expect(large.height).toBeGreaterThan(normal.height);
      for (const metrics of [normal, large]) {
        const fit = fitPersonCard(botond, 'hu', '?', metrics, fixedMeasurer);
        expect(fit.width).toBeGreaterThanOrEqual(150);
        expect(fit.width).toBeLessThanOrEqual(metrics.maxWidth);
        expect(fit.lines).toEqual(['Vadas', 'Botond']);
        expect(fit.truncated).toBe(false);
      }
    }
  });

  it('lets a couple fit side by side on a phone, at both text sizes', () => {
    for (const viewportWidth of [360, 390, 412]) {
      for (const textScale of [1, 1.25]) {
        const phone = cardMetrics({ textScale, viewportWidth });
        // Two cards, the gap between partners, the margins of the view.
        expect(2 * phone.maxWidth + 16 * textScale).toBeLessThanOrEqual(viewportWidth - 16);
        expect(phone.maxWidth).toBeGreaterThanOrEqual(150);
        const ghost = fitLabelCard('+ Anya hozzáadása', phone, fixedMeasurer);
        expect(ghost.width).toBeLessThanOrEqual(phone.maxWidth);
      }
    }
  });

  it('puts the photo above the name where there is no room beside it', () => {
    const normal = cardMetrics({ textScale: 1, viewportWidth: 390 });
    const large = cardMetrics({ textScale: 1.25, viewportWidth: 390 });
    expect(normal.stacked).toBe(false);
    expect(large.stacked).toBe(true);
    expect(cardMetrics({ textScale: 1.25, viewportWidth: 1280 }).stacked).toBe(false);
    // Stacked, the name has the width of the card: a nine-letter name fits
    // at A+ where beside the photo it would be cut after six.
    const zsuzsanna = {
      ...botond,
      names: [{ type: 'birth', given: 'Zsuzsanna', surname: 'Vadas' }],
    };
    const fit = fitPersonCard(zsuzsanna, 'hu', '?', large, fixedMeasurer);
    expect(fit.lines).toEqual(['Vadas', 'Zsuzsanna']);
    expect(fit.width).toBeLessThanOrEqual(large.maxWidth);
    expect(large.height).toBe(2 * large.padding + large.avatar + large.gap + 3 * large.lineHeight);
  });

  it('shortens a name that cannot fit by whole words first, and never the label of a ghost card', () => {
    const phone = cardMetrics({ textScale: 1, viewportWidth: 390 });
    const long = {
      ...botond,
      names: [{ type: 'birth', given: 'Bendegúz Maximilián', surname: 'Szentgyörgyvölgyi-Nagy' }],
    };
    const fit = fitPersonCard(long, 'hu', '?', phone, fixedMeasurer);
    expect(fit.truncated).toBe(true);
    expect(fit.width).toBeLessThanOrEqual(phone.maxWidth);
    expect(fit.width).toBeGreaterThanOrEqual(150);
    // The surname is one word and too long: cut inside. The second given
    // name goes as a whole.
    expect(fit.lines[0]).toMatch(/^Szentgy.*…$/);
    expect(fit.lines[1]).toMatch(/^Bendegúz…?$/);
    expect(fit.yearsFontPx).toBe(18);

    const width = (text: string): number => text.length;
    expect(shortenName('Anna Mária', 10, width)).toBe('Anna Mária');
    // With room for the ellipsis it says that something is missing ...
    expect(shortenName('Anna Mária Terézia', 11, width)).toBe('Anna Mária…');
    expect(shortenName('Anna Mária', 9, width)).toBe('Anna…');
    // ... without, a whole first name is worth more than the ellipsis.
    expect(shortenName('Zsuzsanna Sarolta', 9, width)).toBe('Zsuzsanna');
    expect(shortenName('Zsuzsanna Sarolta', 8, width)).toBe('Zsuzsan…');
    expect(shortenName('Szentgyörgyvölgyi', 8, width)).toBe('Szentgy…');

    // Years wider than the room are set smaller, never below 16 px.
    const wide = fitPersonCard(
      { ...botond, birthYear: 1939, deathYear: 2010, deceased: true },
      'hu',
      '?',
      phone,
      (text, weight, fontPx) => Array.from(text).length * fontPx * 0.66,
    );
    expect(wide.years).toBe('1939–\u200a†2010');
    expect(wide.yearsFontPx).toBeLessThan(18);
    expect(wide.yearsFontPx).toBeGreaterThanOrEqual(16);
    expect(wide.width).toBe(phone.maxWidth);
    expect(truncate('abcdef', 3.5, (text) => text.length)).toBe('ab…');
    expect(truncate('abc', 3, (text) => text.length)).toBe('abc');

    const label = fitLabelCard('+ Anya hozzáadása', phone, fixedMeasurer);
    expect(label.lines.join(' ')).toBe('+ Anya hozzáadása');
    expect(label.lines.length).toBe(2);
    expect(label.width).toBeGreaterThanOrEqual(150);
  });
});

describe('viewport', () => {
  it('centres at full size and keeps the focus person in view next to a very wide row', () => {
    const layout = row(13);
    for (const size of [viewport(1280, 700), viewport(390, 600)]) {
      const home = homeTransform(layout, size);
      expect(home.k).toBe(1);
      const focus = layout.boxes[0]!;
      const left = focus.x + home.x;
      expect(left).toBeGreaterThanOrEqual(8);
      expect(left + focus.width).toBeLessThanOrEqual(size.width - 8);
      expect(focus.y + home.y).toBeGreaterThanOrEqual(8);
      expect(hiddenCards(layout, home, size).right).toBeGreaterThan(0);
    }
    // A small tree is simply centred.
    const small = row(3);
    const home = homeTransform(small, viewport(1280, 700));
    expect(home.x + small.bounds.x + small.bounds.width / 2).toBeCloseTo(640, 6);
    expect(hiddenCards(small, home, viewport(1280, 700))).toEqual({
      left: 0,
      right: 0,
      up: 0,
      down: 0,
    });
  });

  it('fits without taking names below 16 px', () => {
    expect(minScale(1) * 18).toBeCloseTo(16, 9);
    expect(minScale(1.25) * 22.5).toBeCloseTo(16, 9);
    const layout = row(13);
    const size = viewport(1280, 700);
    const fitted = fitTransform(layout, size, 1);
    expect(fitted.k).toBeCloseTo(16 / 18, 9);
    const focus = layout.boxes[0]!;
    expect(focus.x * fitted.k + fitted.x).toBeGreaterThanOrEqual(8 - 1e-9);
    const small = fitTransform(row(3), size, 1);
    expect(small.k).toBe(1);
  });

  it('shows everybody, completely, by pressing the same edge again and again', () => {
    const layout = row(13);
    for (const size of [viewport(1280, 700), viewport(390, 600)]) {
      let view = homeTransform(layout, size);
      const seen = new Set<string>();
      const note = (): void => {
        for (const box of layout.boxes) {
          const start = box.x * view.k + view.x;
          if (start >= 7.5 && start + box.width * view.k <= size.width - 7.5) seen.add(box.key);
        }
      };
      note();
      for (let presses = 0; presses < 40 && hiddenCards(layout, view, size).right > 0; presses++) {
        view = revealTransform(layout, view, size, 'right');
        note();
      }
      expect(hiddenCards(layout, view, size).right).toBe(0);
      expect(seen.size).toBe(layout.boxes.length);
      for (let presses = 0; presses < 40 && hiddenCards(layout, view, size).left > 0; presses++) {
        view = revealTransform(layout, view, size, 'left');
      }
      expect(hiddenCards(layout, view, size).left).toBe(0);
    }
  });

  it('never lets the tree be panned out of the window', () => {
    const layout = row(3);
    const size = viewport(800, 600);
    for (const wanted of [
      { x: 1e6, y: 1e6, k: 1 },
      { x: -1e6, y: -1e6, k: 1 },
      { x: 1e6, y: -1e6, k: 0.9 },
    ]) {
      const limited = constrain(wanted, layout.bounds, size);
      const left = layout.bounds.x * limited.k + limited.x;
      const top = layout.bounds.y * limited.k + limited.y;
      expect(left).toBeLessThanOrEqual(size.width - 119);
      expect(left + layout.bounds.width * limited.k).toBeGreaterThanOrEqual(119);
      expect(top).toBeLessThanOrEqual(size.height - 119);
      expect(top + layout.bounds.height * limited.k).toBeGreaterThanOrEqual(119);
    }
    const inside = { x: 300, y: 200, k: 1 };
    expect(constrain(inside, layout.bounds, size)).toEqual(inside);
    expect(ensureVisible(inside, { x: 0, y: 0, width: 10, height: 10 }, size)).toEqual(inside);
  });
  it('keeps the nearest generations when the tree is too tall and offers the others up and down', () => {
    // Seven generations in one column: 922 px tall.
    const layout = boxesLayout(
      [-3, -2, -1, 0, 1, 2, 3].map((g) => [g === 0 ? 'me' : `g${g}`, g, -80, 160]),
    );
    const size = viewport(1280, 500);
    const box = (key: string): Box => layout.boxes.find((b) => b.key === key)!;
    const home = homeTransform(layout, size);
    expect(home.k).toBe(1);
    for (const key of ['g-1', 'me', 'g1']) expect(inView(box(key), home, size), key).toBe(true);
    expect(hiddenCards(layout, home, size)).toEqual({ left: 0, right: 0, up: 2, down: 2 });

    // Every row can be brought into view, completely, with the two buttons.
    const seen = new Set<string>();
    let view = home;
    const note = (): void => {
      for (const b of layout.boxes) if (inView(b, view, size)) seen.add(b.key);
    };
    note();
    for (const side of ['down', 'up'] as const) {
      for (let presses = 0; presses < 20 && hiddenCards(layout, view, size)[side] > 0; presses++) {
        const before = view;
        view = revealTransform(layout, view, size, side);
        expect(view.x).toBe(before.x);
        expect(view).not.toEqual(before);
        note();
        // Whole rows: three of them completely in view, in the middle.
        const whole = layout.boxes.filter((b) => inView(b, view, size));
        expect(whole.length).toBe(3);
        const top = Math.min(...whole.map((b) => b.y)) + view.y;
        const bottom = Math.max(...whole.map((b) => b.y + b.height)) + view.y;
        expect(top).toBeCloseTo(size.height - bottom, 6);
      }
      expect(hiddenCards(layout, view, size)[side]).toBe(0);
    }
    expect(seen.size).toBe(layout.boxes.length);
    // Nothing to reveal: the view stays.
    expect(revealTransform(layout, view, size, 'up')).toEqual(view);
    // Down from the home view: the children stay in view as the first row.
    const lower = revealTransform(layout, home, size, 'down');
    expect(layout.boxes.filter((b) => inView(b, lower, size)).map((b) => b.key)).toEqual([
      'g1',
      'g2',
      'g3',
    ]);
    // Sideways the last card stops at the edge of the window, not beyond it.
    const wide = row(13);
    let across = homeTransform(wide, size);
    for (let presses = 0; presses < 20 && hiddenCards(wide, across, size).right > 0; presses++) {
      across = revealTransform(wide, across, size, 'right');
    }
    const last = wide.boxes[wide.boxes.length - 1]!;
    expect(last.x + last.width + across.x).toBeCloseTo(size.width - 8, 6);

    // A window that is tall enough shows the whole tree, centred.
    const tall = viewport(1280, 1000);
    expect(hiddenCards(layout, homeTransform(layout, tall), tall)).toEqual({
      left: 0,
      right: 0,
      up: 0,
      down: 0,
    });
  });

  it('chooses what stays in view card by card: the parents, then the partners, then the nearest of a wide row', () => {
    // A phone. The focus person between two partners, the parents above,
    // twelve children below: nothing of that fits as a whole row.
    const children = Array.from({ length: 12 }, (_, i): [string, number, number, number] => [
      `c${i}`,
      1,
      (i - 6) * 190 + 15,
      170,
    ]);
    const layout = boxesLayout([
      ['first', 0, -271, 170],
      ['me', 0, -85, 170],
      ['later', 0, 101, 170],
      ['father', -1, -178, 170],
      ['mother', -1, 8, 170],
      ...children,
    ]);
    const size = viewport(390, 600);
    const home = homeTransform(layout, size);
    const box = (key: string): Box => layout.boxes.find((b) => b.key === key)!;
    const seen = (view: Transform, area: Viewport): string[] =>
      layout.boxes.filter((b) => inView(b, view, area)).map((b) => b.key);
    // Both parents, and below them the children that fit under the two;
    // a partner stands out on either side.
    expect(seen(home, size).sort()).toEqual(['c5', 'c6', 'father', 'me', 'mother']);
    const hidden = hiddenCards(layout, home, size);
    expect(hidden).toEqual({ left: 6, right: 6, up: 0, down: 0 });
    for (const key of ['first', 'later']) {
      expect(intersects(box(key), shownRect(home, size)), `${key} is partly in view`).toBe(true);
    }

    // With one partner the couple and the parents above them all fit.
    const couple = boxesLayout([
      ['me', 0, -178, 170],
      ['partner', 0, 8, 170],
      ['father', -1, -178, 170],
      ['mother', -1, 8, 170],
      ...children,
    ]);
    const coupleHome = homeTransform(couple, size);
    expect(couple.boxes.filter((b) => inView(b, coupleHome, size)).map((b) => b.key)).toEqual([
      'me',
      'partner',
      'father',
      'mother',
      'c5',
      'c6',
    ]);

    // On a wide screen everything but the far children is in view.
    const desktop = viewport(1280, 700);
    const wide = homeTransform(layout, desktop);
    expect(seen(wide, desktop)).toEqual(
      expect.arrayContaining(['first', 'me', 'later', 'father', 'mother']),
    );
    expect(children.filter(([key]) => inView(box(key), wide, desktop)).length).toBe(6);
  });

  it('keeps the partner before a brother or sister at the home position, and counts the rest', () => {
    // A single mother over "me"; the sister stands nearer than the partner.
    const layout = boxesLayout([
      ['mother', -1, -80, 160],
      ['sister', 0, -250, 150, 'sibling'],
      ['me', 0, -80, 160],
      ['partner', 0, 100, 160],
      ['brother', 0, 290, 160, 'sibling'],
    ]);
    const size = viewport(390, 400);
    const home = homeTransform(layout, size);
    const seen = layout.boxes.filter((b) => inView(b, home, size)).map((b) => b.key);
    expect(seen).toEqual(['mother', 'me', 'partner']);
    expect(hiddenCards(layout, home, size)).toEqual({ left: 1, right: 1, up: 0, down: 0 });
    // Pressing "még 1 →" brings the brother, "← még 1" the sister.
    const right = revealTransform(layout, home, size, 'right');
    expect(inView(layout.boxes[4]!, right, size)).toBe(true);
    const left = revealTransform(layout, home, size, 'left');
    expect(inView(layout.boxes[1]!, left, size)).toBe(true);
    // Where there is room, the siblings are in view as well.
    const desktop = viewport(1280, 400);
    const wide = homeTransform(layout, desktop);
    expect(layout.boxes.every((b) => inView(b, wide, desktop))).toBe(true);
  });

  it('keeps the own children before a brother at the home position', () => {
    // Room for the couple and either the brother or the second child, not both.
    const layout = boxesLayout([
      ['mother', -1, -80, 160],
      ['brother', 0, -270, 160, 'sibling'],
      ['me', 0, -80, 160],
      ['partner', 0, 100, 160],
      ['child1', 1, 10, 160],
      ['child2', 1, 190, 160],
    ]);
    const size = viewport(600, 500);
    const home = homeTransform(layout, size);
    const seen = layout.boxes.filter((b) => inView(b, home, size)).map((b) => b.key);
    expect(seen).toEqual(['mother', 'me', 'partner', 'child1', 'child2']);
    expect(hiddenCards(layout, home, size)).toEqual({ left: 1, right: 0, up: 0, down: 0 });
    // The brother still comes before a grandparent.
    const withGrandfather = boxesLayout([
      ['grandfather', -2, 190, 160],
      ['mother', -1, -80, 160],
      ['brother', 0, -270, 160, 'sibling'],
      ['me', 0, -80, 160],
      ['partner', 0, 100, 160],
    ]);
    const tall = viewport(600, 500);
    const view = homeTransform(withGrandfather, tall);
    const shown = withGrandfather.boxes.filter((b) => inView(b, view, tall)).map((b) => b.key);
    expect(shown).toEqual(['mother', 'brother', 'me', 'partner']);
  });

  it('counts "+ add" cards and unknown partners in the edges and brings them in', () => {
    const layout = boxesLayout([
      ['me', 0, -80, 160],
      ['ghost', -1, 300, 160, 'ghost'],
      ['unknown', 0, -400, 72, 'unknown'],
    ]);
    const size = viewport(390, 600);
    let view = homeTransform(layout, size);
    expect(hiddenCards(layout, view, size)).toEqual({ left: 1, right: 1, up: 0, down: 0 });
    view = revealTransform(layout, view, size, 'right');
    expect(inView(layout.boxes[1]!, view, size)).toBe(true);
    for (let presses = 0; presses < 5 && hiddenCards(layout, view, size).left > 0; presses++) {
      view = revealTransform(layout, view, size, 'left');
    }
    expect(inView(layout.boxes[2]!, view, size)).toBe(true);
    // A row that is out of sight is not counted sideways: it comes in with up or down.
    const below = boxesLayout([
      ['me', 0, -80, 160],
      ['far', 6, 2000, 160],
    ]);
    const near = { x: 195, y: 300, k: 1 };
    expect(hiddenCards(below, near, size)).toEqual({ left: 0, right: 0, up: 0, down: 1 });
    const lower = revealTransform(below, near, size, 'down');
    expect(hiddenCards(below, lower, size).right).toBe(1);
    expect(inView(below.boxes[1]!, revealTransform(below, lower, size, 'right'), size)).toBe(true);
  });

  it('knows which part of the tree has to be drawn for a view and for a glide', () => {
    const size = viewport(1000, 600);
    const here = { x: 500, y: 300, k: 1 };
    expect(shownRect(here, size)).toEqual({ x: -500, y: -300, width: 1000, height: 600 });
    expect(shownRect({ x: 500, y: 300, k: 0.5 }, size)).toEqual({
      x: -1000,
      y: -600,
      width: 2000,
      height: 1200,
    });
    const rest = drawnRect(here, here, size, 100);
    expect(rest).toEqual({ x: -600, y: -400, width: 1200, height: 800 });
    // A glide: both ends and every window in between.
    const there = { x: -300, y: 500, k: 1 };
    const glide = drawnRect(here, there, size, 100);
    for (let step = 0; step <= 10; step++) {
      const t = step / 10;
      const between = { x: 500 + (there.x - 500) * t, y: 300 + (there.y - 300) * t, k: 1 };
      expect(contains(glide, shownRect(between, size)), `step ${step}`).toBe(true);
    }
    expect(contains(rest, shownRect(there, size))).toBe(false);
    const card = { x: 590, y: 0, width: 160, height: 82 };
    expect(intersects(card, rest)).toBe(true);
    expect(intersects({ ...card, x: 601 }, rest)).toBe(false);
    expect(intersects(card, glide)).toBe(true);
  });
});

describe('anchorTransform', () => {
  it('keeps the centre of a card where it is on the screen when the card moves in a new layout', () => {
    const view: Transform = { x: 120, y: -40, k: 0.8 };
    const from = { x: -80, y: -45, width: 160, height: 90 };
    const to = { x: 4000, y: 900, width: 190, height: 100 };
    const next = anchorTransform(view, from, to);
    const screen = (rect: typeof from, t: Transform) => ({
      x: (rect.x + rect.width / 2) * t.k + t.x,
      y: (rect.y + rect.height / 2) * t.k + t.y,
    });
    expect(next.k).toBe(0.8);
    expect(screen(to, next).x).toBeCloseTo(screen(from, view).x, 9);
    expect(screen(to, next).y).toBeCloseTo(screen(from, view).y, 9);
    // The same place in both: nothing moves.
    expect(anchorTransform(view, from, from)).toEqual(view);
  });
});
