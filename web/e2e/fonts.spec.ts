// The fonts of the site in a real browser, on the real page (whose
// stylesheet declares them): every letter of "Őszi űrhajó" must be drawn
// with the self-hosted font, in both weights; a single letter from a
// fallback font fails. The browser itself says which font drew which glyphs
// (DevTools protocol, CSS.getPlatformFontsForNode), so this does not depend
// on comparing widths.
//
// Second, the stand-ins of src/styles/fonts/fallbacks.css: set in the
// weights the site uses, a Hungarian sample must be as wide (within 1.5 %)
// and have the same ascent, descent and line height (within 1 px at 100 px,
// measured at 1000 px) as in the web font, so that nothing moves when the
// font arrives.
//
//   $E2E_OUT/fonts/fonts.json       what drew the sample, per font and weight
//   $E2E_OUT/fonts/fallbacks.json   the stand-ins measured, and the numbers they need
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { CDPSession, Page } from '@playwright/test';
import { HUNGARIAN_SAMPLE, METRIC_SAMPLE, SITE_FONTS } from '../src/styles/fonts';
import { OUT, expect, test } from './support/app';

interface PlatformFont {
  familyName: string;
  isCustomFont: boolean;
  glyphCount: number;
}

async function platformFonts(
  page: Page,
  session: CDPSession,
  selector: string,
): Promise<PlatformFont[]> {
  const { root } = (await session.send('DOM.getDocument')) as { root: { nodeId: number } };
  const { nodeId } = (await session.send('DOM.querySelector', {
    nodeId: root.nodeId,
    selector,
  })) as { nodeId: number };
  expect(nodeId, selector).toBeGreaterThan(0);
  const { fonts } = (await session.send('CSS.getPlatformFontsForNode', { nodeId })) as {
    fonts: PlatformFont[];
  };
  return fonts.map(({ familyName, isCustomFont, glyphCount }) => ({
    familyName,
    isCustomFont,
    glyphCount,
  }));
}

/** The page of the site, before anybody signs in: it loads the site's stylesheet. */
async function openSite(page: Page): Promise<void> {
  await page.goto('/');
  await expect(page.locator('#app')).not.toBeEmpty();
}

test('the fonts of the site draw Hungarian text without a fallback font', async ({
  page,
}, testInfo) => {
  await openSite(page);
  // The sample in each font and weight. The fallback is a typewriter face on
  // purpose: a missing letter shows. Styles are set through the CSSOM, which
  // the Content-Security-Policy allows (a style attribute it would not).
  await page.evaluate(
    ({ fonts, sample }) => {
      for (const font of fonts) {
        for (const weight of [400, 600]) {
          const line = document.createElement('p');
          line.dataset.fontSample = font.family;
          line.dataset.weight = String(weight);
          line.textContent = sample;
          line.style.fontFamily = `'${font.family}', monospace`;
          line.style.fontWeight = String(weight);
          document.body.append(line);
        }
      }
    },
    { fonts: SITE_FONTS, sample: HUNGARIAN_SAMPLE },
  );
  await page.waitForFunction(() => document.fonts.status === 'loaded');
  await page.evaluate(() => document.fonts.ready.then(() => undefined));

  const session = await page.context().newCDPSession(page);
  await session.send('DOM.enable');
  await session.send('CSS.enable');
  const glyphs = Array.from(HUNGARIAN_SAMPLE).length;
  const results = [];
  for (const font of SITE_FONTS) {
    for (const weight of [400, 600]) {
      const selector = `[data-font-sample="${font.family}"][data-weight="${weight}"]`;
      await expect(page.locator(selector)).toHaveText(HUNGARIAN_SAMPLE);
      const drawnBy = await platformFonts(page, session, selector);
      results.push({ family: font.family, weight, drawnBy });
      const what = `${font.family} ${weight}: ${JSON.stringify(drawnBy)}`;
      expect.soft(drawnBy.length, what).toBe(1);
      expect
        .soft(
          drawnBy.every((used) => used.isCustomFont),
          what,
        )
        .toBe(true);
      expect
        .soft(
          drawnBy.reduce((sum, used) => sum + used.glyphCount, 0),
          what,
        )
        .toBe(glyphs);
    }
  }

  // The control: the same check must catch a fallback. An arrow is in none
  // of the font files, so the browser takes it from a system font.
  const first = SITE_FONTS[0]?.family ?? '';
  await page.evaluate(
    ({ family, text }) => {
      const control = document.createElement('p');
      control.id = 'font-control';
      control.textContent = text;
      control.style.fontFamily = `'${family}', monospace`;
      document.body.append(control);
    },
    { family: first, text: `${HUNGARIAN_SAMPLE} →` },
  );
  const control = await platformFonts(page, session, '#font-control');
  expect(
    control.some((used) => !used.isCustomFont),
    JSON.stringify(control),
  ).toBe(true);

  if (testInfo.project.name === 'desktop') {
    const folder = join(OUT, 'fonts');
    mkdirSync(folder, { recursive: true });
    writeFileSync(
      join(folder, 'fonts.json'),
      `${JSON.stringify({ sample: HUNGARIAN_SAMPLE, results, control }, null, 2)}\n`,
    );
  }
});

/** The system fonts the stand-ins are made of, under the names this browser's Linux knows them by. */
const SYSTEM: Record<string, string> = {
  'Literata Fallback': 'Liberation Serif',
  'Source Sans 3 Fallback': 'Liberation Sans',
};

test('the stand-ins have the width and the height of the fonts they stand in for', async ({
  page,
}, testInfo) => {
  test.skip(testInfo.project.name !== 'desktop', 'once is enough');
  await openSite(page);
  const measured = await page.evaluate(
    async ({ fonts, system, sample }) => {
      const context = document.createElement('canvas').getContext('2d');
      if (!context) throw new Error('no canvas');
      const measure = (font: string) => {
        context.font = font;
        const metrics = context.measureText(sample);
        return {
          width: metrics.width,
          ascent: metrics.fontBoundingBoxAscent,
          descent: metrics.fontBoundingBoxDescent,
        };
      };
      /** The height of a line set with line-height: normal. */
      const lineHeight = (family: string, weight: number) => {
        // At 1000 px, like everything here: whole pixels are 0.1 % of it.
        const span = document.createElement('span');
        span.textContent = sample.slice(0, 20);
        span.style.cssText = `display:inline-block;font:${weight} 1000px ${family};line-height:normal;white-space:nowrap`;
        document.body.append(span);
        const height = span.getBoundingClientRect().height;
        span.remove();
        return height;
      };
      const rows = [];
      for (const font of fonts) {
        for (const weight of font.used) {
          const web = `${weight} 1000px "${font.family}"`;
          const standIn = `${weight} 1000px "${font.fallback}"`;
          const raw = `${weight} 1000px "${system[font.fallback] ?? ''}"`;
          await document.fonts.load(web, sample);
          await document.fonts.load(standIn, sample);
          const a = measure(web);
          const b = measure(standIn);
          const c = measure(raw);
          const webLine = lineHeight(`"${font.family}"`, weight);
          const standInLine = lineHeight(`"${font.fallback}"`, weight);
          // What fallbacks.css has to say for the raw system font to match.
          const sizeAdjust = a.width / c.width;
          const percent = (px: number) => Math.round((px / (1000 * sizeAdjust)) * 10000) / 100;
          rows.push({
            family: font.family,
            fallback: font.fallback,
            system: system[font.fallback],
            weight,
            web: { ...a, line: webLine },
            standIn: { ...b, line: standInLine },
            raw: c,
            widthDiffPercent: Math.round(((b.width - a.width) / a.width) * 10000) / 100,
            wanted: {
              sizeAdjust: `${Math.round(sizeAdjust * 10000) / 100}%`,
              ascentOverride: `${percent(a.ascent)}%`,
              descentOverride: `${percent(a.descent)}%`,
              lineGapOverride: `${percent(Math.max(0, webLine - a.ascent - a.descent))}%`,
            },
          });
        }
      }
      return rows;
    },
    { fonts: SITE_FONTS, system: SYSTEM, sample: METRIC_SAMPLE },
  );
  const folder = join(OUT, 'fonts');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, 'fallbacks.json'),
    `${JSON.stringify({ sample: METRIC_SAMPLE, measured }, null, 2)}\n`,
  );
  expect(measured.length).toBe(SITE_FONTS.reduce((sum, font) => sum + font.used.length, 0));
  for (const row of measured) {
    const what = `${row.fallback} ${row.weight}: ${JSON.stringify(row)}`;
    expect.soft(Math.abs(row.widthDiffPercent), what).toBeLessThanOrEqual(1.5);
    // 10 px at 1000 px is 1 px at 100 px.
    expect.soft(Math.abs(row.standIn.ascent - row.web.ascent), what).toBeLessThanOrEqual(10);
    expect.soft(Math.abs(row.standIn.descent - row.web.descent), what).toBeLessThanOrEqual(10);
    expect.soft(Math.abs(row.standIn.line - row.web.line), what).toBeLessThanOrEqual(10);
  }
});
