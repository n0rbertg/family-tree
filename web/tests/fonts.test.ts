// The fonts of the site (src/styles/fonts.ts, src/styles/fonts/*.css),
// checked against the font files themselves: the
// character maps are read out of the WOFF2 files that npm installed, not
// taken from a description of the font.
//
// The browser half of this (that no letter is drawn with a fallback font)
// is e2e/fonts.spec.ts.
import { readdirSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { SITE_FONTS } from '../src/styles/fonts';
import { inUnicodeRange, woff2CodePoints } from './woff2';

/** Every accented letter of Hungarian, both cases. */
const HUNGARIAN = 'áéíóöőúüűÁÉÍÓÖŐÚÜŰ';
/** What else the screens are written with: the dagger of the dead, dashes, digits, the letters old eyes mix up. */
const ALSO = '†–—…„”0123456789lI1O';

/**
 * What each font costs a visitor who needs both halves, in bytes of WOFF2
 * (weight axis only, upright). A changed number means the package changed.
 */
const BYTES: Record<string, { latin: number; latinExt: number }> = {
  'Literata Variable': { latin: 52496, latinExt: 42656 },
  'Source Sans 3 Variable': { latin: 28872, latinExt: 60088 },
};

interface Face {
  family: string;
  weight: string;
  file: string;
  range: string;
  bytes: number;
  codePoints: Set<number>;
}

function faces(stylesheet: string): Face[] {
  const css = readFileSync(resolve('src/styles/fonts', stylesheet), 'utf8');
  return [...css.matchAll(/@font-face\s*\{([^}]*)\}/g)].map((match) => {
    const body = match[1] ?? '';
    const value = (property: string): string => {
      const found = new RegExp(`${property}:\\s*([^;]+);`).exec(body);
      if (!found?.[1]) throw new Error(`${stylesheet}: an @font-face without ${property}`);
      return found[1].trim();
    };
    const url = /url\('([^']+)'\)/.exec(value('src'))?.[1] ?? '';
    const data = readFileSync(resolve('node_modules', url));
    return {
      family: value('font-family').replace(/^'|'$/g, ''),
      weight: value('font-weight'),
      file: url,
      range: value('unicode-range'),
      bytes: data.length,
      codePoints: woff2CodePoints(data),
    };
  });
}

describe('fonts of the site', () => {
  const packageJson = JSON.parse(readFileSync(resolve('package.json'), 'utf8')) as {
    dependencies: Record<string, string>;
  };

  it('are one for headings and names and one for text, each with a stylesheet and a pinned package', () => {
    expect(SITE_FONTS.filter((font) => font.role === 'heading')).toHaveLength(1);
    expect(SITE_FONTS.filter((font) => font.role === 'body')).toHaveLength(1);
    // And no other font package is installed: the candidates of the gate are gone.
    const fontPackages = Object.keys(packageJson.dependencies).filter((name) =>
      name.startsWith('@fontsource'),
    );
    expect(fontPackages.sort()).toEqual(SITE_FONTS.map((font) => font.package).sort());
    expect(readdirSync(resolve('src/styles/fonts')).sort()).toEqual(
      ['fallbacks.css', ...SITE_FONTS.map((font) => font.file)].sort(),
    );
    for (const font of SITE_FONTS) {
      expect(packageJson.dependencies[font.package], font.package).toMatch(/^\d+\.\d+\.\d+$/);
      const licence = readFileSync(resolve('node_modules', font.package, 'LICENSE'), 'utf8');
      expect(licence, font.package).toContain('SIL Open Font License, Version 1.1');
    }
  });

  for (const font of SITE_FONTS) {
    it(`${font.family} has every Hungarian letter, in a file the browser will pick`, () => {
      const declared = faces(font.file);
      // Two files: latin and latin-ext, the weight axis, upright.
      expect(declared.map((face) => face.file)).toEqual([
        expect.stringMatching(new RegExp(`^${font.package}/files/.*-latin-wght-normal\\.woff2$`)),
        expect.stringMatching(
          new RegExp(`^${font.package}/files/.*-latin-ext-wght-normal\\.woff2$`),
        ),
      ]);
      for (const face of declared) {
        expect(face.family).toBe(font.family);
        expect(face.weight).toBe(font.weights.join(' '));
      }
      const [latin, latinExt] = declared;
      expect({ latin: latin?.bytes, latinExt: latinExt?.bytes }).toEqual(BYTES[font.family]);

      const missing: string[] = [];
      for (const letter of Array.from(HUNGARIAN + ALSO)) {
        const code = letter.codePointAt(0) ?? 0;
        // The browser downloads a file for a letter only if the letter is
        // in that file's unicode-range, so the glyph must be in such a file.
        const served = declared.some(
          (face) => inUnicodeRange(face.range, code) && face.codePoints.has(code),
        );
        if (!served) missing.push(letter);
      }
      expect(missing, `${font.family}: letters without a glyph`).toEqual([]);

      // ő Ő ű Ű are in the second file only: without latin-ext they would
      // come from a fallback font in the middle of a word.
      for (const letter of Array.from('őŐűŰ')) {
        const code = letter.codePointAt(0) ?? 0;
        expect(latinExt?.codePoints.has(code), `${letter} in latin-ext`).toBe(true);
        expect(inUnicodeRange(latin?.range ?? '', code), `${letter} outside latin`).toBe(false);
      }
    });
  }

  it('finds a missing letter when there is one (the check itself works)', () => {
    const [latin] = faces('literata.css');
    expect(latin?.codePoints.has('á'.codePointAt(0) ?? 0)).toBe(true);
    expect(latin?.codePoints.has('ő'.codePointAt(0) ?? 0)).toBe(false);
    expect(latin?.codePoints.has('→'.codePointAt(0) ?? 0)).toBe(false);
  });
});

describe('stand-ins while a font loads', () => {
  const css = readFileSync(resolve('src/styles/fonts/fallbacks.css'), 'utf8').replace(
    /\/\*[^]*?\*\//g,
    '',
  );
  const declared = [...css.matchAll(/@font-face\s*\{([^}]*)\}/g)].map((match) => match[1] ?? '');
  const tokens = readFileSync(resolve('src/styles/tokens.css'), 'utf8');

  for (const font of SITE_FONTS) {
    it(`${font.fallback}: a local font with the metrics of ${font.family}, right after it in every token`, () => {
      const own = declared.filter((body) => body.includes(`font-family: '${font.fallback}'`));
      // A face for the regular and one for the bold of the system font.
      expect(own).toHaveLength(2);
      for (const body of own) {
        // Nothing is downloaded: only fonts the device has.
        expect(body).not.toMatch(/url\(/);
        expect(body).toMatch(/src:\s*local\(/);
        for (const descriptor of ['size-adjust', 'ascent-override', 'descent-override']) {
          expect(body, descriptor).toMatch(new RegExp(`${descriptor}: [\\d.]+%;`));
        }
      }
      for (const line of tokens.split('--').filter((text) => text.includes(`'${font.family}'`))) {
        expect(line.replace(/\s+/g, ' ')).toContain(`'${font.family}', '${font.fallback}'`);
      }
    });
  }
});
