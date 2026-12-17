// Every view-only screen measured in a real browser
// against the real server, on the small sample tree and on the 2,000-person
// tree, at 1280x800 and 390x844 (the two projects), at A and A+, in
// Hungarian and English; plus the bar's fallback in a 1024x768 window.
//
// "Measured" means support/measure.ts: text of 18 px or more, text contrast
// of 7:1 or more against what is really behind it, targets of 56 x 56 px or
// more with an accessible name and 8 px or more apart, an icon never without
// a word, no sideways scrolling, nothing sticking out of its box, the tree's
// own buttons, and a full Tab walk in which every stop can be seen and shows
// its focus. Every page is watched for CSP violations, console errors and
// failed requests (support/app.ts): a test fails on any of them.
//
// Results: $E2E_OUT/measurements/view-*.json and
// $E2E_OUT/screenshots/view-*.
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Page, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, test } from './support/app';
import { auditScreen, type ScreenAudit } from './support/measure';
import { text } from './support/texts';
import { HOME, openPerson, openSearch, openTree, ready, signIn } from './support/walk';

/** Anchors of testdata/fixtures/*.anchors.json: the same ids in both trees. */
const GRANDFATHER = 'I1'; // the father of twelve, with a death date
const LONG_NAME = 'I18';
const DEEPEST_BIG = 'I40';

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;

function save(folder: string, name: string, data: unknown): void {
  const file = join(OUT, folder, name);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}

interface Screen {
  name: string;
  open: (page: Page, lang: Lang, say: Say) => Promise<void>;
  maxStops?: number;
}

const SMALL: Screen[] = [
  { name: 'tree-home', open: (page) => openTree(page, HOME, '/') },
  // A grandparent, with his twelve children in the panel ("Lejjebb: …").
  { name: 'tree-grandparent', open: (page) => openTree(page, GRANDFATHER) },
  // The person page; on a phone this is the full sheet with "Bezárás".
  { name: 'person-home', open: (page) => openPerson(page, HOME) },
  { name: 'person-long-name', open: (page) => openPerson(page, LONG_NAME) },
  { name: 'person-death-date', open: (page) => openPerson(page, GRANDFATHER) },
  { name: 'search-typed', open: (page, lang) => openSearch(page, lang, 'kovacs', 0) },
  { name: 'search-list', open: (page, lang) => openSearch(page, lang, '', 41), maxStops: 160 },
  {
    name: 'about',
    open: async (page, _lang, say) => {
      await page.goto('/about');
      await expect(page.getByText(say('about.people', { n: 41 }))).toBeVisible();
    },
  },
  {
    name: 'missing-person',
    open: async (page, _lang, say) => {
      await page.goto('/person/I9999');
      await expect(
        page.getByRole('heading', { level: 1, name: say('missing.person.title') }),
      ).toBeVisible();
    },
  },
  {
    name: 'missing-page',
    open: async (page, _lang, say) => {
      await page.goto('/nincs-ilyen-oldal');
      await expect(
        page.getByRole('heading', { level: 1, name: say('missing.title') }),
      ).toBeVisible();
    },
  },
];

// Where the size of the tree matters: the views, the list, a full page.
const BIG: Screen[] = [
  { name: 'tree-home', open: (page) => openTree(page, HOME, '/') },
  // The father of twelve has his own parents in the big tree.
  { name: 'tree-twelve-children', open: (page) => openTree(page, GRANDFATHER) },
  { name: 'tree-deepest', open: (page) => openTree(page, DEEPEST_BIG) },
  { name: 'person-twelve-children', open: (page) => openPerson(page, GRANDFATHER) },
  { name: 'search-typed', open: (page, lang) => openSearch(page, lang, 'kovacs', 0), maxStops: 80 },
  // 2,000 rows: the walk goes through the letters and the first rows.
  { name: 'search-list', open: (page, lang) => openSearch(page, lang, '', 2000), maxStops: 80 },
];

const COMBINATIONS: [Lang, TextSize][] = [
  ['hu', 'normal'],
  ['hu', 'large'],
  ['en', 'normal'],
  ['en', 'large'],
];

// A photo still on its way when the screen changes is cancelled by the
// browser: that is no fault (the same allowance as tree.spec and search-person.spec).
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

for (const [tree, screens] of [
  ['small', SMALL],
  ['big', BIG],
] as const) {
  test.describe(`every view-only screen, measured: ${tree} tree`, () => {
    test.use({ tree });
    for (const [lang, size] of COMBINATIONS) {
      const tag = `${lang}-${size === 'normal' ? 'a' : 'aplus'}`;
      test(`${tag}`, async ({ page, site }, testInfo) => {
        test.setTimeout(900_000);
        // The tree jumps instead of gliding, so that a focused card is in its place at once.
        await page.emulateMedia({ reducedMotion: 'reduce' });
        await signIn(site, page, lang, size);
        const say: Say = (key, values = {}) => text(lang, key, values);
        const results: ScreenAudit[] = [];
        for (const screen of screens) {
          await screen.open(page, lang, say);
          await expect(page.locator('html')).toHaveAttribute('lang', lang);
          await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
          await ready(page);
          await page.screenshot({
            path: join(
              OUT,
              'screenshots',
              `view-${tree}-${screen.name}-${tag}.${testInfo.project.name}.png`,
            ),
            scale: 'css',
            animations: 'disabled',
          });
          const audit = await auditScreen(page, screen.name, { maxStops: screen.maxStops });
          results.push(audit);
          expect.soft(audit.problems, `${tree} ${screen.name} ${tag}`).toEqual([]);
          expect
            .soft(audit.walk.stops, `${screen.name}: the Tab walk reached something`)
            .toBeGreaterThan(2);
        }
        save('measurements', `view-${tree}-${tag}.${testInfo.project.name}.json`, {
          tree,
          lang,
          size,
          window: page.viewportSize(),
          screens: results.map((r) => ({
            screen: r.screen,
            smallestTextPx: r.inspection.smallestTextPx,
            smallestTarget: r.inspection.smallestTarget,
            treeNamePx: r.inspection.treeNamePx,
            smallestCard: r.inspection.smallestCard,
            lowestContrast: r.page.lowestContrast,
            smallestGap: r.page.smallestGap,
            texts: r.page.texts,
            targets: r.page.targets,
            tabStops: r.walk.stops,
            tabWalkCapped: r.walk.capped,
            problems: r.problems,
          })),
        });
      });
    }
  });
}

test.describe('the bar in a 1024x768 window', () => {
  test.use({ tree: 'small' });
  test('falls back, and every number holds, at A and A+, in Hungarian and English', async ({
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'a desktop window');
    test.setTimeout(600_000);
    const admin = await site.bootstrapAdmin();
    const results = [];
    // One account per person: four relatives of the home person's family.
    const people = [HOME, 'I29', 'I27', 'I34'];
    for (const [i, [lang, size]] of COMBINATIONS.entries()) {
      const tag = `${lang}-${size === 'normal' ? 'a' : 'aplus'}`;
      const member = await site.member(admin, {
        name: `Kovács Zoltán ${tag}`,
        person: people[i] ?? HOME,
        lang,
        textSize: size,
      });
      const page = await site.newDevice({ viewport: { width: 1024, height: 768 } });
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await site.signIn(page.context(), member);
      for (const [name, open] of [
        ['tree-home', () => openTree(page, HOME)],
        ['search-typed', () => openSearch(page, lang, 'kovacs', 0)],
        ['person-long-name', () => openPerson(page, LONG_NAME)],
      ] as const) {
        await open();
        await ready(page);
        const fallback = await page.locator('header.bar').getAttribute('data-fallback');
        await page.screenshot({
          path: join(OUT, 'screenshots', `view-1024-${name}-${tag}.desktop.png`),
          scale: 'css',
          animations: 'disabled',
        });
        const audit = await auditScreen(page, `1024 ${name}`);
        expect.soft(audit.problems, `1024x768 ${name} ${tag}`).toEqual([]);
        results.push({ tag, screen: name, fallback, ...audit.page, problems: audit.problems });
      }
      await page.context().close();
    }
    save('measurements', 'view-1024.desktop.json', results);
    // At A+ the whole bar does not fit 1024 px: the fallback is what keeps it whole.
    expect(results.filter((r) => r.tag.endsWith('aplus') && r.fallback === 'none')).toEqual([]);
  });
});
