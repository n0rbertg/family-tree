// The token contract in a form that tests and tools can read: the names
// the site's stylesheet of tokens (src/styles/tokens.css) must define, and
// the pairs of colours whose contrast is fixed (tests/token-contract.test.ts).
//
// Nothing of the application imports this file; it is not in the bundle.

/** The custom properties, in the order and the groups of src/styles/tokens.css. */
export const TOKEN_GROUPS = {
  colours: [
    '--color-bg',
    '--color-surface',
    '--color-surface-strong',
    '--color-field',
    '--color-text',
    '--color-text-soft',
    '--color-border',
    '--color-border-strong',
    '--color-border-quiet',
    '--color-action',
    '--color-on-action',
    '--color-danger',
    '--color-focus',
    '--color-bar-bg',
    '--color-bar-text',
    '--color-bar-border',
    '--color-toggle-on-bg',
    '--color-toggle-on-text',
    '--color-control-bg',
    '--color-control-text',
    '--color-control-border',
    '--color-control-off-text',
    '--color-control-off-border',
    '--color-avatar-bg',
    '--color-avatar-text',
    '--color-scrim',
  ],
  fonts: [
    '--font-heading',
    '--font-body',
    '--font-tree',
    '--font-weight-body',
    '--font-weight-strong',
    '--font-weight-heading',
  ],
  type: [
    '--text-root',
    '--text-body',
    '--text-control',
    '--text-bar',
    '--text-lead',
    '--text-subheading',
    '--text-heading',
    '--text-title',
    '--leading-body',
    '--leading-tight',
  ],
  spacing: ['--space-1', '--space-2', '--space-3', '--space-4', '--space-5', '--space-6'],
  sizes: [
    '--target',
    '--panel-width',
    '--page-width',
    '--pad-panel',
    '--pad-card',
    '--avatar-chip',
    '--avatar-peek',
    '--avatar-panel',
    '--avatar-page',
  ],
  shapes: [
    '--radius-control',
    '--radius-chip',
    '--radius-field',
    '--radius-panel',
    '--radius-avatar',
    '--border-width',
    '--border-width-rule',
    '--shadow-bar',
    '--shadow-panel',
    '--shadow-raised',
    '--focus-ring-width',
    '--focus-ring-offset',
  ],
  treePaint: [
    '--tree-bg',
    '--tree-card-bg',
    '--tree-card-border',
    '--tree-card-border-width',
    '--tree-focus-bg',
    '--tree-focus-border',
    '--tree-focus-border-width',
    '--tree-hover-border',
    '--tree-keyboard-border',
    '--tree-name',
    '--tree-years',
    '--tree-line',
    '--tree-line-soft',
    '--tree-line-width',
    '--tree-ghost-bg',
    '--tree-ghost-border',
    '--tree-ghost-text',
    '--tree-avatar-bg',
    '--tree-avatar-text',
    '--tree-badge-bg',
    '--tree-badge-text',
  ],
  treeGeometry: [
    '--tree-font-size',
    '--tree-line-height',
    '--tree-name-weight',
    '--tree-text-weight',
    '--tree-card-padding',
    '--tree-card-gap',
    '--tree-card-radius',
    '--tree-card-max-width',
    '--tree-avatar',
    '--tree-avatar-narrow',
    '--tree-avatar-radius',
  ],
} as const satisfies Record<string, readonly string[]>;

export type TokenGroup = keyof typeof TOKEN_GROUPS;

/** Every token name, in file order. */
export const TOKEN_NAMES: readonly string[] = Object.values(TOKEN_GROUPS).flat();

/** What the block for text size A+ ([data-text-size='large']) must set; it may set any other token too. */
export const LARGE_TEXT_TOKENS: readonly string[] = ['--text-root'];

export interface ContrastPair {
  /** The token of the text, or of the line for the 3:1 pairs. */
  fg: string;
  /** The token it stands on. */
  bg: string;
  /** 7 for text (WCAG's enhanced level, for older eyes), 3 for frames, lines and the focus ring. */
  min: 7 | 3;
}

const text = (fg: string, ...on: string[]): ContrastPair[] =>
  on.map((bg) => ({ fg, bg, min: 7 as const }));
const line = (fg: string, ...on: string[]): ContrastPair[] =>
  on.map((bg) => ({ fg, bg, min: 3 as const }));

/**
 * The contrast every set of tokens has to reach. Text: 7:1 (WCAG's
 * enhanced level, for readers with weak eyes). Things that are not text but have to be seen to use the page
 * (frames of buttons and fields, the focus ring, the lines of the tree):
 * 3:1; the frame of a switched-off button too, because its dotted shape is
 * what says "not now". Not listed, on purpose: hair lines (--color-border),
 * the frame of an ordinary card in the tree, and the text of a button that
 * is switched off.
 */
export const CONTRAST_PAIRS: readonly ContrastPair[] = [
  ...text(
    '--color-text',
    '--color-bg',
    '--color-surface',
    '--color-surface-strong',
    '--color-field',
  ),
  ...text(
    '--color-text-soft',
    '--color-bg',
    '--color-surface',
    '--color-surface-strong',
    '--color-field',
  ),
  ...text('--color-on-action', '--color-action'),
  ...text('--color-danger', '--color-surface', '--color-bg'),
  ...text('--color-bar-text', '--color-bar-bg'),
  ...text('--color-toggle-on-text', '--color-toggle-on-bg'),
  ...text('--color-control-text', '--color-control-bg'),
  // A switched-off button has no fill: its words lie on the page, the bar or the white of a button.
  ...text('--color-control-off-text', '--color-bg', '--color-surface', '--color-control-bg'),
  ...text('--color-avatar-text', '--color-avatar-bg'),
  ...text('--tree-name', '--tree-card-bg', '--tree-focus-bg'),
  ...text('--tree-years', '--tree-card-bg', '--tree-focus-bg'),
  ...text('--tree-ghost-text', '--tree-ghost-bg', '--tree-card-bg'),
  ...text('--tree-avatar-text', '--tree-avatar-bg'),
  ...text('--tree-badge-text', '--tree-badge-bg'),
  ...line('--color-border-strong', '--color-bg', '--color-surface', '--color-field'),
  ...line('--color-border-quiet', '--color-bg', '--color-surface', '--color-field'),
  ...line('--color-control-border', '--color-bg', '--color-bar-bg'),
  ...line('--color-control-off-border', '--color-control-bg', '--color-bg'),
  ...line('--color-action', '--color-bg', '--color-surface'),
  ...line('--color-focus', '--color-bg', '--color-surface', '--color-bar-bg'),
  ...line('--tree-line', '--tree-bg'),
  ...line('--tree-line-soft', '--tree-bg'),
  ...line('--tree-focus-border', '--tree-bg', '--tree-focus-bg'),
  ...line('--tree-ghost-border', '--tree-bg', '--tree-ghost-bg'),
  ...line('--tree-keyboard-border', '--tree-bg', '--tree-card-bg'),
];

/** Relative luminance of an sRGB colour (WCAG 2.x), channels 0–255. */
export function luminance(r: number, g: number, b: number): number {
  const channel = (value: number): number => {
    const c = value / 255;
    return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b);
}

/** Contrast ratio of two opaque sRGB colours (WCAG 2.x): 1 to 21. */
export function contrast(
  a: readonly [number, number, number],
  b: readonly [number, number, number],
): number {
  const la = luminance(...a);
  const lb = luminance(...b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}
