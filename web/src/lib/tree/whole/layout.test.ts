// The whole-tree layout ("Mindenki a fán", everybody on one map) on the small
// sample tree and on synthetic hard shapes. The big
// tree (2,000 people) has its own file, big.test.ts.
import { describe, expect, it } from 'vitest';
import type { PersonBox } from '../engine';
import type { TreeIndex } from '../model';
import { sampleTree } from '../testing';
import { wholeLayout, withFocus } from './layout';
import { idCmp } from './order';
import {
  audit,
  card,
  cardSizes,
  centre,
  data,
  fixture,
  link,
  makeTree,
  personBoxes,
  references,
  reordered,
  shuffled,
} from './testing';
import type { WholeLayout } from './types';

function layoutOf(index: TreeIndex, textScale = 1, lang: 'hu' | 'en' = 'hu', viewportWidth = 1280) {
  return wholeLayout(index, {
    cardSize: cardSizes({ textScale, viewportWidth, lang }),
    textScale,
  });
}

describe('whole-tree layout: the small sample tree', () => {
  const small = fixture('small');

  it('has everybody once and keeps every promise, at A and A+, in both languages, on both widths', () => {
    for (const textScale of [1, 1.25]) {
      for (const lang of ['hu', 'en'] as const) {
        for (const width of [390, 1280]) {
          const layout = layoutOf(small, textScale, lang, width);
          expect(personBoxes(layout).length).toBe(41);
          expect(audit(small, layout, textScale), `${textScale} ${lang} ${width}`).toEqual([]);
          expect(layout.problems).toEqual([]);
          expect(layout.kind).toBe('whole');
        }
      }
    }
  });

  it('shows a sibling’s child and an in-law’s parents', () => {
    const layout = layoutOf(small);
    // The home person's sister's son (I3's daughter is I6; …): every child of
    // every family is a card, so nephews and in-laws' parents are all there.
    for (const family of small.families.values()) {
      for (const id of [...family.partners, ...family.children]) {
        if (id !== null) expect(layout.boxOf.has(id), id).toBe(true);
      }
    }
  });

  it('draws the adopted child once, with both parent families', () => {
    const layout = layoutOf(small);
    const adopted = small.persons.get('I32')!;
    expect(adopted.famc.length).toBe(2);
    const [first, second] = adopted.famc as [string, string];
    // Home: famc[0], by an ordinary line from its bus.
    const home = link(layout, `descent|${first}|I32`)!;
    expect(home.points[1]!.x).toBeCloseTo(centre(card(layout, 'I32')), 6);
    // The other family: a cross line or a reference card under it.
    const cross = link(layout, `cross|${second}|I32`);
    const reference = references(layout).find((b) => b.personId === 'I32');
    expect(cross !== undefined || reference?.familyId === second).toBe(true);
    expect(personBoxes(layout).filter((b) => b.personId === 'I32').length).toBe(1);
  });

  it('hangs the children of each of I20’s families from that family', () => {
    const layout = layoutOf(small);
    const person = small.persons.get('I20')!;
    expect(person.fams.length).toBe(3);
    const row = card(layout, 'I20').generation;
    for (const familyId of person.fams) {
      const family = small.families.get(familyId)!;
      const bus = link(layout, `bus|${familyId}`)!;
      const start = bus.points[0]!;
      const partner = family.partners.find((id) => id !== null && id !== 'I20');
      const a = card(layout, 'I20');
      expect(card(layout, partner!).generation).toBe(row);
      const b = card(layout, partner!);
      const [left, right] = a.x < b.x ? [a, b] : [b, a];
      if (right.x - (left.x + left.width) < 30) {
        // Neighbours: from the gap between them.
        expect(start.x).toBeGreaterThanOrEqual(left.x + left.width);
        expect(start.x).toBeLessThanOrEqual(right.x);
      } else {
        // A further partner: from under that partner's card.
        expect(start.x).toBeGreaterThan(b.x);
        expect(start.x).toBeLessThan(b.x + b.width);
        expect(start.y).toBe(b.y + b.height);
      }
      for (const child of family.children) {
        expect(link(layout, `descent|${familyId}|${child}`)?.points[0]!.y, child).toBe(
          bus.points[1]!.y,
        );
      }
    }
  });

  it('joins the children of the family without parents by one bus', () => {
    const layout = layoutOf(small);
    const family = [...small.families.values()].find(
      (f) => f.partners[0] === null && f.partners[1] === null,
    )!;
    expect(family.children.length).toBe(2);
    const bus = link(layout, `bus|${family.id}`)!;
    expect(bus.kind).toBe('sibling');
    expect(bus.points.length).toBe(2);
    const y = bus.points[0]!.y;
    // I38 married a man whose parents are known: the couple hangs under his
    // parents (the first recorded partner's), and her line comes across.
    expect(family.children).toEqual(['I38', 'I39']);
    const sister = link(layout, `descent|${family.id}|I39`)!;
    expect(sister.points[0]!.y).toBe(y);
    expect(sister.points[1]!.x).toBeCloseTo(centre(card(layout, 'I39')), 6);
    const across = link(layout, `cross|${family.id}|I38`)!;
    expect(across.points[0]!.y).toBe(y);
    expect(across.points[across.points.length - 1]!.y).toBe(card(layout, 'I38').y);
  });

  it('is deterministic, also with the tree stored in another order', () => {
    const first = data(layoutOf(small));
    expect(data(layoutOf(small))).toEqual(first);
    expect(data(layoutOf(reordered(small, (ids) => [...ids].reverse())))).toEqual(first);
    for (const seed of [1, 2, 3]) {
      expect(data(layoutOf(reordered(small, (ids) => shuffled(ids, seed))))).toEqual(first);
    }
  });

  it('has the same rows and order in both languages and at both text sizes', () => {
    const order = (layout: WholeLayout): string[] =>
      personBoxes(layout).map((box) => `${box.generation}:${box.personId}`);
    const base = order(layoutOf(small));
    expect(order(layoutOf(small, 1, 'en'))).toEqual(base);
    expect(order(layoutOf(small, 1.25, 'hu'))).toEqual(base);
    expect(order(layoutOf(small, 1.25, 'en', 390))).toEqual(base);
  });
});

describe('whole-tree layout: hard shapes', () => {
  it('cousins who marry (pedigree collapse): one card each, the second line short or a reference', () => {
    const tree = sampleTree();
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    // R1 and R2 are great-grandparents of Z twice, and are on the map once.
    expect(personBoxes(layout).filter((b) => b.personId === 'R1').length).toBe(1);
    const row = (id: string): number => card(layout, id).generation;
    expect(row('U1')).toBe(row('R1') + 1);
    expect(row('U2')).toBe(row('R1') + 1);
    expect(row('K1')).toBe(row('U1') + 1);
    expect(row('Z')).toBe(row('K1') + 1);
    // K1 and K2 are a couple: one unit, side by side.
    const k1 = card(layout, 'K1');
    const k2 = card(layout, 'K2');
    expect(Math.abs(k1.x - k2.x)).toBeLessThan(k1.width + 16 + k2.width);
    // The couple hangs under one parent family; the other is a cross line
    // (both parent families are one row up).
    expect(link(layout, 'descent|FU1|K1')).toBeDefined();
    expect(
      link(layout, 'cross|FU2|K2') ?? references(layout).find((b) => b.personId === 'K2'),
    ).toBeDefined();
  });

  it('remarriage with half-siblings on both sides: one group, each family’s children under its own drop', () => {
    // Tamás had children with Ildikó and then with Réka; Ildikó also had a
    // child with Zoltán before. So there are half-siblings on both sides.
    const tree = makeTree(
      [
        ['A', 'Tamás', 'Bakó', 'M', 1950],
        ['B', 'Ildikó', 'Fenyvesi', 'F', 1952],
        ['C', 'Réka', 'Szűts', 'F', 1960],
        ['D', 'Zoltán', 'Gálos', 'M', 1948],
        ['c1', 'Ákos', 'Bakó', 'M', 1975],
        ['c2', 'Enikő', 'Bakó', 'F', 1977],
        ['c3', 'Bence', 'Bakó', 'M', 1985],
        ['c4', 'Gyöngyi', 'Gálos', 'F', 1970],
      ],
      [
        ['F1', ['A', 'B'], ['c1', 'c2'], 1974],
        ['F2', ['A', 'C'], ['c3'], 1983],
        ['F3', ['D', 'B'], ['c4'], 1969],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    // Husbands left, wives right, each side from the middle in the order of
    // record, so that no partner added or removed turns anybody round:
    // Tamás and Ildikó (their marriage is the first record of both) side by
    // side, Zoltán (first recorded in F3) beyond Tamás, Réka (F2) beyond
    // Ildikó.
    const row = layout.boxes.filter((b) => b.generation === card(layout, 'A').generation);
    expect(row.map((b) => (b.kind === 'person' ? b.personId : b.key))).toEqual([
      'D',
      'A',
      'B',
      'C',
    ]);
    // Children: Ildikó's daughter with Zoltán left (her line starts at
    // Zoltán's card), then F1's two, then Réka's son (at Réka's card).
    const children = layout.boxes.filter((b) => b.generation === card(layout, 'c1').generation);
    expect(children.map((b) => (b.kind === 'person' ? b.personId : b.key))).toEqual([
      'c4',
      'c1',
      'c2',
      'c3',
    ]);
    const gap = (left: string, right: string): number =>
      (card(layout, left).x + card(layout, left).width + card(layout, right).x) / 2;
    const middle = (id: string): number => card(layout, id).x + card(layout, id).width / 2;
    expect(link(layout, 'bus|F1')!.points[0]!.x).toBeCloseTo(gap('A', 'B'), 6);
    expect(link(layout, 'bus|F3')!.points[0]!.x).toBeCloseTo(middle('D'), 6);
    expect(link(layout, 'bus|F2')!.points[0]!.x).toBeCloseTo(middle('C'), 6);
  });

  it('adoption: one card with two parent families, home famc[0]', () => {
    const tree = makeTree(
      [
        ['a1', 'Gábor', 'Rácz', 'M', 1950],
        ['a2', 'Péter', 'Lengyel', 'M', 1952],
        ['b1', 'Klára', 'Sólyom', 'F', 1960],
        ['x', 'Dóra', 'Rácz', 'F', 1985],
        ['y', 'Máté', 'Sólyom', 'M', 1983],
      ],
      [
        ['FA', ['a1', 'a2'], ['x']],
        ['FB', [null, 'b1'], ['y', 'x']],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    expect(link(layout, 'descent|FA|x')).toBeDefined();
    expect(
      link(layout, 'cross|FB|x') ?? references(layout).find((b) => b.personId === 'x'),
    ).toBeDefined();
    expect(personBoxes(layout).filter((b) => b.personId === 'x').length).toBe(1);
    expect(link(layout, 'cross|FB|x')).toBeDefined();
  });

  it('two lines that intermarry twice', () => {
    const tree = makeTree(
      [
        ['a0', 'Lőrinc', 'Csáki', 'M', 1900],
        ['a0w', 'Irén', 'Bodó', 'F', 1902],
        ['b0', 'Kálmán', 'Pethő', 'M', 1898],
        ['b0w', 'Margit', 'Ujvári', 'F', 1903],
        ['a1', 'Géza', 'Csáki', 'M', 1925],
        ['a2', 'Ilona', 'Csáki', 'F', 1928],
        ['b1', 'Edit', 'Pethő', 'F', 1927],
        ['b2', 'Antal', 'Pethő', 'M', 1924],
        ['c1', 'Pál', 'Csáki', 'M', 1950],
        ['c2', 'Vilma', 'Pethő', 'F', 1952],
      ],
      [
        ['A0', ['a0', 'a0w'], ['a1', 'a2']],
        ['B0', ['b0', 'b0w'], ['b2', 'b1']],
        ['M1', ['a1', 'b1'], ['c1']],
        ['M2', ['b2', 'a2'], ['c2']],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    for (const [couple, family] of [
      [['a1', 'b1'], 'M1'],
      [['b2', 'a2'], 'M2'],
    ] as const) {
      expect(card(layout, couple[0]).generation).toBe(card(layout, couple[1]).generation);
      expect(link(layout, `bus|${family}`)).toBeDefined();
    }
    // Four parent links of the two couples: two home lines, two second lines.
    const second = ['cross|B0|b1', 'cross|A0|a1', 'cross|A0|a2', 'cross|B0|b2'].filter((key) =>
      link(layout, key),
    );
    const refs = references(layout).length;
    expect(second.length + refs).toBe(2);
  });

  it('a family entered through the forms: in-laws’ fathers added later stand near and keep everybody in place', () => {
    // Built through the forms in this order: Ákos and Kinga, their children
    // Csaba and Edit, Csaba's wife Mónika and son Dániel, Edit's husband
    // Tamás, then Mónika's father Antal, then Tamás's father Ödön. Tamás is
    // the first recorded partner of his marriage, but his father came last:
    // Edit and Tamás stay under Edit's parents, and the two fathers stand in
    // the grandparents' row right beside them, each joined by a short line
    // that crosses no other in-law's line.
    const persons = [
      ['I1', 'Ákos', 'Kovácsi', 'M', 1950],
      ['I2', 'Kinga', 'Szabady', 'F', 1952],
      ['I3', 'Csaba', 'Kovácsi', 'M', 1975],
      ['I4', 'Edit', 'Kovácsi', 'F', 1978],
      ['I5', 'Mónika', 'Tóthfalvi', 'F', 1977],
      ['I6', 'Dániel', 'Kovácsi', 'M', 2005],
      ['I7', 'Tamás', 'Nagyvári', 'M', 1976],
      ['I8', 'Antal', 'Tóthfalvi', 'M', 1948],
      ['I9', 'Ödön', 'Nagyvári', 'M', 1945],
    ] as const;
    const families = [
      ['F1', ['I1', 'I2'], ['I3', 'I4']],
      ['F2', ['I3', 'I5'], ['I6']],
      ['F3', ['I7', 'I4'], []],
      ['F4', ['I8', null], ['I5']],
      ['F5', ['I9', null], ['I7']],
    ] as const;
    const steps = [7, 8, 9].map((count) =>
      makeTree(
        persons.slice(0, count),
        families.filter(([, partners]) =>
          partners.every((id) => id === null || Number(id.slice(1)) <= count),
        ),
      ),
    );
    for (const textScale of [1, 1.25]) {
      const layouts = steps.map((tree) => layoutOf(tree, textScale, 'hu', 1280));
      layouts.forEach((layout, k) => {
        expect(audit(steps[k]!, layout, textScale)).toEqual([]);
        expect(references(layout)).toEqual([]);
        expect(link(layout, 'descent|F1|I3')).toBeDefined();
        expect(link(layout, 'descent|F1|I4')).toBeDefined();
      });
      // Each step keeps every card's row and the order of every row.
      for (let k = 1; k < layouts.length; k++) {
        const old = new Set(layouts[k - 1]!.boxes.map((b) => b.key));
        const order = (layout: WholeLayout): string[] =>
          layout.boxes.filter((b) => old.has(b.key)).map((b) => `${b.generation}:${b.key}`);
        expect(order(layouts[k]!)).toEqual(order(layouts[k - 1]!));
      }
      const last = layouts[2]!;
      const card0 = card(last, 'I5');
      for (const [father, child] of [
        ['I8', 'I5'],
        ['I9', 'I7'],
      ] as const) {
        const line = link(last, `cross|F${father === 'I8' ? 4 : 5}|${child}`)!;
        expect(line).toBeDefined();
        // A father stands in the grandparents' row, at most two and a half
        // card widths from his child.
        expect(card(last, father).generation).toBe(card(last, 'I1').generation);
        expect(
          Math.abs(centre(card(last, father)) - centre(card(last, child))),
        ).toBeLessThanOrEqual(2.5 * card0.width);
      }
      // The two fathers' lines do not cross each other.
      const segmentsOf = (key: string) => {
        const points = link(last, key)!.points;
        return points.slice(1).map((p, i) => [points[i]!, p] as const);
      };
      const crosses = segmentsOf('cross|F4|I5').some(([a, b]) =>
        segmentsOf('cross|F5|I7').some(([c, d]) => {
          const horizontal = a.y === b.y ? [a, b] : c.y === d.y ? [c, d] : null;
          const vertical = a.x === b.x ? [a, b] : c.x === d.x ? [c, d] : null;
          if (!horizontal || !vertical || horizontal[0] === vertical[0]) return false;
          const [h0, h1] = horizontal;
          const [v0, v1] = vertical;
          return (
            Math.min(h0!.x, h1!.x) < v0!.x &&
            v0!.x < Math.max(h0!.x, h1!.x) &&
            Math.min(v0!.y, v1!.y) < h0!.y &&
            h0!.y < Math.max(v0!.y, v1!.y)
          );
        }),
      );
      expect(crosses).toBe(false);
    }
  });

  it('a family of twelve: one block under the parents, oldest first', () => {
    const kids = Array.from({ length: 12 }, (_, i) => `k${i + 1}`);
    const names = [
      'Ádám',
      'Bálint',
      'Csenge',
      'Dénes',
      'Emma',
      'Flóra',
      'Gellért',
      'Hanna',
      'Iván',
      'Janka',
      'Kende',
      'Luca',
    ];
    const tree = makeTree(
      [
        ['p', 'Ferenc', 'Major', 'M', 1900],
        ['m', 'Rozália', 'Kis', 'F', 1903],
        ...kids.map((id, i) => [id, names[i]!, 'Major', 'U', 1925 + ((i * 5) % 12)] as const),
      ],
      [['F', ['p', 'm'], kids]],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    const row = layout.boxes.filter((b) => b.generation === card(layout, 'k1').generation);
    expect(row.length).toBe(12);
    const born = row.map((b) => tree.persons.get((b as PersonBox).personId)!.birthYear!);
    expect(born).toEqual([...born].sort((a, b) => a - b));
    const span = (row[0]!.x + row[11]!.x + row[11]!.width) / 2;
    const drop = link(layout, 'bus|F')!.points[0]!.x;
    expect(Math.abs(span - drop)).toBeLessThanOrEqual(150);
  });

  it('a person alone, a couple alone, and a person whose only link is a marriage', () => {
    const tree = makeTree(
      [
        ['I1', 'Sándor', 'Vörös', 'M', 1930],
        ['I2', 'Erzsébet', 'Fodor', 'F', 1932],
        ['I3', 'László', 'Vörös', 'M', 1958],
        ['I4', 'Judit', 'Halász', 'F', 1960],
        ['I5', 'Benedek', 'Révész', 'M', 1925],
        ['I6', 'Aranka', 'Tóth', 'F', 1929],
        ['I7', 'Kristóf', 'Magános', 'M', 1957],
      ],
      [
        // The family is the group of the person recorded first (I1, the
        // smallest person id), not the largest one (units.ts).
        ['F1', ['I1', 'I2'], ['I3']],
        ['F2', ['I3', 'I4'], []],
        ['F3', ['I5', 'I6'], []],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    // Judit (only a wife) stands beside her husband.
    expect(card(layout, 'I4').generation).toBe(card(layout, 'I3').generation);
    // The separate ones are to the right of the family, a wide gap apart.
    const familyRight = Math.max(
      ...['I1', 'I2', 'I3', 'I4'].map((id) => card(layout, id).x + card(layout, id).width),
    );
    for (const id of ['I7', 'I5', 'I6'])
      expect(card(layout, id).x).toBeGreaterThan(familyRight + 299);
    // Lone people go to the row of their generation (by birth year).
    expect(card(layout, 'I7').generation).toBe(card(layout, 'I3').generation);
    expect(card(layout, 'I5').generation).toBe(card(layout, 'I1').generation);
    // A heading over the separate couple (two people), none over the lone man.
    expect(layout.labels.map((label) => label.count)).toEqual([2]);
    // In the order of record: the couple (I5) before the lone man (I7).
    expect(card(layout, 'I5').x).toBeLessThan(card(layout, 'I7').x);
  });

  it('a person without any relative recorded first does not make the family a separate branch', () => {
    // I1 stands first (the groups go by the person recorded first, so that
    // no addition reorders them), but the heading "separate branch" goes
    // over every group of two or more people except the first one: the
    // family has none, the couple I5, I6 has one.
    const tree = makeTree(
      [
        ['I1', 'Kristóf', 'Magános', 'M', 1957],
        ['I2', 'Sándor', 'Vörös', 'M', 1930],
        ['I3', 'Erzsébet', 'Fodor', 'F', 1932],
        ['I4', 'László', 'Vörös', 'M', 1958],
        ['I5', 'Benedek', 'Révész', 'M', 1925],
        ['I6', 'Aranka', 'Tóth', 'F', 1929],
      ],
      [
        ['F1', ['I2', 'I3'], ['I4']],
        ['F2', ['I5', 'I6'], []],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    expect(layout.labels.map((label) => [label.key, label.count])).toEqual([['group|I5', 2]]);
    expect(card(layout, 'I1').x).toBeLessThan(card(layout, 'I2').x);
  });

  it('a family without parents with two children', () => {
    const tree = makeTree(
      [
        ['o1', 'Csilla', 'Lelkes', 'F', 1940],
        ['o2', 'Gyula', 'Lelkes', 'M', 1938],
      ],
      [['FO', [null, null], ['o1', 'o2']]],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    expect(link(layout, 'bus|FO')!.kind).toBe('sibling');
    expect(card(layout, 'o2').x).toBeLessThan(card(layout, 'o1').x);
  });

  it('three marriages of one person: the wives right of him in the order of record', () => {
    const tree = makeTree(
      [
        // Ids in the order of entry: the wives before their children (a wife
        // entered after a child of hers took the free place of a family of
        // one parent, whose line stays at his card: units.ts).
        ['p', 'Imre', 'Szalai', 'M', 1920],
        ['p1', 'Anna', 'Dávid', 'F', 1922],
        ['p2', 'Teréz', 'Kun', 'F', 1925],
        ['p3', 'Mária', 'Lukács', 'F', 1930],
        ['p4', 'Ottó', 'Szalai', 'M', 1945],
        ['p5', 'Noémi', 'Szalai', 'F', 1955],
        ['p6', 'Zsolt', 'Szalai', 'M', 1965],
      ],
      [
        ['F3', ['p', 'p3'], ['p6'], 1962],
        ['F1', ['p', 'p1'], ['p4'], 1944],
        ['F2', ['p', 'p2'], ['p5'], 1952],
      ],
    );
    const layout = layoutOf(tree);
    expect(audit(tree, layout, 1)).toEqual([]);
    const row = layout.boxes.filter((b) => b.generation === card(layout, 'p').generation);
    // Imre is the husband of every record: his wives stand right of him, as
    // a couple of two would, the first beside him. So
    // removing any one of them, or adding a fourth, turns nobody round.
    expect(row.map((b) => (b as PersonBox).personId)).toEqual(['p', 'p1', 'p2', 'p3']);
    expect(link(layout, 'couple|F1|p|p1')!.kind).toBe('couple');
    expect(link(layout, 'couple|F2|p|p2')!.kind).toBe('remarriage');
    expect(link(layout, 'couple|F3|p|p3')!.kind).toBe('remarriage');
    const kids = layout.boxes.filter((b) => b.generation === card(layout, 'p4').generation);
    expect(kids.map((b) => (b as PersonBox).personId)).toEqual(['p4', 'p5', 'p6']);
  });

  it('somebody who would be their own ancestor: the link is dropped and reported, the person drawn', () => {
    const tree = makeTree(
      [
        ['a', 'Ármin', 'Kerekes', 'M', 1900],
        ['b', 'Berta', 'Kerekes', 'F', 1930],
      ],
      [
        ['FA', ['a', null], ['b']],
        ['FB', ['b', null], ['a']],
      ],
    );
    const layout = layoutOf(tree);
    expect(personBoxes(layout).length).toBe(2);
    expect(layout.problems.filter((p) => p.startsWith('cycle:')).length).toBe(1);
    expect(audit(tree, layout, 1)).toEqual([]);
  });

  it('survives broken data: missing people and families, a person married to themself', () => {
    const tree = makeTree(
      [
        ['a', 'Ödön', 'Fekete', 'M', 1900],
        ['b', 'Klotild', 'Fehér', 'F', null],
      ],
      [
        ['F1', ['a', 'GONE'], ['b', 'ALSO-GONE']],
        ['F2', ['b', 'b'], []],
      ],
    );
    const withGhostFamily = reordered(tree, (ids) => ids);
    (withGhostFamily.persons.get('a')!.famc as string[]).push('NO-SUCH-FAMILY');
    const layout = layoutOf(withGhostFamily);
    expect(
      personBoxes(layout)
        .map((b) => b.personId)
        .sort(idCmp),
    ).toEqual(['a', 'b']);
    expect(audit(withGhostFamily, layout, 1)).toEqual([]);
  });

  it('an empty tree gives an empty layout', () => {
    const layout = layoutOf(makeTree([], []));
    expect(layout.boxes).toEqual([]);
    expect(layout.links).toEqual([]);
    expect(layout.rows).toBe(0);
    expect(layout.bounds).toEqual({ x: 0, y: 0, width: 0, height: 0 });
  });
});

describe('withFocus', () => {
  it('marks exactly one card and changes nothing it was given', () => {
    const base = layoutOf(fixture('small'));
    const before = JSON.stringify(data(base));
    const focused = withFocus(base, 'I28');
    expect(JSON.stringify(data(base))).toBe(before);
    expect(
      focused.boxes
        .filter((b) => b.kind === 'person' && b.focus)
        .map((b) => (b as PersonBox).personId),
    ).toEqual(['I28']);
    expect(base.boxes.some((b) => b.kind === 'person' && b.focus)).toBe(false);
    // Everything else is shared, positions included.
    expect(focused.links).toBe(base.links);
    expect(focused.rowIndex).toBe(base.rowIndex);
    focused.boxes.forEach((box, i) => {
      const other = base.boxes[i]!;
      expect([box.key, box.x, box.y]).toEqual([other.key, other.x, other.y]);
      if (box.kind === 'person' && box.personId !== 'I28') expect(box).toBe(other);
    });
    // An unknown id: nobody in focus.
    expect(withFocus(base, 'NOBODY').boxes.some((b) => b.kind === 'person' && b.focus)).toBe(false);
  });
});
