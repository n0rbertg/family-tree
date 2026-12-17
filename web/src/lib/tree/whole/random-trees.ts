// Tests only: family trees made up by a seeded random generator, and a small
// builder for hand-made ones. Every name is invented.

import { indexViewModel, type Family, type Person, type TreeIndex, type ViewModel } from '../model';

const MEN = [
  'Bence',
  'Ádám',
  'Csaba',
  'Dénes',
  'Elemér',
  'Ferenc',
  'Gábor',
  'Huba',
  'Imre',
  'Jenő',
];
const WOMEN = [
  'Anna',
  'Borbála',
  'Cecília',
  'Dóra',
  'Erzsébet',
  'Flóra',
  'Gizella',
  'Hajnal',
  'Ilona',
  'Judit',
];
const SURNAMES = ['Kovácsi', 'Szabady', 'Tóthfalvi', 'Vargha', 'Kissné', 'Molnáry', 'Nagyvári'];

/** Builds a tree person by person and family by family (ids I1…, F1… in order). */
export class TreeBuilder {
  readonly persons: Person[] = [];
  readonly families: Family[] = [];
  private state: number;

  constructor(seed = 1) {
    this.state = seed >>> 0 || 1;
  }

  /** A number in [0, 1). */
  random(): number {
    this.state = (Math.imul(this.state, 1664525) + 1013904223) >>> 0;
    return this.state / 4294967296;
  }

  /** A whole number from `a` to `b`, both included. */
  int(a: number, b: number): number {
    return a + Math.floor(this.random() * (b - a + 1));
  }

  person(sex: 'M' | 'F' = 'M', born: number | null = 1900): string {
    const n = this.persons.length + 1;
    const id = `I${n}`;
    const given = (sex === 'M' ? MEN : WOMEN)[n % 10]!;
    this.persons.push({
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given, surname: SURNAMES[n % SURNAMES.length]! }],
      sex,
      birthYear: born,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: [],
      fams: [],
    });
    return id;
  }

  get(id: string): Person {
    return this.persons.find((p) => p.id === id)!;
  }

  family(
    a: string | null,
    b: string | null,
    children: readonly string[] = [],
    married: number | null = null,
  ): string {
    const id = `F${this.families.length + 1}`;
    this.families.push({ id, partners: [a, b], children: [...children], marrYear: married });
    for (const p of [a, b]) if (p) this.get(p).fams.push(id);
    for (const c of children) this.get(c).famc.push(id);
    return id;
  }

  addChild(familyId: string, child: string): void {
    this.families.find((f) => f.id === familyId)!.children.push(child);
    this.get(child).famc.push(familyId);
  }

  /** `n` children born a year apart from `born`, boys and girls in turn. */
  children(n: number, born: number): string[] {
    return Array.from({ length: n }, (_, i) => this.person(i % 2 ? 'F' : 'M', born + i));
  }

  model(): ViewModel {
    return structuredClone({ rev: 1, persons: this.persons, families: this.families });
  }

  index(): TreeIndex {
    return indexViewModel(this.model());
  }
}

export interface RandomOptions {
  /** Chance that a person marries; of a second to fourth marriage; of a cousin as partner. */
  marry: number;
  multi: number;
  cousin: number;
  /** Chance that a child also belongs to another family of its generation. */
  adopt: number;
  /** Chance of a family with one parent; of a married-in partner with 1-4 generations of ancestors. */
  single: number;
  ancestors: number;
  /** Most children of a family. */
  kids: number;
  founders: number;
  /** Chance per generation of a family without parents. */
  phantom: number;
  /** People with nobody, and a separate family of five. */
  loners: number;
  second: boolean;
}

/** A family tree of about `size` people, the same for the same seed. */
export function randomTree(
  seed: number,
  size: number,
  o: Partial<RandomOptions> = {},
): TreeBuilder {
  const b = new TreeBuilder(seed);
  const marry = o.marry ?? 0.8;
  const multi = o.multi ?? 0.15;
  const cousin = o.cousin ?? 0.08;
  const adopt = o.adopt ?? 0.03;
  const single = o.single ?? 0.05;
  const ancestors = o.ancestors ?? 0.25;
  const kids = o.kids ?? 5;
  let generation: string[] = [];
  for (let i = 0; i < (o.founders ?? 2); i++) {
    const h = b.person('M', 1800 + b.int(0, 5));
    const w = b.person('F', 1800 + b.int(0, 5));
    const k = b.children(b.int(1, kids), 1828);
    b.family(h, w, k);
    generation.push(...k);
  }
  let g = 1;
  while (b.persons.length < size && generation.length > 0) {
    const year = 1800 + 28 * (g + 1);
    const next: string[] = [];
    const families: string[] = [];
    const unmarried = new Set(generation);
    for (const x of generation) {
      if (b.persons.length >= size) break;
      if (b.random() > marry) continue;
      const marriages = b.random() < multi ? b.int(2, 4) : 1;
      for (let m = 0; m < marriages; m++) {
        let partner: string | null = null;
        if (b.random() < cousin) {
          const candidates = [...unmarried].filter(
            (y) => y !== x && b.get(y).famc[0] !== b.get(x).famc[0],
          );
          if (candidates.length > 0) partner = candidates[b.int(0, candidates.length - 1)]!;
        }
        if (partner === null && b.random() >= single) {
          partner = b.person(b.get(x).sex === 'M' ? 'F' : 'M', year - 28 + b.int(-3, 3));
          if (b.random() < ancestors) {
            let current = partner;
            const depth = b.int(1, 4);
            for (let d = 1; d <= depth; d++) {
              const siblings = b.children(b.int(0, 2), year - 28 - 28 * (d - 1));
              const f = b.family(
                b.person('M', year - 28 - 28 * d),
                b.person('F', year - 28 - 28 * d),
                siblings,
              );
              b.addChild(f, current);
              current = b.persons[b.persons.length - 2]!.id;
            }
          }
        }
        unmarried.delete(x);
        if (partner) unmarried.delete(partner);
        const children = b.children(b.int(0, kids), year + m * 3);
        const pair: [string | null, string | null] =
          b.get(x).sex === 'M' ? [x, partner] : [partner, x];
        families.push(b.family(pair[0], pair[1], children, year - 2 + m * 5));
        next.push(...children);
      }
    }
    for (const child of next) {
      if (b.random() < adopt && families.length > 1) {
        const f = families[b.int(0, families.length - 1)]!;
        if (!b.get(child).famc.includes(f)) b.addChild(f, child);
      }
    }
    if (b.random() < (o.phantom ?? 0.2)) b.family(null, null, b.children(b.int(1, 3), year));
    generation = next;
    g++;
  }
  for (let i = 0; i < (o.loners ?? 2); i++) b.person('F', 1900 + i);
  if (o.second) b.family(b.person('M', 1900), b.person('F', 1901), b.children(3, 1930));
  return b;
}

/** The mix of options the fuzz tests use for one seed. */
export function fuzzTree(seed: number, extra: Partial<RandomOptions> = {}): TreeBuilder {
  return randomTree(seed, [20, 60, 150, 400][seed % 4]!, {
    cousin: (seed % 5) * 0.06,
    multi: (seed % 3) * 0.15,
    adopt: (seed % 7) * 0.02,
    ancestors: 0.1 + (seed % 4) * 0.15,
    kids: 2 + (seed % 9),
    second: seed % 2 === 1,
    loners: seed % 4,
    ...extra,
  });
}
