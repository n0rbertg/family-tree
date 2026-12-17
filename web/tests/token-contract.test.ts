// The token contract (src/styles/contract.ts): the site's tokens.css
// defines exactly the custom properties of the contract, and none of its
// values goes under the site's minimums for an elderly reader (text of
// 18 px, targets of 56 px, a contrast of 7:1 for text).
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { SITE_FONTS } from '../src/styles/fonts';
import {
  CARD_TOKEN_RULES,
  DEFAULT_CARD_TOKENS,
  cardMetrics,
  cardTokens,
  type CardTokens,
} from '../src/lib/tree/card-metrics';
import {
  CONTRAST_PAIRS,
  LARGE_TEXT_TOKENS,
  TOKEN_GROUPS,
  TOKEN_NAMES,
  contrast,
} from '../src/styles/contract';

interface Block {
  selector: string;
  /** Custom properties in file order. */
  tokens: Map<string, string>;
  /** Declarations that are not custom properties. */
  other: string[];
}

/** The rules of a stylesheet that has no nested blocks. */
function blocks(css: string): Block[] {
  const plain = css.replace(/\/\*[^]*?\*\//g, '');
  return [...plain.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((match) => {
    const tokens = new Map<string, string>();
    const other: string[] = [];
    for (const declaration of (match[2] ?? '').split(';')) {
      const text = declaration.trim();
      if (text === '') continue;
      const colon = text.indexOf(':');
      const name = text.slice(0, colon).trim();
      const value = text
        .slice(colon + 1)
        .trim()
        .replace(/\s+/g, ' ');
      if (name.startsWith('--') && colon > 0) tokens.set(name, value);
      else other.push(text);
    }
    return { selector: (match[1] ?? '').trim().replace(/\s+/g, ' '), tokens, other };
  });
}

/** What is wrong with a stylesheet of tokens for the given root selector. */
function contractProblems(css: string, root: string): string[] {
  const problems: string[] = [];
  const large = `${root}[data-text-size='large']`;
  const found = blocks(css);
  if (css.replace(/\/\*[^]*?\*\//g, '').includes('@')) {
    problems.push('at-rules (@import, @media, @font-face …) do not belong in a file of tokens');
  }
  for (const block of found) {
    if (block.selector !== root && block.selector !== large) {
      problems.push(`selector "${block.selector}" (only ${root} and ${large} are allowed)`);
    }
    for (const declaration of block.other) problems.push(`not a token: "${declaration}"`);
    for (const [name, value] of block.tokens) {
      if (!TOKEN_NAMES.includes(name)) problems.push(`${name} is not in the contract`);
      if (/url\(|!important|expression\(/i.test(value)) problems.push(`${name}: "${value}"`);
    }
  }
  const base = found.filter((block) => block.selector === root);
  if (base.length !== 1) problems.push(`expected exactly one block ${root}, found ${base.length}`);
  for (const name of TOKEN_NAMES) {
    if (!base[0]?.tokens.has(name)) problems.push(`${name} is missing`);
  }
  const big = found.filter((block) => block.selector === large);
  if (big.length !== 1) problems.push(`expected exactly one block ${large}, found ${big.length}`);
  for (const name of LARGE_TEXT_TOKENS) {
    if (!big[0]?.tokens.has(name)) problems.push(`${name} is missing for text size A+`);
  }
  return problems;
}

function tokensOf(css: string, root: string, large = false): Map<string, string> {
  const all = blocks(css);
  const merged = new Map(all.find((block) => block.selector === root)?.tokens);
  if (large) {
    const big = all.find((block) => block.selector === `${root}[data-text-size='large']`);
    for (const [name, value] of big?.tokens ?? []) merged.set(name, value);
  }
  return merged;
}

/** "#rgb" or "#rrggbb" as numbers; null for every other way of writing a colour. */
function hex(value: string): [number, number, number] | null {
  const match = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(value);
  if (!match?.[1]) return null;
  const digits = match[1].length === 3 ? match[1].replace(/./g, '$&$&') : match[1];
  const number = parseInt(digits, 16);
  return [number >> 16, (number >> 8) & 0xff, number & 0xff];
}

/** The minimums, as far as they can be read from the values themselves. */
function limitProblems(tokens: Map<string, string>, what: string): string[] {
  const problems: string[] = [];
  const get = (name: string): string => tokens.get(name) ?? '';

  // 1rem is at least 18 px (with the browser's usual 16 px as 100 %).
  const root = /^([\d.]+)(%|px)$/.exec(get('--text-root'));
  const rootPx = root ? (root[2] === '%' ? (Number(root[1]) / 100) * 16 : Number(root[1])) : NaN;
  if (!(rootPx >= 18)) problems.push(`${what}: --text-root "${get('--text-root')}" is under 18 px`);
  // No size of text is under 1rem.
  for (const name of TOKEN_GROUPS.type) {
    if (!name.startsWith('--text-') || name === '--text-root') continue;
    const rem = /^([\d.]+)rem$/.exec(get(name));
    if (!rem || Number(rem[1]) < 1) {
      problems.push(`${what}: ${name} "${get(name)}" must be in rem and at least 1rem`);
    }
  }
  const leading = Number(get('--leading-body'));
  if (!(leading >= 1.4)) problems.push(`${what}: --leading-body "${get('--leading-body')}"`);
  // Targets: 56 px or more, whatever the text size.
  const target = get('--target');
  const fixed = /^(\d+)px$/.exec(target);
  const floored = /^max\((\d+)px,/.exec(target);
  if (!(Number(fixed?.[1] ?? floored?.[1] ?? 0) >= 56)) {
    problems.push(`${what}: --target "${target}" must be at least 56px, or max(56px, …)`);
  }
  // The cards of the tree: plain numbers inside the limits the layout keeps.
  for (const rule of Object.values(CARD_TOKEN_RULES)) {
    const value = get(rule.property);
    const number = value === '' ? NaN : Number(value);
    if (!(number >= rule.min && number <= rule.max)) {
      problems.push(
        `${what}: ${rule.property} "${value}" must be a number from ${rule.min} to ${rule.max}`,
      );
    }
  }
  // Contrast, where both colours are written as #hex. A pair written any
  // other way is not checked here; the browser tests measure the contrast of
  // the text on the page against what is really behind it
  // (e2e/support/measure.ts).
  for (const pair of CONTRAST_PAIRS) {
    const fg = hex(get(pair.fg));
    const bg = hex(get(pair.bg));
    if (!fg || !bg) continue;
    const ratio = Math.floor(contrast(fg, bg) * 100) / 100;
    if (ratio < pair.min) {
      problems.push(`${what}: ${pair.fg} on ${pair.bg} is ${ratio}:1, under ${pair.min}:1`);
    }
  }
  // A self-hosted font is named exactly as its stylesheet declares it.
  for (const name of ['--font-heading', '--font-body', '--font-tree']) {
    for (const quoted of get(name).matchAll(/'([^']+ Variable)'/g)) {
      if (!SITE_FONTS.some((font) => font.family === quoted[1])) {
        problems.push(`${what}: ${name} names "${quoted[1]}", which is not a font of the site`);
      }
    }
  }
  return problems;
}

describe('token contract', () => {
  const site = readFileSync(resolve('src/styles/tokens.css'), 'utf8');

  it('names every token once', () => {
    expect(new Set(TOKEN_NAMES).size).toBe(TOKEN_NAMES.length);
    for (const pair of CONTRAST_PAIRS) {
      expect(TOKEN_NAMES, pair.fg).toContain(pair.fg);
      expect(TOKEN_NAMES, pair.bg).toContain(pair.bg);
    }
  });

  it("the site's tokens.css defines exactly the contract, in its order", () => {
    expect(contractProblems(site, ':root')).toEqual([]);
    expect([...tokensOf(site, ':root').keys()]).toEqual(TOKEN_NAMES);
    expect(limitProblems(tokensOf(site, ':root'), 'A')).toEqual([]);
    expect(limitProblems(tokensOf(site, ':root', true), 'A+')).toEqual([]);
  });

  it('the numbers of the tree cards in tokens.css are the defaults of card-metrics.ts', () => {
    const tokens = tokensOf(site, ':root');
    const read = cardTokens((property) => tokens.get(property) ?? '');
    expect(read).toEqual(DEFAULT_CARD_TOKENS);
    // And so the cards have 18 px names, are 88 px high and hold a 72 px photo.
    const metrics = cardMetrics({ textScale: 1, viewportWidth: 1280, tokens: read });
    expect([metrics.fontPx, metrics.height, metrics.avatar]).toEqual([18, 88, 72]);
  });

  it('keeps the numbers of a card inside their limits whatever a stylesheet says', () => {
    const wild: Record<string, string> = {
      '--tree-font-size': '12',
      '--tree-avatar': '400',
      '--tree-avatar-radius': 'round',
      '--tree-card-padding': '',
    };
    const read = cardTokens((property) => wild[property] ?? '');
    expect(read.fontPx).toBe(18);
    expect(read.avatar).toBe(CARD_TOKEN_RULES.avatar.max);
    expect(read.avatarRadius).toBe(DEFAULT_CARD_TOKENS.avatarRadius);
    expect(read.padding).toBe(DEFAULT_CARD_TOKENS.padding);
    for (const viewportWidth of [360, 390, 1280]) {
      for (const textScale of [1, 1.25]) {
        const biggest = Object.fromEntries(
          Object.entries(CARD_TOKEN_RULES).map(([key, rule]) => [key, rule.max]),
        ) as unknown as CardTokens;
        const metrics = cardMetrics({ textScale, viewportWidth, tokens: biggest });
        expect(metrics.height).toBeGreaterThanOrEqual(72);
        expect(metrics.maxWidth).toBeGreaterThanOrEqual(150);
        expect(metrics.fontPx).toBeGreaterThanOrEqual(18);
      }
    }
  });

  it('reports a file of tokens that breaks the contract', () => {
    const root = ':root';
    expect(contractProblems(site, root)).toEqual([]);
    expect(contractProblems(site.replace('--color-bg:', '--color-page:'), root)).toEqual([
      '--color-page is not in the contract',
      '--color-bg is missing',
    ]);
    expect(contractProblems(`@import 'x.css';\n${site}`, root)[0]).toMatch(/^at-rules/);
    expect(contractProblems(`${site}\nbody { color: red }`, root)).toEqual([
      `selector "body" (only ${root} and ${root}[data-text-size='large'] are allowed)`,
      'not a token: "color: red"',
    ]);
    const small = tokensOf(site, root);
    small.set('--text-body', '0.9rem');
    small.set('--target', '48px');
    small.set('--color-text-soft', '#8a7a66');
    small.set('--tree-font-size', '16');
    expect(limitProblems(small, 'A')).toEqual([
      'A: --text-body "0.9rem" must be in rem and at least 1rem',
      'A: --target "48px" must be at least 56px, or max(56px, …)',
      'A: --tree-font-size "16" must be a number from 18 to 24',
      expect.stringMatching(/^A: --color-text-soft on --color-bg is [\d.]+:1, under 7:1$/),
      expect.stringMatching(/^A: --color-text-soft on --color-surface is/),
      expect.stringMatching(/^A: --color-text-soft on --color-surface-strong is/),
      expect.stringMatching(/^A: --color-text-soft on --color-field is/),
    ]);
  });
});
