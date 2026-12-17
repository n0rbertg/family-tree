// The two fonts of the site: Literata for headings and for the names of people, Source Sans 3 for
// everything else that is read. Both are installed from npm (exact
// versions in package.json), self-hosted, and declared in
// src/styles/fonts/<file>.css, which app.css imports; only the latin and
// latin-ext files are declared, the two Hungarian needs.
//
// Each has a stand-in made of a font the device already has (fallbacks.css):
// the same width and the same line height, so that nothing moves when the
// real font arrives (font-display: swap).
//
// Nothing of the application imports this file; it is for tests
// (tests/fonts.test.ts, tests/token-contract.test.ts, e2e/fonts.spec.ts).
export interface SiteFont {
  /** The font-family name to write in a token. */
  family: string;
  role: 'heading' | 'body';
  /** The stylesheet under src/styles/fonts/ and the npm package behind it. */
  file: string;
  package: string;
  /** Lightest and heaviest weight of the variable font. */
  weights: readonly [number, number];
  /** The local face of fallbacks.css that stands in for it, and the weights the site sets it in. */
  fallback: string;
  used: readonly number[];
}

export const SITE_FONTS: readonly SiteFont[] = [
  {
    family: 'Literata Variable',
    role: 'heading',
    file: 'literata.css',
    package: '@fontsource-variable/literata',
    weights: [200, 900],
    fallback: 'Literata Fallback',
    used: [500, 600],
  },
  {
    family: 'Source Sans 3 Variable',
    role: 'body',
    file: 'source-sans-3.css',
    package: '@fontsource-variable/source-sans-3',
    weights: [200, 900],
    fallback: 'Source Sans 3 Fallback',
    used: [450, 600],
  },
];

/** The text of the browser test: it must not be drawn with a fallback font. */
export const HUNGARIAN_SAMPLE = 'Őszi űrhajó';

/** What the stand-ins are measured with: the words and names the site is made of. */
export const METRIC_SAMPLE =
  'Kovács Zoltán Hegedűs Ágnes Szentgyörgyvölgyi-Nagy Bendegúz Maximilián Csizmadia Erzsébet 1912–†1987 Kezdőlap Keresés Előző Szerkesztés Fénykép hozzáadása Rokon hozzáadása Visszavonás Mégse Mentés';
