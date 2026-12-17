// Test helpers for the layouts: the sample trees of testdata/fixtures (read
// from disk, for vitest only; nothing in the app imports this file) and the
// card sizes a view would give, measured with the fixed measurer.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  cardMetrics,
  fitLabelCard,
  fitPersonCard,
  fixedMeasurer,
  unknownCardSize,
} from '../card-metrics';
import type { Box, CardSubject, Link, PersonBox, ReferenceBox, Size } from '../engine';
import { indexViewModel, type Person, type Sex, type TreeIndex, type ViewModel } from '../model';
import { nameLines } from '../names';
import { yearKey } from './order';
import type { WholeLayout } from './types';

const FIXTURES = new URL('../../../../../testdata/fixtures/', import.meta.url);

export type FixtureName = 'small' | 'big';

export function fixtureModel(name: FixtureName): ViewModel {
  const file = fileURLToPath(new URL(`${name}.viewmodel.json`, FIXTURES));
  return JSON.parse(readFileSync(file, 'utf8')) as ViewModel;
}

export function fixture(name: FixtureName): TreeIndex {
  return indexViewModel(fixtureModel(name));
}

export function anchors(name: FixtureName): Record<string, string | string[]> {
  const file = fileURLToPath(new URL(`${name}.anchors.json`, FIXTURES));
  return JSON.parse(readFileSync(file, 'utf8')) as Record<string, string | string[]>;
}

export interface SizeOptions {
  textScale: number;
  viewportWidth: number;
  lang?: 'hu' | 'en';
}

/** The label of a reference card in the tests (the view takes it from the catalogue). */
export const REFERENCE_LABEL = { hu: '→ máshol a fán', en: '→ elsewhere on the tree' } as const;

/**
 * Card sizes as a view measures them, with the fixed measurer. The labels
 * are fixed here (not read from the catalogue), so that a reworded message
 * does not change the layouts these tests compare.
 */
export function cardSizes({
  textScale,
  viewportWidth,
  lang = 'hu',
}: SizeOptions): (subject: CardSubject) => Size {
  const metrics = cardMetrics({ textScale, viewportWidth });
  return (subject) => {
    if (subject.kind === 'person') {
      return fitPersonCard(subject.person, lang, 'Ismeretlen', metrics, fixedMeasurer);
    }
    if (subject.kind === 'ghost') return fitLabelCard('+ Apa hozzáadása', metrics, fixedMeasurer);
    if (subject.kind === 'reference') {
      const card = fitPersonCard(subject.person, lang, 'Ismeretlen', metrics, fixedMeasurer);
      const label = fixedMeasurer(REFERENCE_LABEL[lang], metrics.nameWeight, metrics.fontPx);
      const names = nameLines(subject.person, lang).map((line) =>
        fixedMeasurer(line, metrics.nameWeight, metrics.fontPx),
      );
      const text = Math.min(metrics.maxWidth - 2 * metrics.padding, Math.max(label, ...names));
      return {
        width: Math.max(card.width, Math.ceil(text + 2 * metrics.padding + 1)),
        height: card.height,
      };
    }
    return unknownCardSize(metrics);
  };
}

// --- checks of a whole-tree layout, shared by the tests -----------------------

export interface Segment {
  link: string;
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

/** Every straight piece of every line (zero-length pieces left out). */
export function segments(layout: { links: readonly Link[] }): Segment[] {
  const found: Segment[] = [];
  for (const link of layout.links) {
    link.points.slice(1).forEach((to, i) => {
      const from = link.points[i]!;
      if (from.x === to.x && from.y === to.y) return;
      found.push({
        link: link.key,
        x0: Math.min(from.x, to.x),
        y0: Math.min(from.y, to.y),
        x1: Math.max(from.x, to.x),
        y1: Math.max(from.y, to.y),
      });
    });
  }
  return found;
}

/**
 * Boxes that overlap, or stand closer than `gap` to their neighbour in a row
 * (`partnerGap` between two cards of one couple group, `together`).
 */
export function crowded(
  boxes: readonly Box[],
  gap: number,
  partnerGap = gap,
  together: (a: Box, b: Box) => boolean = () => false,
): string[] {
  const found: string[] = [];
  const rows = new Map<number, Box[]>();
  for (const box of boxes) {
    const row = rows.get(box.generation);
    if (row) row.push(box);
    else rows.set(box.generation, [box]);
  }
  const spans = [...rows.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([generation, row]) => {
      row.sort((a, b) => a.x - b.x);
      row.slice(1).forEach((box, i) => {
        const before = row[i]!;
        const wanted = together(before, box) ? partnerGap : gap;
        if (box.x - (before.x + before.width) < wanted) {
          found.push(`${before.key} / ${box.key}: ${box.x - (before.x + before.width)}`);
        }
      });
      const top = Math.min(...row.map((box) => box.y));
      const bottom = Math.max(...row.map((box) => box.y + box.height));
      return { generation, top, bottom };
    });
  // Rows themselves never overlap.
  spans.slice(1).forEach((span, i) => {
    if (span.top < spans[i]!.bottom)
      found.push(`rows ${spans[i]!.generation} / ${span.generation}`);
  });
  return found;
}

/** Lines that pass through the inside of a card (1 px in from its edge). */
export function linesThroughCards(layout: WholeLayout): string[] {
  const found: string[] = [];
  for (const seg of segments(layout)) {
    const { boxes } = layout.rowIndex.query({
      x: seg.x0,
      y: seg.y0,
      width: seg.x1 - seg.x0,
      height: seg.y1 - seg.y0,
    });
    for (const i of boxes) {
      const card = layout.boxes[i]!;
      const x0 = Math.max(seg.x0, card.x + 1);
      const x1 = Math.min(seg.x1, card.x + card.width - 1);
      const y0 = Math.max(seg.y0, card.y + 1);
      const y1 = Math.min(seg.y1, card.y + card.height - 1);
      if (x0 <= x1 && y0 <= y1) found.push(`${seg.link} through ${card.key}`);
    }
  }
  return found;
}

/** The family a line belongs to (`couple|F1|…`, `bus|F1`, `descent|F1|…`, `cross|F1|…`). */
export function familyOfLink(key: string): string {
  return key.split('|')[1] ?? key;
}

/**
 * Pieces of lines of two different families that run along each other (on
 * the same y, or the same x, for more than half a pixel): two lines drawn
 * on top of each other, which nobody could tell apart.
 */
export function linesAlongEachOther(layout: WholeLayout): string[] {
  const found: string[] = [];
  const check = (list: Segment[], along: 'x' | 'y'): void => {
    const groups = new Map<number, Segment[]>();
    for (const seg of list) {
      const at = Math.round((along === 'y' ? seg.y0 : seg.x0) * 100) / 100;
      const group = groups.get(at);
      if (group) group.push(seg);
      else groups.set(at, [seg]);
    }
    for (const group of groups.values()) {
      group.sort((a, b) => (along === 'y' ? a.x0 - b.x0 : a.y0 - b.y0));
      for (let i = 0; i < group.length; i++) {
        const a = group[i]!;
        const end = along === 'y' ? a.x1 : a.y1;
        for (let j = i + 1; j < group.length; j++) {
          const b = group[j]!;
          const start = along === 'y' ? b.x0 : b.y0;
          if (start > end - 0.5) break;
          if (familyOfLink(a.link) !== familyOfLink(b.link)) found.push(`${a.link} / ${b.link}`);
        }
      }
    }
  };
  const all = segments(layout);
  check(
    all.filter((seg) => seg.y0 === seg.y1),
    'y',
  );
  check(
    all.filter((seg) => seg.x0 === seg.x1),
    'x',
  );
  return found;
}

/**
 * Crossings of the lines of parents to their home children (`bus` and
 * `descent` lines) with each other, between different families. The layout
 * keeps these apart (the buses of a channel never share a span); cross
 * lines may cross them.
 */
export function homeLineCrossings(layout: WholeLayout): string[] {
  const home = segments(layout).filter(
    (seg) => seg.link.startsWith('bus|') || seg.link.startsWith('descent|'),
  );
  const horizontal = home.filter((seg) => seg.y0 === seg.y1).sort((a, b) => a.x0 - b.x0);
  const vertical = home.filter((seg) => seg.x0 === seg.x1).sort((a, b) => a.x0 - b.x0);
  const found: string[] = [];
  let from = 0;
  for (const h of horizontal) {
    // Vertical pieces whose x is strictly inside the horizontal one.
    while (from < vertical.length && vertical[from]!.x0 <= h.x0) from++;
    for (let i = from; i < vertical.length && vertical[i]!.x0 < h.x1; i++) {
      const v = vertical[i]!;
      if (v.y0 < h.y0 && h.y0 < v.y1 && familyOfLink(v.link) !== familyOfLink(h.link)) {
        found.push(`${h.link} x ${v.link}`);
      }
    }
  }
  return found;
}

/** Proper crossings of cross lines with any other line (counted, not forbidden). */
export function crossLineCrossings(layout: WholeLayout): number {
  const all = segments(layout);
  const cross = all.filter((seg) => seg.link.startsWith('cross|'));
  let count = 0;
  for (const c of cross) {
    for (const o of all) {
      if (o.link === c.link) continue;
      const cHorizontal = c.y0 === c.y1;
      const oHorizontal = o.y0 === o.y1;
      if (cHorizontal === oHorizontal) continue;
      const h = cHorizontal ? c : o;
      const v = cHorizontal ? o : c;
      if (h.x0 < v.x0 && v.x0 < h.x1 && v.y0 < h.y0 && h.y0 < v.y1) count++;
    }
  }
  return count;
}

/** A small tree from people [id, sex, born] and families [id, HUSB, WIFE, children]. */
export function family(
  persons: readonly (readonly [string, 'M' | 'F' | 'U', number | null])[],
  families: readonly (readonly [string, string | null, string | null, readonly string[]])[],
): ViewModel {
  const m: ViewModel = { rev: 1, persons: [], families: [] };
  const names = ['Bence', 'Anna', 'Csaba', 'Dóra', 'Ernő', 'Fanni', 'Gábor', 'Hajnalka'];
  persons.forEach(([id, sex, born], i) =>
    m.persons.push({
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given: names[i % names.length]!, surname: 'Pálfi' }],
      sex,
      birthYear: born,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: [],
      fams: [],
    }),
  );
  const person = (id: string): Person => m.persons.find((p) => p.id === id)!;
  for (const [id, husband, wife, children] of families) {
    m.families.push({ id, partners: [husband, wife], children: [...children], marrYear: null });
    for (const p of [husband, wife]) if (p) person(p).fams.push(id);
    for (const c of children) person(c).famc.push(id);
  }
  return m;
}

/** A tree for tests from a short description; famc and fams are filled in from the families. */
export function makeTree(
  persons: readonly (readonly [
    id: string,
    given: string,
    surname: string,
    sex: Sex,
    born: number | null,
  ])[],
  families: readonly (readonly [
    id: string,
    partners: readonly [string | null, string | null],
    children: readonly string[],
    married?: number,
  ])[],
): TreeIndex {
  const famc = new Map<string, string[]>();
  const fams = new Map<string, string[]>();
  for (const [id, partners, children] of families) {
    for (const p of partners) if (p !== null) fams.set(p, [...(fams.get(p) ?? []), id]);
    for (const c of children) famc.set(c, [...(famc.get(c) ?? []), id]);
  }
  return indexViewModel({
    rev: 1,
    persons: persons.map(([id, given, surname, sex, born]) => ({
      id,
      uid: `uid-${id}`,
      names: [{ type: 'birth', given, surname }],
      sex,
      birthYear: born,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: famc.get(id) ?? [],
      fams: fams.get(id) ?? [],
    })),
    families: families.map(([id, partners, children, married]) => ({
      id,
      partners: [partners[0], partners[1]],
      children: [...children],
      marrYear: married ?? null,
    })),
  });
}

/** The same tree with its people and families stored in another order. */
export function reordered(index: TreeIndex, order: (ids: string[]) => string[]): TreeIndex {
  const persons = order([...index.persons.keys()]).map((id) => index.persons.get(id)!);
  const families = order([...index.families.keys()]).map((id) => index.families.get(id)!);
  return indexViewModel({ rev: index.rev, persons, families });
}

/** A deterministic shuffle (a small linear congruential generator). */
export function shuffled<T>(items: readonly T[], seed: number): T[] {
  const result = [...items];
  let state = seed >>> 0;
  for (let i = result.length - 1; i > 0; i--) {
    state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
    const j = state % (i + 1);
    [result[i], result[j]] = [result[j]!, result[i]!];
  }
  return result;
}

/**
 * A cut of a tree: the first `size` people reached from `start` through
 * parents, partners and children (breadth first, in id order), with only
 * the families and family members among them.
 */
export function cut(index: TreeIndex, start: string, size: number): TreeIndex {
  const kept = new Set<string>([start]);
  const queue = [start];
  for (let k = 0; k < queue.length && kept.size < size; k++) {
    const person = index.persons.get(queue[k]!)!;
    const next: string[] = [];
    for (const familyId of [...person.famc, ...person.fams]) {
      const family = index.families.get(familyId);
      if (!family) continue;
      for (const id of [...family.partners, ...family.children]) {
        if (id !== null && index.persons.has(id)) next.push(id);
      }
    }
    for (const id of next.sort()) {
      if (kept.size >= size) break;
      if (!kept.has(id)) {
        kept.add(id);
        queue.push(id);
      }
    }
  }
  const families = [...index.families.values()]
    .map((family) => ({
      ...family,
      partners: family.partners.map((id) => (id !== null && kept.has(id) ? id : null)) as [
        string | null,
        string | null,
      ],
      children: family.children.filter((id) => kept.has(id)),
    }))
    .filter((family) => family.children.length + family.partners.filter((id) => id).length > 0);
  const familyIds = new Set(families.map((family) => family.id));
  const persons = [...kept].map((id) => {
    const person = index.persons.get(id)!;
    return {
      ...person,
      famc: person.famc.filter((f) => familyIds.has(f)),
      fams: person.fams.filter((f) => familyIds.has(f)),
    };
  });
  return indexViewModel({ rev: index.rev, persons, families });
}

export function personBoxes(layout: WholeLayout): PersonBox[] {
  return layout.boxes.filter((box): box is PersonBox => box.kind === 'person');
}

export function references(layout: WholeLayout): ReferenceBox[] {
  return layout.boxes.filter((box): box is ReferenceBox => box.kind === 'reference');
}

export function card(layout: WholeLayout, id: string): PersonBox {
  const box = layout.boxes[layout.boxOf.get(id)!];
  if (!box || box.kind !== 'person') throw new Error(`no card for ${id}`);
  return box;
}

export function link(layout: WholeLayout, key: string): Link | undefined {
  return layout.links.find((l) => l.key === key);
}

export const centre = (box: Box): number => box.x + box.width / 2;

/** The parts of a layout that are data (the row index is functions). */
export function data(layout: WholeLayout) {
  const rest: Partial<WholeLayout> = { ...layout };
  delete rest.rowIndex;
  return { ...rest, boxOf: [...layout.boxOf] };
}

/**
 * Everything the layout promises about any whole map. Returns the broken
 * promises as text, so that a failing test says what is wrong.
 */
export function audit(index: TreeIndex, layout: WholeLayout, textScale: number): string[] {
  const problems: string[] = [];
  const persons = personBoxes(layout);
  // (1) Everybody exactly once, as an ordinary card.
  const seen = new Map<string, number>();
  for (const box of persons) seen.set(box.personId, (seen.get(box.personId) ?? 0) + 1);
  for (const id of index.persons.keys()) {
    if (seen.get(id) !== 1) problems.push(`${id} has ${seen.get(id) ?? 0} cards`);
  }
  if (persons.length !== index.persons.size) problems.push('extra person cards');
  if (persons.some((box) => box.copies !== 1 || box.focus)) problems.push('copies or focus set');
  if (layout.people !== index.persons.size) problems.push('people count');
  if (new Set(layout.boxes.map((b) => b.key)).size !== layout.boxes.length)
    problems.push('box keys');
  if (new Set(layout.links.map((l) => l.key)).size !== layout.links.length)
    problems.push('link keys');
  // Reading order.
  layout.boxes.slice(1).forEach((box, i) => {
    const before = layout.boxes[i]!;
    if (
      before.generation > box.generation ||
      (before.generation === box.generation && before.x >= box.x)
    ) {
      problems.push(`reading order at ${box.key}`);
    }
  });
  // (2) No overlaps, and the gap between cards of a row: 28 px (at text
  // scale 1) between people, 16 px between partners of one couple group.
  const group = new Map<string, string>();
  const find = (id: string): string => {
    let root = id;
    while (group.has(root) && group.get(root) !== root) root = group.get(root)!;
    return root;
  };
  for (const family of index.families.values()) {
    const [a, ...rest] = family.partners.filter(
      (id): id is string => id !== null && index.persons.has(id),
    );
    if (a === undefined) continue;
    for (const b of rest) {
      const ra = find(a);
      const rb = find(b);
      if (ra !== rb) group.set(rb, ra);
      if (!group.has(ra)) group.set(ra, ra);
    }
  }
  const together = (a: Box, b: Box): boolean =>
    a.kind === 'person' &&
    b.kind === 'person' &&
    group.has(a.personId) &&
    find(a.personId) === find(b.personId);
  problems.push(...crowded(layout.boxes, 28 * textScale - 1, 16 * textScale - 1, together));
  // (3) No line through a card; no two families' lines drawn on each other;
  // home lines of different families never cross.
  problems.push(...linesThroughCards(layout));
  problems.push(...linesAlongEachOther(layout).map((p) => `along: ${p}`));
  problems.push(...homeLineCrossings(layout).map((p) => `crossing: ${p}`));
  // (4) Partners in one row; parents one row above children for every line.
  const row = (id: string): number => card(layout, id).generation;
  for (const family of index.families.values()) {
    const partners = family.partners.filter(
      (id): id is string => id !== null && index.persons.has(id),
    );
    if (partners.length === 2 && row(partners[0]!) !== row(partners[1]!)) {
      problems.push(`partners of ${family.id} in two rows`);
    }
  }
  for (const l of layout.links) {
    const [kind, familyId, childId] = l.key.split('|');
    if (kind !== 'descent' && kind !== 'cross') continue;
    const family = index.families.get(familyId!)!;
    const childRow = l.key.startsWith('descent')
      ? layout.boxes.find(
          (b) =>
            (b.kind === 'person' || b.kind === 'reference') &&
            b.personId === childId &&
            (b.kind === 'person' || b.familyId === familyId) &&
            Math.abs(centre(b) - l.points[l.points.length - 1]!.x) < 0.01,
        )?.generation
      : row(childId!);
    if (childRow === undefined) {
      problems.push(`${l.key} ends on no card`);
      continue;
    }
    for (const parent of family.partners) {
      if (parent !== null && index.persons.has(parent) && row(parent) !== childRow - 1) {
        problems.push(`${l.key}: parent row ${row(parent)}, child row ${childRow}`);
      }
    }
  }
  // Every parent link: a line from the family's bus, a cross line, or a reference card.
  const cycles = new Set(
    layout.problems.filter((p) => p.startsWith('cycle:')).map((p) => p.slice(6)),
  );
  for (const person of index.persons.values()) {
    for (const familyId of new Set(person.famc)) {
      if (!index.families.has(familyId)) continue;
      const home = link(layout, `descent|${familyId}|${person.id}`);
      const homeEnd = home?.points[home.points.length - 1];
      const own = card(layout, person.id);
      const byLine =
        homeEnd !== undefined && Math.abs(homeEnd.x - centre(own)) < 0.01 && homeEnd.y === own.y;
      const byCross = link(layout, `cross|${familyId}|${person.id}`) !== undefined;
      const byReference = references(layout).some(
        (b) => b.personId === person.id && b.familyId === familyId,
      );
      const count = [byLine, byCross, byReference].filter(Boolean).length;
      if (count !== 1 && !(count === 0 && cycles.has(person.id))) {
        problems.push(
          `${person.id} in ${familyId}: line ${byLine}, cross ${byCross}, reference ${byReference}`,
        );
      }
    }
  }
  // (5) Children of a family from the oldest, left to right.
  for (const family of index.families.values()) {
    const xs = layout.links
      .filter((l) => l.key.startsWith(`descent|${family.id}|`))
      .map((l) => ({ x: l.points[0]!.x, id: l.key.split('|')[2]! }))
      .sort((a, b) => a.x - b.x);
    const years = xs.map(({ id }) => yearKey(index.persons.get(id)!.birthYear));
    if (years.some((year, i) => i > 0 && year < years[i - 1]!)) {
      problems.push(`children of ${family.id} out of order: ${xs.map((x) => x.id).join(' ')}`);
    }
  }
  // Nothing placed under a unit reaches into its row (place.ts).
  problems.push(
    ...layout.problems.filter((p) => p.startsWith('under-row:') || p.startsWith('unreached:')),
  );
  // The index finds the same as a look at every box.
  for (const box of layout.boxes) {
    if (
      box.kind === 'person' &&
      layout.rowIndex.boxOf(box.personId) !== layout.boxes.indexOf(box)
    ) {
      problems.push(`boxOf ${box.personId}`);
    }
  }
  return problems;
}

/**
 * The same tree with its ids handed out in the order the app would have
 * created them, when it was entered from `start` outward: for each person in
 * turn, their own families (partners and children) and then their parents'
 * families, breadth first (people and families nobody reaches keep their
 * order, after the others). The sample trees' ids do not follow the order of
 * entry; rules that use the order of record must also hold on this one.
 */
export function inAppOrder(model: ViewModel, start: string): ViewModel {
  const persons = new Map(model.persons.map((p) => [p.id, p]));
  const families = new Map(model.families.map((f) => [f.id, f]));
  const personId = new Map<string, string>();
  const familyId = new Map<string, string>();
  const givePerson = (id: string): void => {
    if (!personId.has(id)) personId.set(id, `I${personId.size + 1}`);
  };
  const giveFamily = (id: string): void => {
    if (!familyId.has(id)) familyId.set(id, `F${familyId.size + 1}`);
  };
  const queue = [start];
  givePerson(start);
  for (let k = 0; k < queue.length; k++) {
    const person = persons.get(queue[k]!)!;
    for (const id of [...person.fams, ...person.famc]) {
      const family = families.get(id);
      if (!family) continue;
      giveFamily(id);
      for (const x of [...family.partners, ...family.children]) {
        if (x !== null && persons.has(x) && !personId.has(x)) {
          givePerson(x);
          queue.push(x);
        }
      }
    }
  }
  for (const p of model.persons) givePerson(p.id);
  for (const f of model.families) giveFamily(f.id);
  const person = (id: string | null): string | null => (id === null ? null : personId.get(id)!);
  return {
    ...model,
    persons: model.persons.map((p) => ({
      ...p,
      id: personId.get(p.id)!,
      famc: p.famc.map((f) => familyId.get(f) ?? f),
      fams: p.fams.map((f) => familyId.get(f) ?? f),
    })),
    families: model.families.map((f) => ({
      ...f,
      id: familyId.get(f.id)!,
      partners: [person(f.partners[0]), person(f.partners[1])] as typeof f.partners,
      children: f.children.map((c) => personId.get(c) ?? c),
    })),
  };
}
