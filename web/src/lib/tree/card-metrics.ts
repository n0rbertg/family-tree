// The geometry of the cards: how big a card is for the text it has to hold,
// at the normal text size and at A+. The view and the layout engine both get
// their sizes from here, so a card is never narrower than its (measured)
// name, and never smaller than 150 x 72 px.

import type { Lang } from '../i18n';
import type { Size } from './engine';
import type { Person } from './model';
import { nameLines, yearsText } from './names';

/** Text on cards at text scale 1 (text everywhere is at least 18 px, for older eyes). */
export const BASE_FONT_PX = 18;
/** Zooming out ("Fit") never takes names below this size on the screen. */
export const MIN_NAME_PX = 16;
export const MIN_CARD_WIDTH = 150;
export const MIN_CARD_HEIGHT = 72;
export const NAME_WEIGHT = 600;
/** Years: a step above regular, because the serif of the names is fine-drawn. */
export const TEXT_WEIGHT = 500;

/**
 * The numbers of a card that the design decides: the "tree: geometry" tokens
 * of src/styles/tokens.css, in px at text scale 1. The layout engine needs
 * the size of every card before anything is drawn, so they are numbers here
 * and not only CSS. The tree view reads them from the page (`cardTokens`).
 */
export interface CardTokens {
  /** Size of the names and years at text scale 1. */
  fontPx: number;
  /** Line height as a multiple of the font size. */
  lineHeight: number;
  nameWeight: number;
  textWeight: number;
  padding: number;
  /** Between the photo and the text. */
  gap: number;
  cornerRadius: number;
  /** The widest a card gets on a wide screen. */
  maxWidth: number;
  /** Side of the photo on a wide screen (grows with the text) and on a narrow one (fixed). */
  avatar: number;
  avatarNarrow: number;
  /** Corner of the photo as a share of its side: 0 square, 0.5 round. */
  avatarRadius: number;
}

/**
 * The design's numbers at text size A: the same as in src/styles/tokens.css
 * (a test compares them). Cards are
 * 88 px high: three lines of 24 px beside a 72 px photo, 8 px of mount.
 */
export const DEFAULT_CARD_TOKENS: CardTokens = {
  fontPx: BASE_FONT_PX,
  lineHeight: 1.35,
  nameWeight: NAME_WEIGHT,
  textWeight: TEXT_WEIGHT,
  padding: 8,
  gap: 8,
  cornerRadius: 10,
  maxWidth: 320,
  avatar: 72,
  avatarNarrow: 47,
  avatarRadius: 0.08,
};

/**
 * The custom property of each number, and the range it is kept in whatever a
 * stylesheet says: names are never under 18 px, a photo never under 40 px,
 * and nothing is so large that two cards no longer fit a phone.
 */
export const CARD_TOKEN_RULES: Record<
  keyof CardTokens,
  { property: string; min: number; max: number }
> = {
  fontPx: { property: '--tree-font-size', min: BASE_FONT_PX, max: 24 },
  lineHeight: { property: '--tree-line-height', min: 1.1, max: 1.6 },
  nameWeight: { property: '--tree-name-weight', min: 100, max: 900 },
  textWeight: { property: '--tree-text-weight', min: 100, max: 900 },
  padding: { property: '--tree-card-padding', min: 4, max: 20 },
  gap: { property: '--tree-card-gap', min: 4, max: 20 },
  cornerRadius: { property: '--tree-card-radius', min: 0, max: 36 },
  maxWidth: { property: '--tree-card-max-width', min: 240, max: 480 },
  avatar: { property: '--tree-avatar', min: 40, max: 96 },
  avatarNarrow: { property: '--tree-avatar-narrow', min: 40, max: 64 },
  avatarRadius: { property: '--tree-avatar-radius', min: 0, max: 0.5 },
};

/**
 * The card numbers as a stylesheet gives them. `read` returns the value of a
 * custom property (`getComputedStyle(element).getPropertyValue`); a property
 * that is missing or not a number gives the default, one outside its range
 * the nearest allowed value.
 */
export function cardTokens(read: (property: string) => string): CardTokens {
  const tokens = { ...DEFAULT_CARD_TOKENS };
  for (const key of Object.keys(CARD_TOKEN_RULES) as (keyof CardTokens)[]) {
    const { property, min, max } = CARD_TOKEN_RULES[key];
    const text = read(property).trim();
    const value = text === '' ? NaN : Number(text);
    if (Number.isFinite(value)) tokens[key] = Math.min(max, Math.max(min, value));
  }
  return tokens;
}

/** Width in px of a text on one line, in the font of the cards. */
export type MeasureText = (text: string, weight: number, fontPx: number) => number;

export interface CardMetrics {
  textScale: number;
  fontPx: number;
  lineHeight: number;
  nameWeight: number;
  textWeight: number;
  padding: number;
  /** Side of the square photo or initials. */
  avatar: number;
  /** Corner of the photo as a share of its side: 0 square, 0.5 round. */
  avatarRadius: number;
  /** Between the avatar and the text. */
  gap: number;
  /**
   * Whether the photo stands above the name instead of beside it: on a
   * narrow screen with large text, where the name would otherwise have room
   * for a handful of letters.
   */
  stacked: boolean;
  minWidth: number;
  maxWidth: number;
  /** The height of every card: room for two lines of name and one of years. */
  height: number;
  cornerRadius: number;
}

export interface CardMetricsInput {
  /** 1 for the normal text size, 1.25 for A+. */
  textScale: number;
  /** Width of the area the tree is shown in, in CSS px. */
  viewportWidth: number;
  /** The design's numbers; today's look when left out. */
  tokens?: CardTokens | undefined;
}

const round = (n: number): number => Math.round(n * 100) / 100;

/** A name beside the photo needs room for about nine letters: six times the font size. */
const MIN_NAME_ROOM_EM = 6;

export function cardMetrics({
  textScale,
  viewportWidth,
  tokens = DEFAULT_CARD_TOKENS,
}: CardMetricsInput): CardMetrics {
  const narrow = viewportWidth < 600;
  const fontPx = round(tokens.fontPx * textScale);
  const lineHeight = Math.round(fontPx * tokens.lineHeight);
  const padding = Math.round(tokens.padding * textScale);
  const gap = Math.round(tokens.gap * textScale);
  // On a phone two cards (a couple) fit side by side at full size, at every
  // text size: half the width, less the gap between them and a small margin.
  // (The photo does not grow with the text there: the room is the name's.)
  const coupleFit = Math.floor((viewportWidth - 16 * textScale - 16) / 2);
  const maxWidth = Math.max(
    MIN_CARD_WIDTH,
    narrow ? coupleFit : Math.round(tokens.maxWidth * textScale),
  );
  const avatar = narrow ? tokens.avatarNarrow : Math.round(tokens.avatar * textScale);
  const stacked = narrow && maxWidth - (2 * padding + avatar + gap) < MIN_NAME_ROOM_EM * fontPx;
  return {
    textScale,
    fontPx,
    lineHeight,
    nameWeight: tokens.nameWeight,
    textWeight: tokens.textWeight,
    padding,
    avatar,
    avatarRadius: tokens.avatarRadius,
    gap,
    stacked,
    minWidth: MIN_CARD_WIDTH,
    maxWidth,
    height: stacked
      ? 2 * padding + avatar + gap + 3 * lineHeight
      : Math.max(MIN_CARD_HEIGHT, 2 * padding + 3 * lineHeight),
    cornerRadius: Math.round(tokens.cornerRadius * textScale),
  };
}

export interface BadgeMetrics {
  fontPx: number;
  height: number;
  /** How far the mark sticks out above the card. */
  overhang: number;
}

/**
 * The mark of somebody who is in the tree more than once. It sits on the top
 * edge of the card, almost all of it above the card, so that it never covers
 * the name.
 */
export function badgeMetrics(metrics: CardMetrics): BadgeMetrics {
  const fontPx = Math.max(MIN_NAME_PX, Math.round(metrics.fontPx * 0.85));
  const height = fontPx + 10;
  return { fontPx, height, overhang: height - 6 };
}

/** Shortens a text to the width, ending in an ellipsis; unchanged if it fits. */
export function truncate(
  text: string,
  maxWidth: number,
  measure: (text: string) => number,
): string {
  if (measure(text) <= maxWidth) return text;
  const chars = Array.from(text);
  let low = 0;
  let high = chars.length;
  while (low < high) {
    const mid = Math.ceil((low + high) / 2);
    const candidate = `${chars.slice(0, mid).join('').trimEnd()}…`;
    if (measure(candidate) <= maxWidth) low = mid;
    else high = mid - 1;
  }
  return `${chars.slice(0, low).join('').trimEnd()}…`;
}

/**
 * Shortens one line of a name to the width. Whole words go first, from the
 * end, so "Zsuzsanna Sarolta" becomes "Zsuzsanna" and not "Zsuzsan…"; the
 * ellipsis is added where there is room for it. Only a first word that is
 * too long by itself is cut inside the word. (The full name is the tooltip
 * and the accessible name of the card.)
 */
export function shortenName(
  text: string,
  maxWidth: number,
  measure: (text: string) => number,
): string {
  if (measure(text) <= maxWidth) return text;
  const words = text.split(' ').filter((word) => word !== '');
  for (let count = words.length - 1; count >= 1; count--) {
    const kept = words.slice(0, count).join(' ');
    if (measure(`${kept}…`) <= maxWidth) return `${kept}…`;
    if (measure(kept) <= maxWidth) return kept;
  }
  return truncate(words[0] ?? text, maxWidth, measure);
}

export interface PersonCardFit extends Size {
  /** The name lines as drawn (shortened if they had to be, see `shortenName`). */
  lines: string[];
  years: string;
  /** Font size of the years: smaller than the names only where they would not fit. */
  yearsFontPx: number;
  /** Whether a line had to be shortened. */
  truncated: boolean;
}

export function fitPersonCard(
  person: Person,
  lang: Lang,
  fallbackName: string,
  metrics: CardMetrics,
  measure: MeasureText,
): PersonCardFit {
  const { fontPx, padding, avatar, gap } = metrics;
  // Beside the photo, or below it with the whole width of the card.
  const fixed = metrics.stacked ? 2 * padding : padding + avatar + gap + padding;
  const room = metrics.maxWidth - fixed;
  const name = (text: string): number => measure(text, metrics.nameWeight, fontPx);
  const full = nameLines(person, lang);
  const wanted = full.length > 0 ? full : [fallbackName];
  const lines = wanted.map((line) => shortenName(line, room, name));
  // Years are never shortened. Where they are wider than the room (a narrow
  // phone with a wide font) they are set smaller, down to the 16 px floor.
  const years = yearsText(person);
  let yearsFontPx = fontPx;
  let yearsWidth = years === '' ? 0 : measure(years, metrics.textWeight, fontPx);
  if (yearsWidth > room) {
    const floor = (fontPx * MIN_NAME_PX) / BASE_FONT_PX;
    yearsFontPx = Math.max(floor, Math.floor(((fontPx * room) / yearsWidth) * 10) / 10);
    yearsWidth = measure(years, metrics.textWeight, yearsFontPx);
  }
  const textWidth = Math.min(room, Math.max(...lines.map(name), yearsWidth));
  return {
    // One spare pixel: measured widths are fractions, drawn text is not.
    width: Math.min(metrics.maxWidth, Math.max(metrics.minWidth, Math.ceil(fixed + textWidth + 1))),
    height: metrics.height,
    lines,
    years,
    yearsFontPx,
    truncated: lines.some((line, i) => line !== wanted[i]),
  };
}

export interface LabelCardFit extends Size {
  /** The label on one line, or broken into two where one is too wide. */
  lines: string[];
  /** Smaller than the names only where a word would not fit the widest card. */
  fontPx: number;
}

/** A card that holds a centred label only: the dashed "+ add" cards. */
export function fitLabelCard(
  label: string,
  metrics: CardMetrics,
  measure: MeasureText,
): LabelCardFit {
  const { padding } = metrics;
  const width = (text: string): number => measure(text, metrics.nameWeight, metrics.fontPx);
  // One spare pixel, as for the cards of people.
  const room = metrics.maxWidth - 2 * padding - 1;
  let lines = [label];
  if (width(label) > room) {
    // Break at the space that leaves the two halves closest in width.
    const words = label.split(' ');
    let best: string[] | undefined;
    let bestWidth = Infinity;
    for (let i = 1; i < words.length; i++) {
      const candidate = [words.slice(0, i).join(' '), words.slice(i).join(' ')];
      const widest = Math.max(...candidate.map(width));
      if (widest < bestWidth) {
        best = candidate;
        bestWidth = widest;
      }
    }
    if (best) lines = best;
  }
  // A label is never shortened. Where a word is wider than the widest card
  // (a small phone with large text) it is set smaller, down to the 16 px
  // floor; beyond that the card is wider than the others.
  let fontPx = metrics.fontPx;
  let textWidth = Math.max(...lines.map(width));
  if (textWidth > room) {
    const floor = (metrics.fontPx * MIN_NAME_PX) / BASE_FONT_PX;
    fontPx = Math.max(floor, Math.floor(((metrics.fontPx * room) / textWidth) * 10) / 10);
    textWidth = Math.max(...lines.map((line) => measure(line, metrics.nameWeight, fontPx)));
  }
  return {
    width: Math.max(metrics.minWidth, Math.ceil(textWidth + 2 * padding + 1)),
    height: metrics.height,
    lines,
    fontPx,
  };
}

/** The small dashed card of a partner nobody has recorded. */
export function unknownCardSize(metrics: CardMetrics): Size {
  return { width: Math.round(72 * metrics.textScale), height: metrics.height };
}

/**
 * Measures with a 2D canvas, which needs no layout and is allowed by the
 * Content-Security-Policy. `fontFamily` is the computed font family of the
 * cards. Widths are remembered; make a new measurer when a font has loaded.
 */
export function createCanvasMeasurer(fontFamily: string): MeasureText {
  const context = document.createElement('canvas').getContext('2d');
  const cache = new Map<string, number>();
  return (text, weight, fontPx) => {
    if (text === '') return 0;
    const key = `${weight}|${fontPx}|${text}`;
    let width = cache.get(key);
    if (width === undefined) {
      if (context) {
        context.font = `${weight} ${fontPx}px ${fontFamily}`;
        width = context.measureText(text).width;
      } else {
        width = Array.from(text).length * fontPx * 0.62;
      }
      cache.set(key, width);
    }
    return width;
  };
}

/** A measurer without a browser, for unit tests: every character 0.6 em. */
export const fixedMeasurer: MeasureText = (text, weight, fontPx) =>
  Array.from(text).length * fontPx * (weight >= 600 ? 0.63 : 0.6);
