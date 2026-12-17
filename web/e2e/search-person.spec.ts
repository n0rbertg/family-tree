// Keresés, the person page and About, in a real browser against
// the real server (testdata/fixtures, invented people). Both windows.
//
//   - the walk: Keresés → choosing a namesake → the tree centred on them →
//     their page → "Megnézem a családfán" → Back, Back, Back to Keresés with
//     the text and the chosen row as they were left; on the small tree and
//     on the 2,000-person tree (where the list is also measured, at 4× CPU
//     throttle on the phone, and the scroll position must come back);
//   - the person pages of the hard cases (twelve children, three marriages,
//     long names, no dates, died at an unknown time, a twice-related child);
//   - the friendly states: nobody found, a person who is not in the tree, the
//     connection lost while a page loads;
//   - About with its counts, the licences and signing out in two steps;
//   - the comfort numbers on each of these screens at A and A+, in Hungarian
//     and English: text of 18 px or more with 7:1 contrast, targets of 56 px
//     8 px apart, no sideways scrolling, a visible focus that nothing covers.
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts). Screenshots: $E2E_OUT/screenshots/search-*.
import { writeFileSync, mkdirSync } from 'node:fs';
import { join } from 'node:path';
import type { Page, TestInfo } from '@playwright/test';
import type { ViewModel } from '../src/lib/tree/model';
import {
  expect,
  expectComfortable,
  OUT,
  screenshot,
  test,
  type Member,
  type Site,
} from './support/app';
import { ORIGIN } from './support/settings';
import { en, hu } from './support/texts';

/** The home person of the sample trees (the same id in both). */
const HOME = 'I28';
/** Anchors of testdata/fixtures/small.anchors.json (the same ids in the big tree). */
const A = {
  twelveChildren: 'I1',
  twiceRelated: 'I19',
  multiMarriage: 'I20',
  longNames: 'I18',
  noDates: 'I15',
  deceasedNoDate: 'I21',
  namesakes: ['I1', 'I3', 'I29'],
};

const heading = (page: Page, name: string | RegExp) =>
  page.getByRole('heading', { level: 1, name });
const focused = (page: Page) => page.locator('.tree a.card[aria-current="true"]');
const row = (page: Page, id: string) => page.locator(`.list a.row[data-person="${id}"]`);
const searchBox = (page: Page, lang: 'hu' | 'en' = 'hu') =>
  page.getByLabel(lang === 'hu' ? hu('search.label') : en('search.label'));
const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
/**
 * Opens a person's page and waits until its details (dates, places, note)
 * are in: a page left earlier cancels the request (net::ERR_ABORTED), and a
 * page measured earlier may still grow.
 */
async function openPerson(page: Page, id: string) {
  await page.goto(`/person/${id}`);
  await expect(page.locator(`article[data-person="${id}"]`)).toHaveAttribute(
    'data-details',
    'loaded',
  );
}

/** A relative linked to the home person, signed in on the test's page. */
async function signedIn(site: Site, page: Page, extra: { textSize?: 'normal' | 'large' } = {}) {
  const admin = await site.bootstrapAdmin();
  const member = await site.member(admin, { name: 'Kovács Zoltán', person: HOME, ...extra });
  await site.signIn(page.context(), member);
  await page.goto('/');
  await expect(focused(page)).toHaveAttribute('data-person', HOME);
  return { admin, member };
}

async function viewModel(member: Member): Promise<ViewModel> {
  return member.client.ok<ViewModel>('GET', '/api/tree');
}

/** Opens Keresés from the bar (top bar or the phone's bottom bar). */
async function openSearch(page: Page, lang: 'hu' | 'en' = 'hu') {
  await page
    .getByRole('link', { name: lang === 'hu' ? hu('bar.search') : en('bar.search'), exact: true })
    .click();
  await expect(page).toHaveURL(`${ORIGIN}/search`);
  await expect(page.locator('.list a.row').first()).toBeVisible();
}

/** From the tree to the person's own page: the panel's name, or the phone's peek bar. */
async function openPersonFromTree(page: Page, testInfo: TestInfo) {
  if (isPhone(testInfo)) await page.locator('a.peek').click();
  else
    await page
      .getByRole('complementary', { name: hu('person.panel') })
      .locator('a.who')
      .click();
}

/**
 * The rest of the comfort numbers, measured on what is in the window:
 * contrast of 7:1 for text (against the first painted background behind
 * it), targets at least 8 px apart, nothing wider than the window.
 */
async function expectReadable(page: Page): Promise<void> {
  const findings = await page.evaluate(() => {
    const found: string[] = [];
    const height = window.innerHeight;
    const width = window.innerWidth;
    const inWindow = (box: DOMRect) =>
      box.width > 1 &&
      box.height > 1 &&
      box.bottom > 0 &&
      box.top < height &&
      box.right > 0 &&
      box.left < width;
    /** The part of an element that can be seen: cut by every scrolling or clipping box around it. */
    const visibleBox = (element: Element): DOMRect => {
      let { left, top, right, bottom } = element.getBoundingClientRect();
      for (let at = element.parentElement; at; at = at.parentElement) {
        const style = getComputedStyle(at);
        if (style.overflowX === 'visible' && style.overflowY === 'visible') continue;
        const clip = at.getBoundingClientRect();
        left = Math.max(left, clip.left);
        top = Math.max(top, clip.top);
        right = Math.min(right, clip.right);
        bottom = Math.min(bottom, clip.bottom);
      }
      return new DOMRect(left, top, Math.max(0, right - left), Math.max(0, bottom - top));
    };
    const rgba = (text: string): number[] => {
      const match = /rgba?\(([^)]+)\)/.exec(text);
      if (!match) return [0, 0, 0, 0];
      const parts = (match[1] ?? '')
        .split(/[\s,/]+/)
        .filter(Boolean)
        .map(Number);
      return [parts[0] ?? 0, parts[1] ?? 0, parts[2] ?? 0, parts[3] ?? 1];
    };
    const luminance = ([r, g, b]: number[]) => {
      const channel = (value: number) => {
        const c = value / 255;
        return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * channel(r ?? 0) + 0.7152 * channel(g ?? 0) + 0.0722 * channel(b ?? 0);
    };
    const background = (element: Element | null): number[] => {
      for (let at = element; at; at = at.parentElement) {
        const colour = rgba(getComputedStyle(at).backgroundColor);
        if ((colour[3] ?? 0) > 0.5) return colour;
      }
      return [255, 255, 255, 1];
    };
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const parent = node.parentElement;
      const text = (node.nodeValue ?? '').trim();
      if (!parent || text === '' || parent.closest('script, style, noscript, .visually-hidden'))
        continue;
      const style = getComputedStyle(parent);
      if (style.visibility === 'hidden' || style.clipPath.startsWith('inset(50%')) continue;
      if (!inWindow(visibleBox(parent))) continue;
      const fg = luminance(rgba(style.color));
      const bg = luminance(background(parent));
      const ratio = (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
      if (ratio < 6.995) found.push(`contrast ${ratio.toFixed(2)}:1 for "${text.slice(0, 30)}"`);
    }

    const targets = [
      ...document.querySelectorAll(
        'a[href], button, input:not([type="hidden"]), select, textarea, summary',
      ),
    ].filter((element) => {
      const style = getComputedStyle(element);
      return style.visibility !== 'hidden' && inWindow(visibleBox(element));
    });
    for (let i = 0; i < targets.length; i += 1) {
      for (let j = i + 1; j < targets.length; j += 1) {
        const a = targets[i];
        const b = targets[j];
        if (!a || !b || a.contains(b) || b.contains(a)) continue;
        const p = visibleBox(a);
        const q = visibleBox(b);
        const dx = Math.max(0, q.left - p.right, p.left - q.right);
        const dy = Math.max(0, q.top - p.bottom, p.top - q.bottom);
        const gap = Math.hypot(dx, dy);
        if (gap < 7.99) {
          const name = (element: Element) =>
            `<${element.tagName.toLowerCase()}> "${(element.textContent ?? '').trim().slice(0, 25)}"`;
          found.push(`${gap.toFixed(1)} px between ${name(a)} and ${name(b)}`);
        }
      }
    }
    if (document.documentElement.scrollWidth > document.documentElement.clientWidth) {
      const wide = [...document.querySelectorAll('body *')]
        .filter(
          (element) =>
            element.getBoundingClientRect().right > document.documentElement.clientWidth + 0.5,
        )
        .slice(-4)
        .map(
          (element) =>
            `<${element.tagName.toLowerCase()} class="${element.getAttribute('class') ?? ''}"> "${(element.textContent ?? '').trim().slice(0, 30)}" ${Math.round(element.getBoundingClientRect().right)}`,
        );
      found.push(`the page scrolls sideways: ${wide.join('; ')}`);
    }
    return found;
  });
  expect(findings, 'contrast under 7:1, targets closer than 8 px, or sideways scrolling').toEqual(
    [],
  );
}

/**
 * Walks `stops` steps with Tab: each focused element shows a focus ring and
 * is in the window, not covered by anything (WCAG 2.4.7, 2.4.11).
 */
async function expectFocusVisible(page: Page, stops: number): Promise<void> {
  await page.locator('h1').first().focus();
  const problems: string[] = [];
  for (let step = 0; step < stops; step += 1) {
    await page.keyboard.press('Tab');
    const found = await page.evaluate(() => {
      const element = document.activeElement;
      if (!element || element === document.body) return 'end';
      const box = element.getBoundingClientRect();
      const name = `<${element.tagName.toLowerCase()}> "${(element.textContent ?? '').trim().slice(0, 25)}"`;
      const style = getComputedStyle(element);
      if (style.outlineStyle === 'none' || Number.parseFloat(style.outlineWidth) < 2) {
        return `${name} shows no focus ring`;
      }
      if (
        box.top < 0 ||
        box.bottom > window.innerHeight ||
        box.left < 0 ||
        box.right > window.innerWidth
      ) {
        return `${name} is outside the window (${Math.round(box.top)}–${Math.round(box.bottom)})`;
      }
      const x = box.left + box.width / 2;
      const y = box.top + Math.min(box.height / 2, 20);
      const hit = document.elementFromPoint(x, y);
      if (hit && !element.contains(hit) && !hit.contains(element)) {
        return `${name} is covered by <${hit.tagName.toLowerCase()} class="${hit.getAttribute('class') ?? ''}">`;
      }
      return null;
    });
    // Past the last stop of the page: the walk is over.
    if (found === 'end' && step > 0) break;
    if (found) problems.push(`stop ${step + 1}: ${found}`);
  }
  expect(problems, 'a focused element that cannot be seen').toEqual([]);
}

async function expectAllNumbers(page: Page, stops = 12): Promise<void> {
  await page.evaluate(() => document.fonts.ready);
  await expectReadable(page);
  await expectComfortable(page);
  await expectFocusVisible(page, stops);
  // Back to the top for the picture that usually follows.
  await page.evaluate(() => {
    window.scrollTo(0, 0);
    document.querySelector('main.main')?.scrollTo(0, 0);
  });
}

function measurements(testInfo: TestInfo, name: string, data: unknown): void {
  const folder = join(OUT, 'measurements');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, `${name}.${testInfo.project.name}.json`),
    `${JSON.stringify(data, null, 2)}\n`,
  );
}

// A photo still on its way when the screen changes is dropped by the
// browser (net::ERR_ABORTED): the page no longer shows it. Not a failure.
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test.describe('Keresés and the person page, small tree', () => {
  test.use({ tree: 'small' });

  test('search → a namesake → the tree → their page → the tree → Back to Keresés', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(120_000);
    const phone = isPhone(testInfo);
    const { member } = await signedIn(site, page);
    const tree = await viewModel(member);

    await openSearch(page);
    await expect(heading(page, hu('search.title'))).toBeVisible();
    await expect(
      page.getByRole('status').filter({ hasText: hu('search.all', { n: 41 }) }),
    ).toBeVisible();
    // The letters of a Hungarian reader: Cs, Gy, Sz, Zs of their own.
    if (phone) await page.getByRole('button', { name: hu('search.letters.open') }).click();
    const letters = page.getByRole('navigation', { name: hu('search.letters') });
    for (const letter of ['B', 'Cs', 'Gy', 'K', 'Sz', 'Zs']) {
      await expect(letters.getByRole('button', { name: letter, exact: true })).toBeVisible();
    }
    await expect(page.locator('section[data-letter="Cs"] h2')).toHaveText('Cs');
    await expect(page.locator('section[data-letter="Gy"] h2')).toHaveText('Gy');
    // In the Hungarian order: Csizmadia (Cs) after every C, Gyenes and Gyurkó after G.
    const order = await page
      .locator('.list a.row')
      .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-person')));
    expect(order.indexOf('I2')).toBeLessThan(order.indexOf('I15'));
    expect(order.indexOf('I15')).toBeLessThan(order.indexOf('I20'));
    expect(order.indexOf('I20')).toBeLessThan(order.indexOf('I1'));
    expect(order.indexOf('I38')).toBeLessThan(order.indexOf('I21'));
    await expectAllNumbers(page);
    await screenshot(page, testInfo, 'search-01-list');

    // A letter takes the list there.
    if (phone && !(await letters.isVisible())) {
      await page.getByRole('button', { name: hu('search.letters.open') }).click();
    }
    await letters.getByRole('button', { name: 'Sz', exact: true }).click();
    await expect(page.locator('section[data-letter="Sz"] h2')).toBeFocused();
    await expect(page.locator('section[data-letter="Sz"] h2')).toBeInViewport();
    await page
      .locator('section[data-letter="Sz"]')
      .getByRole('button', { name: hu('search.toLetters') })
      .click();
    await expect(letters.getByRole('button').first()).toBeFocused();

    // Without accents, either order: the three Kovács István, told apart.
    await searchBox(page).fill('istvan kovacs');
    await expect(page.getByRole('status')).toHaveText(hu('search.count', { n: 4 }));
    const found = await page
      .locator('.list a.row')
      .evaluateAll((rows) => rows.map((row) => row.getAttribute('data-person')));
    // The namesakes from the eldest, then Csizmadia Erzsébet, found by her
    // married name, Kovács Istvánné, only after those whose own name it is.
    expect(found).toEqual([...A.namesakes, 'I2']);
    const notes = await Promise.all(
      A.namesakes.map((id) => row(page, id).locator('[data-namesake]').textContent()),
    );
    expect(new Set(notes).size, `namesakes told apart: ${notes.join(' | ')}`).toBe(3);
    // Each name of the sentence is set apart for right-to-left scripts (FSI … PDI).
    expect(notes[1]).toBe(
      hu('search.parents', { a: '\u2068Kovács István\u2069', b: '\u2068Csizmadia Erzsébet\u2069' }),
    );
    await expect(row(page, 'I1')).toContainText('1912');
    await expect(row(page, 'I2')).toContainText(`${hu('person.marriedName')}: Kovács Istvánné`);
    await expectComfortable(page);
    await expectReadable(page);
    await screenshot(page, testInfo, 'search-02-namesakes');

    // Married names and maiden names.
    await searchBox(page).fill('kovacsne');
    await expect(page.locator('.list a.row')).toHaveCount(1);
    await expect(row(page, 'I34')).toBeVisible();
    await searchBox(page).fill('Hegedűs');
    await expect(row(page, 'I34')).toBeVisible();

    // Nobody found: a friendly word and the way back to everybody.
    await searchBox(page).fill('xqzw');
    await expect(page.getByRole('status')).toHaveText(hu('search.none'));
    await expect(page.getByText(hu('search.none.hint'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'search-03-nobody');
    await page.getByRole('button', { name: hu('search.showAll') }).click();
    await expect(searchBox(page)).toHaveValue('');
    await expect(page.locator('.list a.row')).toHaveCount(41);

    // Choosing a namesake centres the tree on him.
    await searchBox(page).fill('kovacs istvan');
    await row(page, 'I3').click();
    await expect(page).toHaveURL(`${ORIGIN}/tree/I3`);
    await expect(focused(page)).toHaveAttribute('data-person', 'I3');

    // His page is one press away.
    await openPersonFromTree(page, testInfo);
    await expect(page).toHaveURL(`${ORIGIN}/person/I3`);
    await expect(heading(page, 'Kovács István')).toBeVisible();
    const born = page.locator('[data-fact="born"] dd');
    await expect(born).toHaveText(/^1934\. [a-zéáíóöőúüű]+ \d{1,2}\.(, .+)?$/);
    // The sample tree has "AFT 2000" for him: "†2000 után".
    await expect(page.locator('[data-fact="died"] dd')).toHaveText(/^†2000\b/);
    await expectAllNumbers(page);
    await screenshot(page, testInfo, 'search-04-person');

    // "Megnézem a családfán" back to the tree.
    await page.getByRole('link', { name: hu('person.showTree') }).click();
    await expect(page).toHaveURL(`${ORIGIN}/tree/I3`);
    await expect(focused(page)).toHaveAttribute('data-person', 'I3');

    // Back, Back, Back: the page, the tree, Keresés as it was left.
    await page.goBack();
    await expect(page).toHaveURL(`${ORIGIN}/person/I3`);
    await page.goBack();
    await expect(page).toHaveURL(`${ORIGIN}/tree/I3`);
    await page.goBack();
    await expect(page).toHaveURL(`${ORIGIN}/search`);
    await expect(searchBox(page)).toHaveValue('kovacs istvan');
    await expect(row(page, 'I3')).toBeFocused();

    // The app's own Előző does the same.
    await row(page, 'I29').click();
    await expect(focused(page)).toHaveAttribute('data-person', 'I29');
    await page.getByRole('button', { name: hu('bar.back'), exact: true }).click();
    await expect(page).toHaveURL(`${ORIGIN}/search`);
    await expect(searchBox(page)).toHaveValue('kovacs istvan');
    await expect(row(page, 'I29')).toBeFocused();

    // The view-model behind it all, for the record.
    expect(tree.persons).toHaveLength(41);
  });

  test('the person pages of the hard cases, at A and A+, in Hungarian and English', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(240_000);
    const phone = isPhone(testInfo);
    const { member } = await signedIn(site, page);
    const tree = await viewModel(member);
    const families = new Map(tree.families.map((f) => [f.id, f]));
    const person = (id: string) => tree.persons.find((p) => p.id === id);
    const childrenOf = (id: string) =>
      (person(id)?.fams ?? []).flatMap((f) => families.get(f)?.children ?? []);
    const partnersOf = (id: string) =>
      (person(id)?.fams ?? []).flatMap((f) =>
        (families.get(f)?.partners ?? []).filter((p) => p !== null && p !== id),
      );

    const settings: ['hu' | 'en', 'normal' | 'large'][] = [
      ['hu', 'normal'],
      ['hu', 'large'],
      ['en', 'normal'],
      ['en', 'large'],
    ];
    let saving = 0;
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/me') saving += 1;
    });
    const settled = (request: { method(): string; url(): string }) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/me') saving -= 1;
    };
    page.on('requestfinished', settled);
    page.on('requestfailed', settled);
    for (const [lang, size] of settings) {
      // The switches are in the bar of the tree (a phone's sheet has only "Bezárás").
      await page.goto('/');
      await page.getByRole('button', { name: lang === 'hu' ? 'Magyar' : 'English' }).click();
      await page
        .getByRole('button', {
          name: (lang === 'hu' ? hu : en)(
            size === 'normal' ? 'bar.textSize.normal' : 'bar.textSize.large',
          ),
        })
        .click();
      await expect(page.locator('html')).toHaveAttribute('lang', lang);
      await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
      // The choice is kept with the account: the next page waits until it is.
      await expect.poll(() => saving).toBe(0);
      const tag = `${lang}-${size === 'normal' ? 'a' : 'aplus'}`;
      const say = lang === 'hu' ? hu : en;

      // Twelve children, every one a chip.
      await openPerson(page, A.twelveChildren);
      const children = page.locator(`section[data-group="person.children"] a.chip`);
      await expect(children).toHaveCount(childrenOf(A.twelveChildren).length);
      expect(childrenOf(A.twelveChildren)).toHaveLength(12);
      await expect(page.locator('[data-fact="born"] dd')).not.toHaveText('');
      await page.waitForLoadState('networkidle');
      await expectAllNumbers(page, 10);
      await screenshot(page, testInfo, `search-10-twelve-children-${tag}`);

      // Three marriages: every spouse, each marriage with its date where there is one.
      await openPerson(page, A.multiMarriage);
      const spouses = page.locator(`section[data-group="person.partners"] a.chip`);
      await expect(spouses).toHaveCount(new Set(partnersOf(A.multiMarriage)).size);
      expect(new Set(partnersOf(A.multiMarriage)).size).toBe(3);
      await page.waitForLoadState('networkidle');
      await expectAllNumbers(page, 6);
      await screenshot(page, testInfo, `search-11-three-marriages-${tag}`);

      // The longest name, whole, and the married names of his family.
      await openPerson(page, A.longNames);
      await expect(
        heading(
          page,
          lang === 'hu'
            ? 'Szentgyörgyvölgyi-Nagy Bendegúz Maximilián'
            : 'Bendegúz Maximilián Szentgyörgyvölgyi-Nagy',
        ),
      ).toBeVisible();
      await page.waitForLoadState('networkidle');
      await expectAllNumbers(page, 6);
      await screenshot(page, testInfo, `search-12-long-names-${tag}`);

      // No dates at all: no empty rows.
      await openPerson(page, A.noDates);
      await page.waitForLoadState('networkidle');
      await expect(page.locator('[data-fact]')).toHaveCount(0);
      await expectComfortable(page);
      await expectReadable(page);

      // Died at an unknown time: said in words, without a dagger.
      await openPerson(page, A.deceasedNoDate);
      await page.waitForLoadState('networkidle');
      await expect(page.locator('[data-fact="died"] dd')).toHaveText(say('person.diedUnknown'));

      // A child of first cousins: an ordinary page.
      await openPerson(page, A.twiceRelated);
      await page.waitForLoadState('networkidle');
      await expect(page.locator('section[data-group="person.parents"] a.chip')).toHaveCount(2);
      await expectComfortable(page);
      await expectReadable(page);

      // The home person: a photo, a note, a full date, the last change if any.
      await openPerson(page, HOME);
      await page.waitForLoadState('networkidle');
      await expect(page.locator('.portrait img')).toBeVisible();
      await expect(page.locator('.note-text')).not.toHaveText('');
      if (lang === 'hu')
        await expect(page.locator('[data-fact="born"] dd')).toHaveText(
          /^1968\. [a-zéáíóöőúüű]+ \d{1,2}\./,
        );
      else
        await expect(page.locator('[data-fact="born"] dd')).toHaveText(/^\d{1,2} [A-Z][a-z]+ 1968/);
      await expectAllNumbers(page, 8);
      await screenshot(page, testInfo, `search-13-home-${tag}`);

      // Keresés and About in this language and size.
      await page.goto('/search');
      await expect(page.locator('.list a.row').first()).toBeVisible();
      await expectAllNumbers(page, 8);
      await screenshot(page, testInfo, `search-14-list-${tag}`);
      await page.goto('/about');
      await expect(page.getByText(say('about.people', { n: 41 }))).toBeVisible();
      await page.waitForLoadState('networkidle');
      await expectAllNumbers(page, 4);
      await screenshot(page, testInfo, `search-15-about-${tag}`);
      if (phone && lang === 'hu' && size === 'normal') {
        // The page's own scrolling never hides the sheet's "Bezárás".
        await openPerson(page, A.twelveChildren);
        await expect(page.getByRole('link', { name: hu('person.close') })).toBeVisible();
      }
    }
  });

  test('friendly states: nobody of that id, the connection lost while a page loads', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    await signedIn(site, page);

    // A person who is not in the tree.
    await page.goto('/person/I9999');
    await expect(heading(page, hu('missing.person.title'))).toBeVisible();
    await expectComfortable(page);

    // The connection goes while the page of a relative loads: the page is
    // there from the tree's copy, the details say what happened and offer
    // to try again.
    problems.allow(/\/api\/people\/I1\b/);
    problems.allow(/Failed to load resource/);
    await page.goto(`/person/${HOME}`);
    await page.waitForLoadState('networkidle');
    await page.route('**/api/people/I1', (route) => route.abort('internetdisconnected'));
    await page.goto('/search');
    await searchBox(page).fill('kovacs istvan');
    await row(page, 'I1').click();
    await expect(focused(page)).toHaveAttribute('data-person', 'I1');
    await openPersonFromTree(page, testInfo);
    await expect(heading(page, 'Kovács István')).toBeVisible();
    await expect(page.getByText(hu('person.offline'))).toBeVisible();
    // The years of the tree stand in for the dates meanwhile.
    await expect(page.locator('[data-fact="born"] dd')).toHaveText('1912');
    await expectComfortable(page);
    await screenshot(page, testInfo, 'search-20-offline');
    await page.unroute('**/api/people/I1');
    await page.getByRole('button', { name: hu('common.retry') }).click();
    await expect(page.getByText(hu('person.offline'))).toHaveCount(0);
    await expect(page.locator('[data-fact="born"] dd')).toHaveText(
      /^1912\. [a-zéáíóöőúüű]+ \d{1,2}\./,
    );
  });

  test('About: counts, the licences, and signing out in two steps', async ({
    page,
    site,
  }, testInfo) => {
    const { member } = await signedIn(site, page);
    const tree = await viewModel(member);
    await openSearch(page);
    await page.getByRole('link', { name: hu('about.link') }).click();
    await expect(page).toHaveURL(`${ORIGIN}/about`);
    await expect(heading(page, hu('about.title'))).toBeVisible();
    await expect(page.getByText(hu('about.people', { n: 41 }))).toBeVisible();
    await expect(page.getByText(hu('about.families', { n: tree.families.length }))).toBeVisible();
    await expect(page.getByText(/^(Fényképek): \d+$/)).toBeVisible();
    await expect(page.getByText(/^Változat: .+/)).toBeVisible();
    const notices = page.getByRole('link', { name: hu('about.notices') });
    const href = await notices.getAttribute('href');
    expect(href).toBe('/THIRD-PARTY-NOTICES.txt');
    // Fetched by the page itself (the stand-in answers for the site's name only in the browser).
    const licences = await page.evaluate(async (path) => {
      const response = await fetch(path);
      return { status: response.status, text: await response.text() };
    }, href ?? '');
    expect(licences.status).toBe(200);
    expect(licences.text).toContain('svelte');

    // The first press only asks; "Mégse" stands where "Kilépés" was.
    const leave = page.getByRole('button', { name: hu('home.signOut'), exact: true });
    const where = await leave.boundingBox();
    await leave.click();
    await expect(page.getByRole('alert')).toHaveText(hu('home.signOut.warning'));
    await expect(page.getByRole('alert')).toBeFocused();
    const cancel = page.getByRole('button', { name: hu('common.cancel') });
    const cancelAt = await cancel.boundingBox();
    expect(Math.abs((cancelAt?.x ?? 0) - (where?.x ?? -100))).toBeLessThan(2);
    expect(Math.abs((cancelAt?.y ?? 0) - (where?.y ?? -100))).toBeLessThan(2);
    await expectComfortable(page);
    await expectReadable(page);
    await screenshot(page, testInfo, 'search-30-about-leaving');
    await cancel.click();
    await expect(leave).toBeFocused();
    await expect(page.getByRole('alert')).toHaveCount(0);

    // Signing out for real.
    await leave.click();
    await page.getByRole('button', { name: hu('home.signOut.confirm') }).click();
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
  });
});

test.describe('Keresés on the 2,000-person tree', () => {
  test.use({ tree: 'big' });

  test('stays quick, finds people, and comes back where it was', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(180_000);
    const phone = isPhone(testInfo);
    await page.addInitScript(() => {
      const tasks: number[] = [];
      (window as unknown as { __longTasks: number[] }).__longTasks = tasks;
      new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) tasks.push(Math.round(entry.duration));
      }).observe({ type: 'longtask', buffered: true });
    });
    await signedIn(site, page);
    // A mid-range phone: four times slower than this machine.
    const cdp = phone ? await page.context().newCDPSession(page) : null;
    await cdp?.send('Emulation.setCPUThrottlingRate', { rate: 4 });

    const longTasks = () =>
      page.evaluate(() => {
        const tasks = (window as unknown as { __longTasks: number[] }).__longTasks;
        return tasks.splice(0);
      });
    await longTasks();

    // Opening the list: the first rows at once, the rest in steps.
    const started = Date.now();
    await page.getByRole('link', { name: hu('bar.search'), exact: true }).click();
    await expect(page.locator('.list a.row').first()).toBeVisible();
    const firstRows = Date.now() - started;
    await expect(page.locator('.list')).toHaveAttribute('data-drawn', '2000', { timeout: 30_000 });
    const allRows = Date.now() - started;
    const openTasks = await longTasks();
    await expect(page.getByRole('status')).toHaveText(hu('search.all', { n: 2000 }));

    // Typing: every letter narrows the list.
    const typedAt = Date.now();
    await searchBox(page).pressSequentially('kovacs', { delay: 60 });
    await expect(page.getByRole('status')).toHaveText(/^Találatok: \d+$/);
    const typing = Date.now() - typedAt;
    const typeTasks = await longTasks();
    const count = Number((await page.getByRole('status').textContent())?.replace(/\D/g, ''));
    expect(count).toBeGreaterThan(20);
    await expect(row(page, HOME)).toBeVisible();

    // Back to everybody, down to a letter, and on a little further.
    await searchBox(page).fill('');
    if (phone) await page.getByRole('button', { name: hu('search.letters.open') }).click();
    await page
      .getByRole('navigation', { name: hu('search.letters') })
      .getByRole('button', { name: 'N', exact: true })
      .click();
    await expect(page.locator('section[data-letter="N"] h2')).toBeInViewport();
    await page.locator('main.main').evaluate((main) => main.scrollBy(0, 400));
    await page.waitForTimeout(400);
    // A row in the middle of the window.
    const chosen = await page.evaluate(() => {
      const rows = [...document.querySelectorAll<HTMLElement>('.list a.row')];
      const middle = window.innerHeight / 2;
      const hit = rows.find((r) => {
        const box = r.getBoundingClientRect();
        return box.top <= middle && box.bottom >= middle - 60;
      });
      return hit?.dataset.person ?? '';
    });
    expect(chosen).not.toBe('');
    const rowTop = () =>
      row(page, chosen).evaluate((r) => Math.round(r.getBoundingClientRect().top));
    const chosenTop = await rowTop();
    await row(page, chosen).click();
    await expect(focused(page)).toHaveAttribute('data-person', chosen);
    await screenshot(page, testInfo, 'search-40-big-chosen');

    // Back: the same place in the list, the same row in focus.
    await longTasks();
    const backAt = Date.now();
    await page.goBack();
    await expect(page).toHaveURL(`${ORIGIN}/search`);
    // The rows come back in steps; the list is put back once the chosen row is drawn.
    await expect(row(page, chosen)).toBeFocused({ timeout: 15_000 });
    const backTime = Date.now() - backAt;
    const backTasks = await longTasks();
    // The chosen row where it was in the window.
    expect(Math.abs((await rowTop()) - chosenTop)).toBeLessThanOrEqual(2);
    await expect(row(page, chosen)).toBeInViewport();
    await screenshot(page, testInfo, 'search-41-big-back');
    await cdp?.send('Emulation.setCPUThrottlingRate', { rate: 1 });
    await expectComfortable(page);
    await expectReadable(page);

    const result = {
      cpuThrottle: phone ? 4 : 1,
      firstRowsMs: firstRows,
      allRowsMs: allRows,
      openLongTasksMs: openTasks,
      typingSixLettersMs: typing,
      typingLongTasksMs: typeTasks,
      backMs: backTime,
      backLongTasksMs: backTasks,
    };
    measurements(testInfo, 'search-big', result);
    await testInfo.attach('search-big', {
      body: JSON.stringify(result, null, 2),
      contentType: 'application/json',
    });
    console.log(`search on the big tree (${testInfo.project.name}): ${JSON.stringify(result)}`);
    // The page answers while the list is built: no frame is held up long
    // enough to be felt as a freeze.
    expect(Math.max(0, ...openTasks), 'longest task while the list is built').toBeLessThan(400);
    expect(Math.max(0, ...typeTasks), 'longest task while typing').toBeLessThan(400);
  });
});
