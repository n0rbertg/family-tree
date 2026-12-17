// Topola 4 as a layout engine.
//
// Only Topola's browser-free half is used: `computeLayout` (hourglass tree
// building, duplicate ids for people who are related twice, cycle guards,
// tidy-tree positions) and `createLinkRouter` (the corner points of the
// lines). Topola draws nothing here: `createChart`, its presets and the
// <style> element it would add to the page are never reached, so the strict
// Content-Security-Policy needs no exception.
//
// What this file adds around it:
// - a `FamilyGraph` over our view-model, with made-up people for the missing
//   father and mother of the focus person (the dashed "+ add" cards);
// - a node plug-in that only reports sizes: a Topola node is a couple, and
//   here it is decided which cards a couple consists of and where the lines
//   attach;
// - one rule Topola does not have: a person with several partners is one
//   group of cards, [first partner][person][later partners], with the
//   children of every family below it. Topola would make a node per marriage
//   and put each later partner to the right of everything that descends from
//   the marriages before. So the graph tells Topola that such a person has
//   one family with all the children, and this file draws the partners and
//   starts every child's line at its own parents.

import { computeLayout, createFixedTextMeasurer, createLinkRouter } from 'topola/core';
import type { ChartConfig, FamilyGraph, MeasuredNode, NodePlugin } from 'topola/core';
import {
  SPACING,
  rectOf,
  type Box,
  type CardSubject,
  type GhostKind,
  type LayoutOptions,
  type Link,
  type PersonBox,
  type Point,
  type Rect,
  type Size,
  type TreeEngine,
  type TreeLayout,
} from './engine';
import type { Family, Person, TreeIndex } from './model';

// GEDCOM xrefs cannot contain a colon followed by a space-free word like
// this in practice; `createGraph` checks that no real id collides anyway.
const GHOST_PERSON = 'ghost:parent:';
const GHOST_FAMILY = 'ghost:family';
// The one family Topola is shown for a person who has several.
const ALL_FAMILIES = 'families-of:';

interface Ghost {
  kind: GhostKind;
  /** The real parent family with a free place, or null. */
  familyId: string | null;
}

/** A person with two or more families, drawn as one group of cards. */
interface Marriages {
  /** The id of the family Topola sees in place of the real ones. */
  id: string;
  personId: string;
  /** The real families, in the order of the person's record. */
  families: Family[];
  /** The other partner of every family, or null where nobody is recorded. */
  partners: (string | null)[];
  /** The children of all the families, family by family. */
  children: string[];
  /** Which of the families a child belongs to (the first, if several). */
  familyOfChild: Map<string, number>;
}

interface GraphWithExtras {
  graph: FamilyGraph;
  ghosts: ReadonlyMap<string, Ghost>;
  /** By `Marriages.id`; filled while Topola walks the graph. */
  marriages: ReadonlyMap<string, Marriages>;
  /** Families that were left out of a group of marriages, as problem codes. */
  problems: string[];
}

function ghostKindFor(known: Person | undefined, slot: number): GhostKind {
  if (!known) return slot === 0 ? 'father' : 'mother';
  if (known.sex === 'M') return 'mother';
  if (known.sex === 'F') return 'father';
  return 'parent';
}

function createGraph(index: TreeIndex, focusId: string, options: LayoutOptions): GraphWithExtras {
  const { persons, families } = index;
  const focus = persons.get(focusId);
  const ghosts = new Map<string, Ghost>();
  const problems: string[] = [];

  const displayedParentFamily = (person: Person): Family | undefined => {
    const id = person.famc[0];
    return id === undefined ? undefined : families.get(id);
  };
  const realPartners = (family: Family): [string | null, string | null] => {
    const [a, b] = family.partners;
    return [a !== null && persons.has(a) ? a : null, b !== null && persons.has(b) ? b : null];
  };

  // The focus person's parent family as the chart sees it: the real one with
  // its free places taken by ghosts, or a made-up one with two ghosts.
  let focusParents: { id: string; partners: [string | null, string | null] } | undefined;
  if (focus && options.ghostParents) {
    const family = displayedParentFamily(focus);
    const partners: [string | null, string | null] = family ? realPartners(family) : [null, null];
    const known = partners.map((id) => (id === null ? undefined : persons.get(id)));
    for (const slot of [0, 1] as const) {
      if (partners[slot] !== null) continue;
      const ghostId = `${GHOST_PERSON}${slot}`;
      ghosts.set(ghostId, {
        kind: ghostKindFor(known[1 - slot], slot),
        familyId: family?.id ?? null,
      });
      partners[slot] = ghostId;
    }
    if (ghosts.size > 0) {
      focusParents = { id: family?.id ?? GHOST_FAMILY, partners };
    }
  }
  if (persons.has(`${GHOST_PERSON}0`) || persons.has(`${GHOST_PERSON}1`)) {
    throw new Error('tree: a person id collides with the ids of ghost cards');
  }
  if (families.has(GHOST_FAMILY)) {
    throw new Error('tree: a family id collides with the id of the ghost family');
  }

  // Partners of the focus person, whose own ancestors are left out unless
  // the options ask for them.
  const skipAncestorsOf = new Set<string>();
  if (focus && !options.partnerAncestors) {
    for (const familyId of focus.fams) {
      for (const partner of families.get(familyId)?.partners ?? []) {
        if (partner !== null && partner !== focusId) skipAncestorsOf.add(partner);
      }
    }
  }

  // People with several families, worked out when Topola first asks for
  // their families.
  const marriagesOfPerson = new Map<string, Marriages | null>();
  const marriages = new Map<string, Marriages>();
  const marriagesOf = (personId: string): Marriages | null => {
    const known = marriagesOfPerson.get(personId);
    if (known !== undefined) return known;
    let found: Marriages | null = null;
    const person = persons.get(personId);
    if (person && person.fams.length > 1) {
      const own: Family[] = [];
      const skipped: string[] = [];
      for (const familyId of new Set(person.fams)) {
        const family = families.get(familyId);
        if (!family) skipped.push('MISSING_FAMILY');
        else if (!family.partners.includes(personId)) skipped.push('ASYMMETRIC_SPOUSE_LINK');
        else own.push(family);
      }
      // With one usable family or none Topola gets the record as it is, and
      // reports what is wrong with it itself.
      if (own.length > 1) {
        const id = `${ALL_FAMILIES}${personId}`;
        if (families.has(id)) {
          throw new Error('tree: a family id collides with the id of a group of marriages');
        }
        const children: string[] = [];
        const familyOfChild = new Map<string, number>();
        own.forEach((family, i) => {
          for (const child of family.children) {
            if (familyOfChild.has(child)) continue;
            familyOfChild.set(child, i);
            children.push(child);
          }
        });
        found = {
          id,
          personId,
          families: own,
          partners: own.map((family) => {
            const other = realPartners(family).find((partner) => partner !== personId);
            return other ?? null;
          }),
          children,
          familyOfChild,
        };
        marriages.set(id, found);
        problems.push(...skipped);
      }
    }
    marriagesOfPerson.set(personId, found);
    return found;
  };

  const graph: FamilyGraph = {
    hasPerson: (id) => persons.has(id) || ghosts.has(id),
    hasFamily: (id) =>
      families.has(id) ||
      marriages.has(id) ||
      (focusParents !== undefined && id === focusParents.id),
    getPersonParentFamily(personId) {
      if (personId === focusId && focusParents) return focusParents.id;
      if (skipAncestorsOf.has(personId)) return null;
      const person = persons.get(personId);
      return person?.famc[0] ?? null;
    },
    getPersonSpouseFamilies(personId) {
      const group = marriagesOf(personId);
      return group ? [group.id] : (persons.get(personId)?.fams ?? []);
    },
    getFamilyPartners(familyId) {
      if (focusParents && familyId === focusParents.id) return focusParents.partners;
      const group = marriages.get(familyId);
      if (group) return [group.personId, group.partners[0] ?? null];
      const family = families.get(familyId);
      return family ? family.partners : [null, null];
    },
    getFamilyChildren(familyId) {
      if (familyId === GHOST_FAMILY) return focus ? [focusId] : [];
      const group = marriages.get(familyId);
      if (group) return group.children;
      return families.get(familyId)?.children ?? [];
    },
  };
  return { graph, ghosts, marriages, problems };
}

/** One card inside a node, relative to the centre of the node. */
interface PlacedCard extends Rect {
  subject: CardSubject;
  /** Person id, ghost id, or '?' for an unknown partner. */
  id: string;
  /** Unique among the cards of the layout. */
  key: string;
  role: 'indi' | 'spouse';
  /** For a later partner of a person: the family the card stands for. */
  family?: Family;
}

/** Where the lines to the children of one family start, relative to the node. */
interface FamilyStart {
  x: number;
  /** On the line between the partners, or at the bottom edge of a card. */
  from: 'line' | 'bottom';
  /** Whether a parent of the family is a ghost or unknown card. */
  tentative: boolean;
}

/** Which cards a Topola node (a couple, or a person with all partners) consists of. */
interface Composition {
  cards: PlacedCard[];
  width: number;
  /** The cards the lines from the parents of the two partners reach. */
  indi: PlacedCard;
  spouse: PlacedCard;
  /** Whether a card of the node is a ghost. */
  tentative: boolean;
  /** One per family: a single one, except for a person with several families. */
  starts: FamilyStart[];
  marriages?: Marriages;
}

interface NodeInput {
  nodeId: string;
  indiId?: string | undefined;
  spouseId?: string | undefined;
  familyId?: string | undefined;
}

function centreX(card: Rect): number {
  return card.x + card.width / 2;
}

function compose(
  node: NodeInput,
  index: TreeIndex,
  extras: GraphWithExtras,
  options: LayoutOptions,
  sizeOf: (id: string, subject: CardSubject) => Size,
): Composition | undefined {
  const coupleGap = SPACING.couple * options.textScale;
  const subjectOf = (id: string): CardSubject | undefined => {
    const ghost = extras.ghosts.get(id);
    if (ghost) return { kind: 'ghost', ghost: ghost.kind };
    const person = index.persons.get(id);
    return person ? { kind: 'person', person } : undefined;
  };

  type Slot = Omit<PlacedCard, keyof Rect>;
  const slots: Slot[] = [];
  const add = (id: string | undefined, role: 'indi' | 'spouse', family?: Family): boolean => {
    const subject = id === undefined ? undefined : subjectOf(id);
    if (id === undefined || !subject) return false;
    // A later partner is told apart by the family: somebody may have
    // married the same person twice.
    const key = family ? `${node.nodeId}|${family.id}|${id}` : `${node.nodeId}|${id}`;
    slots.push(family ? { id, key, role, subject, family } : { id, key, role, subject });
    return true;
  };

  const group = node.familyId === undefined ? undefined : extras.marriages.get(node.familyId);
  // Per family of a group: the card of the other partner, if there is one.
  const partnerSlots: (Slot | undefined)[] = [];
  if (group) {
    // The first partner on the left, the person, then the later partners.
    const first = group.partners[0] ?? undefined;
    partnerSlots.push(add(first, 'spouse') ? slots[slots.length - 1] : undefined);
    if (!add(group.personId, 'indi')) return undefined;
    group.families.slice(1).forEach((family, i) => {
      if (!add(group.partners[i + 1] ?? undefined, 'spouse', family)) {
        // Nobody on record: a placeholder keeps the families apart.
        slots.push({
          id: '?',
          key: `${node.nodeId}|${family.id}|?`,
          role: 'spouse',
          subject: { kind: 'unknown' },
          family,
        });
      }
      partnerSlots.push(slots[slots.length - 1]);
    });
  } else {
    add(node.indiId, 'indi');
    add(node.spouseId, 'spouse');
  }
  if (slots.length === 0) return undefined;

  const sizes = slots.map((slot) => sizeOf(slot.id, slot.subject));
  const width =
    sizes.reduce((sum, size) => sum + size.width, 0) + coupleGap * Math.max(0, slots.length - 1);
  let x = -width / 2;
  const cards = slots.map((slot, i): PlacedCard => {
    const size = sizes[i] ?? { width: 0, height: 0 };
    const card = { ...slot, x, y: -size.height / 2, ...size };
    x += size.width + coupleGap;
    return card;
  });
  const first = cards[0];
  if (!first) return undefined;
  const indi = cards.find((card) => card.role === 'indi') ?? first;
  const spouse = cards.find((card) => card.role === 'spouse') ?? first;
  const between = (left: Rect, right: Rect): number => (left.x + left.width + right.x) / 2;
  const tentative = cards.some((card) => card.subject.kind === 'ghost');

  let starts: FamilyStart[];
  if (group) {
    starts = group.families.map((_, i): FamilyStart => {
      const slot = partnerSlots[i];
      const card = slot ? cards[slots.indexOf(slot)] : undefined;
      const unknown = card?.subject.kind === 'unknown';
      // The children of the first family hang from the line to the first
      // partner, or from the person's card if there is none; those of the
      // second from the line to the second partner; those of further
      // families from that partner's card, which has no line beside it.
      if (!card) return { x: centreX(indi), from: 'bottom', tentative: false };
      if (i === 0) return { x: between(card, indi), from: 'line', tentative: false };
      if (i === 1) return { x: between(indi, card), from: 'line', tentative: unknown };
      return { x: centreX(card), from: 'bottom', tentative: unknown };
    });
  } else {
    const second = cards[1];
    starts = [
      second
        ? { x: between(first, second), from: 'line', tentative }
        : { x: centreX(first), from: 'bottom', tentative },
    ];
  }
  const composition: Composition = { cards, width, indi, spouse, tentative, starts };
  if (group) composition.marriages = group;
  return composition;
}

/**
 * The heights at which the lines of the families of one person run across to
 * their children, as steps from the usual height (0, ±1, ±2, …): chosen so
 * that the line of one family is never drawn along that of another.
 *
 * A family whose children are all to the left of its start goes left, and of
 * those the leftmost start runs highest; to the right it is the mirror
 * image; a family that stands over its own children runs lowest.
 */
function busLevels(
  families: readonly ({ start: number; min: number; max: number } | undefined)[],
): {
  levels: number[];
  count: number;
} {
  const left: number[] = [];
  const right: number[] = [];
  const over: number[] = [];
  families.forEach((family, i) => {
    if (!family) return;
    if (family.start > family.max) left.push(i);
    else if (family.start < family.min) right.push(i);
    else over.push(i);
  });
  const levels = families.map(() => 0);
  left.forEach((family, level) => (levels[family] = level));
  [...right].reverse().forEach((family, level) => (levels[family] = level));
  const sideways = Math.max(left.length, right.length);
  for (const family of over) levels[family] = sideways;
  return { levels, count: sideways + (over.length > 0 ? 1 : 0) };
}

/**
 * The brothers and sisters of a person who are shown in the tree: the other
 * children of the parent family the tree shows (`famc[0]`), split into those
 * who come before the person and those who come after. The order is the side
 * panel's: by year of birth, unknown years last, the family's own order
 * where years are equal or missing. Half-siblings (children of one parent
 * with somebody else) are not among them: their other parent is not in the
 * tree, and the side panel lists them.
 */
export function siblingsOf(
  index: TreeIndex,
  personId: string,
): { before: string[]; after: string[] } {
  const none = { before: [], after: [] };
  const person = index.persons.get(personId);
  const familyId = person?.famc[0];
  const family = familyId === undefined ? undefined : index.families.get(familyId);
  if (!person || !family) return none;
  const children = [...new Set(family.children)].filter((id) => index.persons.has(id));
  if (!children.includes(personId)) children.push(personId);
  if (children.length < 2) return none;
  const born = (id: string): number => index.persons.get(id)?.birthYear ?? 9999;
  // Array.prototype.sort is stable: the family's order decides a tie.
  const ordered = children.sort((a, b) => born(a) - born(b));
  const at = ordered.indexOf(personId);
  return { before: ordered.slice(0, at), after: ordered.slice(at + 1) };
}

function layout(index: TreeIndex, focusId: string, options: LayoutOptions): TreeLayout {
  const empty = (problems: string[]): TreeLayout => ({
    engine: 'topola',
    boxes: [],
    links: [],
    bounds: { x: 0, y: 0, width: 0, height: 0 },
    problems,
  });
  if (!index.persons.has(focusId)) return empty(['MISSING_START_PERSON']);

  const scale = options.textScale;
  const extras = createGraph(index, focusId, options);
  const { ghosts } = extras;

  // Topola asks once for the sizes of all nodes. That is where it is decided
  // which cards every node consists of; the node reports the size of the
  // group and the points where lines attach, and draws nothing.
  const compositions = new Map<string, Composition>();
  let rowHeight = 0;
  const sizes = new Map<string, Size>();
  const sizeOf = (id: string, subject: CardSubject): Size => {
    let size = sizes.get(id);
    if (!size) {
      size = options.cardSize(subject);
      sizes.set(id, size);
    }
    return size;
  };
  const nodePlugin: NodePlugin = {
    sizeNodes(nodes) {
      for (const node of nodes) {
        const composition = compose(node, index, extras, options, sizeOf);
        if (!composition) continue;
        compositions.set(node.nodeId, composition);
        for (const card of composition.cards) rowHeight = Math.max(rowHeight, card.height);
      }
      const half = rowHeight / 2;
      const result = new Map<string, MeasuredNode>();
      for (const [nodeId, composition] of compositions) {
        const start = composition.starts[0];
        result.set(nodeId, {
          extents: {
            alongBefore: half,
            alongAfter: half,
            acrossBefore: composition.width / 2,
            acrossAfter: composition.width / 2,
          },
          anchors: {
            indiParents: { along: -half, across: centreX(composition.indi) },
            spouseParents: { along: -half, across: centreX(composition.spouse) },
            children: {
              along: start?.from === 'line' ? 0 : half,
              across: start?.x ?? 0,
            },
          },
          regions: [],
        });
      }
      return result;
    },
    drawNode: () => {
      throw new Error('tree: Topola is used for layout only');
    },
  };

  const config: ChartConfig = {
    graph: extras.graph,
    chart: 'hourglass',
    direction: 'down',
    maxAncestorGenerations: Math.max(0, options.generationsUp),
    maxDescendantGenerations: Math.max(0, options.generationsDown),
    nodePlugin,
    theme: {
      siblingSpacing: SPACING.sibling * scale,
      generationSpacing: SPACING.generation * scale,
      margin: 0,
    },
    // Nothing measures text through Topola; without this it would create a
    // canvas on every call.
    textMeasurer: createFixedTextMeasurer(),
  };
  const result = computeLayout({ startIndi: focusId }, config);
  const problems = [...new Set([...result.problems.map((p) => p.code), ...extras.problems])];
  if (result.nodes.length === 0) return empty(problems);
  const route = createLinkRouter(result, { generationSpacing: SPACING.generation * scale });
  const nodeById = new Map(result.nodes.map((node) => [node.id, node]));
  const half = rowHeight / 2;

  // Topola centres the parents over the node of the focus person. Where that
  // node is the person with several partners, its middle is somewhere among
  // the partners, so everybody above is moved to stand over the person. (A
  // couple keeps the parents over the two of them: that is what lets four
  // cards share a phone screen.)
  const rootNode = result.nodes.find((node) => node.isRoot);
  const rootComposition = rootNode ? compositions.get(rootNode.id) : undefined;
  const lift = rootComposition?.marriages ? centreX(rootComposition.indi) : 0;
  const liftOf = (node: { generation: number } | undefined): number =>
    node && node.generation < 0 ? lift : 0;

  const boxes: Box[] = [];
  const copies = new Map<string, number>();
  let focusBox: Box | undefined;
  // Where the cards of the focus person's node are in `boxes`: the brothers
  // and sisters go before and after them, in the order of reading.
  let rootFirst = -1;
  let rootAfter = -1;
  for (const node of result.nodes) {
    const composition = compositions.get(node.id);
    if (!composition) continue;
    if (node === rootNode) rootFirst = boxes.length;
    for (const card of composition.cards) {
      const base = {
        key: card.key,
        generation: node.generation,
        x: node.x + card.x + liftOf(node),
        y: node.y + card.y,
        width: card.width,
        height: card.height,
      };
      let box: Box;
      if (card.subject.kind === 'person') {
        const focus = node.isRoot && card.role === 'indi' && card.id === focusId;
        box = { ...base, kind: 'person', personId: card.id, focus, copies: 1 };
        copies.set(card.id, (copies.get(card.id) ?? 0) + 1);
        if (focus) focusBox = box;
      } else if (card.subject.kind === 'ghost') {
        const ghost = ghosts.get(card.id);
        box = {
          ...base,
          kind: 'ghost',
          ghost: card.subject.ghost,
          childId: focusId,
          familyId: ghost?.familyId ?? null,
        };
      } else {
        box = { ...base, kind: 'unknown', familyId: card.family?.id ?? node.familyId ?? '' };
      }
      boxes.push(box);
    }
    if (node === rootNode) rootAfter = boxes.length;
  }

  // The brothers and sisters, in the focus person's row: the elder to the
  // left of the focus person's group of cards, the younger to the right,
  // each alone (pressing one centres the tree on them, which shows theirs).
  // Topola's hourglass has no place for them, so they are added here, after
  // its pass. Nothing else in that row exists (the ancestors climb from the
  // focus person only, the descendants hang below), so nothing has to move;
  // the parents stay over the focus person, and a long row of siblings runs
  // off to the sides like a long row of children does.
  const siblings =
    options.siblings && options.generationsUp >= 1 && rootNode && rootComposition && rootFirst >= 0
      ? siblingsOf(index, focusId)
      : { before: [], after: [] };
  const siblingBoxes: PersonBox[] = [];
  if (rootNode && rootComposition && siblings.before.length + siblings.after.length > 0) {
    const gap = SPACING.sibling * scale;
    /** A card that starts at `x` (to the right) or ends there (to the left). */
    const place = (id: string, x: number, side: 'left' | 'right'): PersonBox | undefined => {
      const person = index.persons.get(id);
      if (!person) return undefined;
      const size = sizeOf(id, { kind: 'person', person });
      const box: PersonBox = {
        key: `sibling|${id}`,
        generation: rootNode.generation,
        x: side === 'left' ? x - size.width : x,
        y: rootNode.y - size.height / 2,
        width: size.width,
        height: size.height,
        kind: 'person',
        personId: id,
        focus: false,
        copies: 1,
        sibling: true,
      };
      copies.set(id, (copies.get(id) ?? 0) + 1);
      return box;
    };
    // Outwards from the group: the nearest sibling first.
    const elder: PersonBox[] = [];
    let left = rootNode.x - rootComposition.width / 2;
    for (const id of [...siblings.before].reverse()) {
      const box = place(id, left - gap, 'left');
      if (!box) continue;
      elder.unshift(box);
      left = box.x;
    }
    const younger: PersonBox[] = [];
    let right = rootNode.x + rootComposition.width / 2;
    for (const id of siblings.after) {
      const box = place(id, right + gap, 'right');
      if (!box) continue;
      younger.push(box);
      right = box.x + box.width;
    }
    boxes.splice(rootAfter, 0, ...younger);
    boxes.splice(rootFirst, 0, ...elder);
    siblingBoxes.push(...elder, ...younger);
  }

  // Keys that stay the same when the focus moves: the person, counted from
  // the left for somebody who is there more than once. The view keeps the
  // card of a person who is in both layouts and only moves it.
  const numbered = new Map<string, number>();
  for (const box of [...boxes].sort((a, b) => a.generation - b.generation || a.x - b.x)) {
    const name =
      box.kind === 'person'
        ? `person|${box.personId}`
        : box.kind === 'ghost'
          ? `ghost|${box.ghost}`
          : `unknown|${box.familyId}`;
    const count = (numbered.get(name) ?? 0) + 1;
    numbered.set(name, count);
    box.key = count === 1 ? name : `${name}|${count}`;
    if (box.kind === 'person') box.copies = copies.get(box.personId) ?? 1;
  }

  const links: Link[] = [];
  // The lines between partners.
  for (const node of result.nodes) {
    const composition = compositions.get(node.id);
    if (!composition) continue;
    const { cards, indi } = composition;
    if (!composition.marriages) {
      const left = cards[0];
      const right = cards[1];
      if (!left || !right) continue;
      links.push({
        key: `couple|${node.id}`,
        kind: 'couple',
        points: [
          { x: node.x + left.x + left.width + liftOf(node), y: node.y },
          { x: node.x + right.x + liftOf(node), y: node.y },
        ],
        tentative: composition.tentative,
      });
      continue;
    }
    // A person with several families: a plain line to the first partner, a
    // dashed one to the next, and over the cards in between to the others.
    const at = cards.indexOf(indi);
    cards.forEach((card, i) => {
      if (i === at) return;
      const tentative = card.subject.kind === 'unknown';
      if (i < at) {
        links.push({
          key: `couple|${node.id}`,
          kind: 'couple',
          points: [
            { x: node.x + card.x + card.width, y: node.y },
            { x: node.x + indi.x, y: node.y },
          ],
          tentative,
        });
        return;
      }
      const position = i - at;
      let points: Point[];
      if (position === 1) {
        points = [
          { x: node.x + indi.x + indi.width, y: node.y },
          { x: node.x + card.x, y: node.y },
        ];
      } else {
        const step = 10 * scale * (position - 1);
        const startX = node.x + indi.x + indi.width - 12 * scale * (position - 1);
        const endX = node.x + centreX(card);
        const top = node.y + Math.min(indi.y, card.y);
        points = [
          { x: startX, y: top },
          { x: startX, y: top - step },
          { x: endX, y: top - step },
          { x: endX, y: top },
        ];
      }
      links.push({
        key: `remarriage|${node.id}|${card.family?.id ?? i}`,
        kind: 'remarriage',
        points,
        tentative,
      });
    });
  }

  // The lines from parents to children. Topola routes them from the one
  // place a node has for its children; those of a person with several
  // families are moved to start at the family the child belongs to.
  interface Descent {
    link: Link;
    family: number;
  }
  const ofGroup = new Map<string, Descent[]>();
  // The line from the parents down to the focus person, if they are shown.
  let toFocus: Link | undefined;
  for (const link of result.links) {
    if (link.kind !== 'parentChild') continue;
    const routed = route(link);
    if (routed.length < 2) continue;
    // Moved with the people above; a line down to the focus person keeps
    // its lower end where that card is.
    const fromLift = liftOf(nodeById.get(link.fromNodeId));
    const toLift = liftOf(nodeById.get(link.toNodeId));
    const turn = routed.length - 2;
    const points = routed.map((point, i) => ({
      x: point.x + (i < turn ? fromLift : toLift),
      y: point.y,
    }));
    const composition = compositions.get(link.fromNodeId);
    const group = composition?.marriages;
    const family =
      group && link.childIndiId !== undefined
        ? (group.familyOfChild.get(link.childIndiId) ?? 0)
        : 0;
    const descent: Link = {
      key: `descent|${link.id}`,
      kind: 'descent',
      points,
      tentative: composition?.starts[family]?.tentative ?? false,
    };
    links.push(descent);
    if (link.toNodeId === rootNode?.id && link.childIndiId === focusId) toFocus = descent;
    if (group && points.length === 4) {
      const list = ofGroup.get(link.fromNodeId);
      if (list) list.push({ link: descent, family });
      else ofGroup.set(link.fromNodeId, [{ link: descent, family }]);
    }
  }
  for (const [nodeId, descents] of ofGroup) {
    const node = nodeById.get(nodeId);
    const composition = compositions.get(nodeId);
    if (!node || !composition) continue;
    const spans = composition.starts.map((start, family) => {
      const ends = descents
        .filter((descent) => descent.family === family)
        .map((descent) => descent.link.points[3]?.x ?? 0);
      if (ends.length === 0) return undefined;
      return { start: node.x + start.x, min: Math.min(...ends), max: Math.max(...ends) };
    });
    const { levels, count } = busLevels(spans);
    const step = count > 1 ? Math.min(10, 24 / (count - 1)) * scale : 0;
    for (const { link, family } of descents) {
      const start = composition.starts[family];
      const [, corner, , end] = link.points;
      if (!start || !corner || !end) continue;
      const x = node.x + start.x;
      const across = corner.y + ((levels[family] ?? 0) - (count - 1) / 2) * step;
      link.points = [
        { x, y: start.from === 'line' ? node.y : node.y + half },
        { x, y: across },
        { x: end.x, y: across },
        end,
      ];
    }
  }

  // The lines to the brothers and sisters: from where the parents' line to
  // the focus person starts, down to the height where it turns, across and
  // down to each of them, as Topola draws the children of any couple. With
  // no parents on record (a family of children only, seen by somebody who
  // may not add the parents) the same turn runs over the row, from the focus
  // person to each sibling.
  if (focusBox && siblingBoxes.length > 0) {
    const focusX = focusBox.x + focusBox.width / 2;
    const [start, corner] = toFocus?.points ?? [];
    const over = corner?.y ?? focusBox.y - (SPACING.generation * scale) / 2;
    // The dashed lines to the third and later partners of the focus person
    // rise over the cards, 10 px more for each (see above); from the fifth
    // family on they would reach the line to the younger siblings, which
    // runs over the same cards, and cross it. They are pressed together to
    // stay under that line, as the lines of several families are (busLevels).
    const focusLeft = focusBox.x;
    if (rootNode && siblingBoxes.some((box) => box.x > focusLeft)) {
      const lifted = links.filter(
        (link) =>
          link.kind === 'remarriage' &&
          link.points.length === 4 &&
          link.key.startsWith(`remarriage|${rootNode.id}|`),
      );
      const room = Math.min(...lifted.map((link) => link.points[0]!.y - over)) - 4 * scale;
      const highest = Math.max(...lifted.map((link) => link.points[0]!.y - link.points[1]!.y));
      if (lifted.length > 0 && highest > room && room > 0) {
        for (const link of lifted) {
          const [from, up, across, to] = link.points as [Point, Point, Point, Point];
          const y = from.y - ((from.y - up.y) * room) / highest;
          link.points = [from, { x: up.x, y }, { x: across.x, y }, to];
        }
      }
    }
    for (const box of siblingBoxes) {
      const x = box.x + box.width / 2;
      const down = { x, y: box.y };
      if (toFocus && start && corner) {
        links.push({
          key: `descent|sibling|${box.personId}`,
          kind: 'descent',
          points: [start, corner, { x, y: over }, down],
          tentative: toFocus.tentative,
        });
      } else {
        links.push({
          key: `sibling|${box.personId}`,
          kind: 'sibling',
          points: [{ x: focusX, y: focusBox.y }, { x: focusX, y: over }, { x, y: over }, down],
          tentative: false,
        });
      }
    }
  }

  // Put the centre of the focus person's card at (0, 0).
  const dx = focusBox ? focusBox.x + focusBox.width / 2 : 0;
  const dy = focusBox ? focusBox.y + focusBox.height / 2 : 0;
  for (const box of boxes) {
    box.x -= dx;
    box.y -= dy;
  }
  for (const link of links) {
    link.points = link.points.map((p) => ({ x: p.x - dx, y: p.y - dy }));
  }
  const linkRects = links.flatMap((link) =>
    link.points.map((p) => ({ ...p, width: 0, height: 0 })),
  );

  return {
    engine: 'topola',
    boxes,
    links,
    bounds: rectOf([...boxes, ...linkRects]),
    problems,
  };
}

export const topolaEngine: TreeEngine = { id: 'topola', layout };
