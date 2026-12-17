// The person's note in the side panel, so that it is seen without opening
// the person's page. Wide screen: a "Megjegyzés" block under the name and
// above the relatives, its first lines and "Tovább" when the browser cut it;
// "Tovább" opens the person page at the whole note. Phone: the opened sheet
// is the person page and has the whole note; the peek bar shows none.
//
// Proved here against the real server, at 1280x800 and 390x844: a short note
// shown, no note no heading, a long note cut with "Tovább", text that looks
// like markup shown as text, two quick presses whose answers come in the
// wrong order, a failed answer, the edit form / undo / another member's
// change reaching the panel without a reload, a viewer, A+, and the
// measurements of support/measure.ts. Notes and names are invented.
//
// Results: $E2E_OUT/measurements/note-panel-*.json and
// $E2E_OUT/screenshots/note-panel-*.
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Locator, Page, Route, TestInfo } from '@playwright/test';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, expectComfortable, test, type Member } from './support/app';
import { auditScreen } from './support/measure';
import { ORIGIN } from './support/settings';
import { text } from './support/texts';
import {
  cardsOnScreen,
  closeViewSheet,
  everyoneBox,
  focusRect,
  openViewSheet,
  press,
  pressEveryone,
  settleView,
  viewButton,
  wholeRuns,
} from './support/tree';
import { pressUndo } from './support/undo';
import { HOME, card, focused, openTree, ready, settleTree, signIn } from './support/walk';

// People of testdata/fixtures/small.ged.
/** Kovács János, the home person's father: no note in the file. */
const FATHER = 'I6';
/** Kovács István, the home person's brother (a child of FATHER): no note in the file. */
const ISTVAN = 'I29';

// Invented notes.
const SHORT = [
  'Asztalosmester volt Kecskeméten.',
  'A műhelyt az öccsével együtt vitte.',
  'Vasárnaponként a Tiszán horgászott.',
].join('\n');
const LONG = [
  'Asztalosmester volt Kecskeméten, a Rákóczi úton, ahol a műhely ma is áll; az utolsó székeket 1998-ban készítette az unokáinak.',
  '',
  'A háború után két évig Szegeden tanult, ott ismerte meg a feleségét, Szabó Erzsébetet, aki a szomszéd varrodában dolgozott.',
  '',
  'Leveleinek egy része a padláson maradt meg, egy cipősdobozban: https://példa.hu/leveltar/kovacs-janos/1956-1962/osszes-level-egyben-nagyon-hosszu-cim',
  '',
  'Utolsó sor: ő mondta mindig, hogy a fa nem siet.',
].join('\n');
/** Three short lines: whole at A (three lines shown), cut at A+ (two). */
const THREE = ['Első sor.', 'Második sor.', 'Harmadik sor.'].join('\n');
const MARKUP = [
  '<b>vastag</b> és <i>dőlt</i>',
  '<script>window.__pwned = 1</script>',
  '<img src="x" onerror="window.__pwned = 2">',
  'http://példa.hu/<a href="javascript:alert(1)">kattints</a>',
].join('\n');

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);
const hu = sayIn('hu');

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
const panel = (page: Page, lang: Lang = 'hu') =>
  page.getByRole('complementary', { name: text(lang, 'person.panel') });
const panelNote = (page: Page) => page.locator('aside.panel [data-note]');
/** The panel's note block with its text in (its room is there before). */
const panelNoteIn = (page: Page) => page.locator('aside.panel [data-note][data-state="loaded"]');
const more = (page: Page) => page.locator('aside.panel [data-action="note-more"]');
/** The note on the person page (the phone's sheet). */
const pageNote = (page: Page) => page.locator('article.page [data-note]');

function save(name: string, data: unknown): void {
  const file = join(OUT, 'measurements', name);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}

async function treeRev(member: Member): Promise<number> {
  return (await member.client.ok<{ rev: number }>('GET', '/api/tree')).rev;
}

/** Writes a person's note through the API, as another device would. */
async function setNote(member: Member, id: string, note: string): Promise<void> {
  await member.client.ok('POST', `/api/people/${id}`, {
    rev: await treeRev(member),
    facts: { note },
  });
}

/** The note as the server has it now. */
async function serverNote(member: Member, id: string): Promise<string> {
  return (await member.client.ok<{ person: { note: string } }>('GET', `/api/people/${id}`)).person
    .note;
}

/** The text as the reader sees it, one entry per line (blank lines kept). */
async function shownLines(locator: Locator): Promise<string[]> {
  return (await locator.evaluate((element: HTMLElement) => element.innerText)).split('\n');
}

/** How many lines of the clamped paragraph are in view. */
async function linesInView(locator: Locator): Promise<number> {
  return locator.evaluate((element) => {
    const height = element.clientHeight;
    const line = Number.parseFloat(getComputedStyle(element).lineHeight);
    return Math.round(height / line);
  });
}

/** Opens the phone's sheet of the person in the centre (the peek bar). */
async function openSheet(page: Page, lang: Lang = 'hu'): Promise<void> {
  await page.locator('a.peek').click();
  await expect(page.getByRole('link', { name: text(lang, 'person.close') })).toBeVisible();
  await expect(page.locator('article.page')).toHaveAttribute('data-details', 'loaded');
}

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test.describe('a short note', () => {
  for (const lang of ['hu', 'en'] as const) {
    test(`is shown under the name, whole, with its lines (${lang})`, async ({
      page,
      site,
    }, testInfo) => {
      const say = sayIn(lang);
      const { member } = await signIn(site, page, lang);
      await setNote(member, FATHER, `  ${SHORT}\n\n  `);
      await openTree(page, FATHER);
      if (isPhone(testInfo)) {
        // The peek bar names the person only; the note is in the opened sheet.
        await expect(page.locator('a.peek')).not.toContainText(SHORT.split('\n')[0]!);
        await openSheet(page, lang);
        await expect(pageNote(page).getByRole('heading')).toHaveText(say('person.note'));
        expect(await shownLines(pageNote(page).locator('.note-text'))).toEqual(SHORT.split('\n'));
      } else {
        const block = panelNoteIn(page);
        await expect(block).toBeVisible();
        await expect(block.getByRole('heading', { level: 3 })).toHaveText(say('person.note'));
        expect(await shownLines(block.locator('.note-text'))).toEqual(SHORT.split('\n'));
        await expect(block.locator('.note-text')).toHaveAttribute('data-cut', 'false');
        await expect(more(page)).toHaveCount(0);
        // Under the name and years, above the relatives.
        const who = await panel(page, lang).locator('a.who').boundingBox();
        const note = await block.boundingBox();
        const relatives = await panel(page, lang).locator('.scroll > .relatives').boundingBox();
        expect(note!.y).toBeGreaterThanOrEqual(who!.y + who!.height - 1);
        expect(relatives!.y).toBeGreaterThanOrEqual(note!.y + note!.height - 1);
      }
      await ready(page);
      await expectComfortable(page);
    });
  }

  test('a person without a note (or only blanks) shows no heading', async ({
    page,
    site,
  }, testInfo) => {
    const { member } = await signIn(site, page);
    await setNote(member, ISTVAN, '   \n \t ');
    for (const id of [FATHER, ISTVAN]) {
      await openTree(page, id);
      if (isPhone(testInfo)) {
        await openSheet(page);
        await expect(pageNote(page)).toHaveCount(0);
        await expect(page.locator('main')).not.toContainText(hu('person.note'));
      } else {
        // The answer is in (its last-change line came), and still no note.
        await page.waitForLoadState('networkidle');
        await expect(panelNote(page)).toHaveCount(0);
        await expect(panel(page)).not.toContainText(hu('person.note'));
      }
    }
  });
});

test.describe('a long note', () => {
  test('is cut with "Tovább", which opens the whole note on the person page', async ({
    page,
    site,
  }, testInfo) => {
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, LONG);
    await openTree(page, FATHER);
    if (isPhone(testInfo)) {
      // The sheet is the person page: the whole note, nothing to open further.
      await openSheet(page);
      expect(await shownLines(pageNote(page).locator('.note-text'))).toEqual(LONG.split('\n'));
      expect(await linesInView(pageNote(page).locator('.note-text'))).toBeGreaterThan(8);
      await expect(page.locator('[data-action="note-more"]')).toHaveCount(0);
      const wide = await page.evaluate(() => [
        document.documentElement.scrollWidth,
        document.documentElement.clientWidth,
      ]);
      expect(wide[0], 'no sideways scrolling at 390 px').toBeLessThanOrEqual(wide[1]!);
      await ready(page);
      await expectComfortable(page);
      return;
    }
    const paragraph = panelNote(page).locator('.note-text');
    await expect(paragraph).toHaveAttribute('data-cut', 'true');
    expect(await linesInView(paragraph)).toBe(3);
    await expect(more(page)).toBeVisible();
    await expect(more(page)).toHaveText(hu('panel.note.more'));
    await expect(more(page)).toHaveAccessibleName(hu('panel.note.moreLabel'));
    await expect(more(page)).toHaveAttribute('href', `/person/${FATHER}`);
    // The long address breaks inside the panel instead of sticking out.
    const spill = await paragraph.evaluate((element) => element.scrollWidth - element.clientWidth);
    expect(spill).toBeLessThanOrEqual(0);

    await more(page).click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
    const block = pageNote(page);
    await expect(block).toBeFocused();
    await expect(block.locator('.note-text')).toContainText('a fa nem siet');
    // The whole note is in the window.
    const box = await block.boundingBox();
    const view = page.viewportSize()!;
    expect(box!.y).toBeGreaterThanOrEqual(0);
    expect(box!.y + box!.height).toBeLessThanOrEqual(view.height);

    // Back: the tree again, and the note is there at once (kept), then
    // checked with one fresh request (somebody may have changed it meanwhile).
    let asked = 0;
    page.on('request', (request) => {
      if (request.url().endsWith(`/api/people/${FATHER}`)) asked += 1;
    });
    await page.goBack();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    expect(await more(page).count()).toBe(1);
    await page.waitForTimeout(600);
    expect(asked).toBe(1);
  });

  test('"Tovább" with the keyboard; measured at A and A+ (hu and en)', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
    test.setTimeout(300_000);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, LONG);
    const results: unknown[] = [];
    for (const [lang, size] of [
      ['hu', 'normal'],
      ['hu', 'large'],
      ['en', 'normal'],
      ['en', 'large'],
    ] as const) {
      await member.client.ok('POST', '/api/me', { lang, textSize: size });
      await openTree(page, FATHER);
      await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
      await expect(more(page)).toBeVisible();
      await expect(more(page)).toHaveAccessibleName(text(lang, 'panel.note.moreLabel'));
      expect(text(lang, 'panel.note.moreLabel').startsWith(text(lang, 'panel.note.more'))).toBe(
        true,
      );
      await ready(page);
      const paragraph = panelNote(page).locator('.note-text');
      const lines = await linesInView(paragraph);
      // Three lines at A, two at A+.
      expect(lines).toBe(size === 'normal' ? 3 : 2);
      const textPx = await paragraph.evaluate((element) =>
        Number.parseFloat(getComputedStyle(element).fontSize),
      );
      expect(textPx).toBeGreaterThanOrEqual(18);
      const target = await more(page).boundingBox();
      expect(target!.height).toBeGreaterThanOrEqual(56);
      expect(target!.width).toBeGreaterThanOrEqual(56);
      await page.screenshot({
        path: join(OUT, 'screenshots', `note-panel-long-${lang}-${size}.desktop.png`),
        scale: 'css',
        animations: 'disabled',
      });
      const audit = await auditScreen(page, `panel long note ${lang} ${size}`);
      expect.soft(audit.problems, `${lang} ${size}`).toEqual([]);
      results.push({
        lang,
        size,
        lines,
        textPx,
        target: [Math.round(target!.width), Math.round(target!.height)],
        lowestContrast: audit.page.lowestContrast,
        smallestGap: audit.page.smallestGap,
        tabStops: audit.walk.stops,
        problems: audit.problems,
      });
    }
    save('note-panel-measured.desktop.json', results);

    // The keyboard: Tab reaches "Tovább", its ring shows, Enter opens the note.
    await member.client.ok('POST', '/api/me', { lang: 'hu', textSize: 'normal' });
    await openTree(page, FATHER);
    await expect(more(page)).toBeVisible();
    await panel(page).locator('a.who').focus();
    let reached = false;
    for (let i = 0; i < 10 && !reached; i++) {
      await page.keyboard.press('Tab');
      reached = await more(page).evaluate((element) => element === document.activeElement);
    }
    expect(reached, 'Tab reaches "Tovább"').toBe(true);
    const ring = await more(page).evaluate((element) => {
      const style = getComputedStyle(element);
      return { visible: element.matches(':focus-visible'), outline: style.outlineStyle };
    });
    expect(ring).toEqual({ visible: true, outline: 'solid' });
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
    await expect(pageNote(page)).toBeFocused();
  });

  test('"Tovább" comes and goes with the text size, measured, not guessed', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, THREE);
    await openTree(page, FATHER);
    const paragraph = panelNote(page).locator('.note-text');
    await expect(paragraph).toBeVisible();
    await expect(paragraph).toHaveAttribute('data-cut', 'false');
    await expect(more(page)).toHaveCount(0);
    // A+ through the switch, without a reload: three lines, the fourth cut.
    await page.getByRole('button', { name: hu('bar.textSize.large') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await expect(paragraph).toHaveAttribute('data-cut', 'true');
    await expect(more(page)).toBeVisible();
    await page.getByRole('button', { name: hu('bar.textSize.normal') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
    await expect(paragraph).toHaveAttribute('data-cut', 'false');
    await expect(more(page)).toHaveCount(0);
  });
});

test('text that looks like markup is shown as text and runs nothing', async ({
  page,
  site,
}, testInfo) => {
  const { member } = await signIn(site, page);
  await setNote(member, FATHER, MARKUP);
  expect(await serverNote(member, FATHER)).toBe(MARKUP);
  await openTree(page, FATHER);
  const blocks: Locator[] = [];
  if (isPhone(testInfo)) {
    await openSheet(page);
    blocks.push(pageNote(page));
  } else {
    await expect(panelNoteIn(page)).toBeVisible();
    blocks.push(panelNote(page));
    await page.goto(`/person/${FATHER}`);
    await expect(pageNote(page)).toBeVisible();
    await openTree(page, FATHER);
    await expect(panelNoteIn(page)).toBeVisible();
  }
  for (const block of blocks) {
    const paragraph = block.locator('.note-text');
    expect(await paragraph.evaluate((element) => element.textContent)).toBe(MARKUP);
    // Nothing inside but the text: no bold, no picture, no script, no link.
    expect(await paragraph.evaluate((element) => element.children.length)).toBe(0);
  }
  await page.waitForTimeout(300);
  expect(await page.evaluate(() => (window as { __pwned?: number }).__pwned)).toBeUndefined();
});

test.describe('quick presses and late answers', () => {
  test('the note of the person pressed before never stands under the next name', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, 'Az apa megjegyzése.');
    await setNote(member, ISTVAN, 'István megjegyzése.');
    // The father's details come late (1.5 s); István's at once.
    let held = 0;
    await page.route(`**/api/people/${FATHER}`, async (route: Route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      held += 1;
      await new Promise((resolve) => setTimeout(resolve, 1500));
      try {
        await route.continue();
      } catch {
        // the page moved on and the request is gone
      }
    });
    problems.allow(/^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/people\/I6$/);

    if (isPhone(testInfo)) {
      // The sheet of the father, and at once his son's from the chips.
      await page.goto(`/person/${FATHER}`);
      const late = page.waitForResponse(`**/api/people/${FATHER}`);
      await page.locator(`article.page .relatives a[data-person="${ISTVAN}"]`).click();
      await expect(page).toHaveURL(`${ORIGIN}/person/${ISTVAN}`);
      await expect(pageNote(page).locator('.note-text')).toHaveText('István megjegyzése.');
      await late;
      await page.waitForTimeout(300);
      await expect(pageNote(page).locator('.note-text')).toHaveText('István megjegyzése.');
      await expect(page.locator('main')).not.toContainText('Az apa megjegyzése.');
      return;
    }

    await openTree(page, HOME, '/');
    await settleTree(page);
    // Every frame of the panel from here on: whose it is and what note it shows.
    await page.evaluate(() => {
      const w = window as unknown as { __frames: [string, string | null][]; __rec: boolean };
      w.__frames = [];
      w.__rec = true;
      const loop = () => {
        const who = document.querySelector<HTMLElement>('aside.panel a.who')?.dataset.person ?? '';
        const note = document.querySelector('aside.panel [data-note] .note-text');
        w.__frames.push([who, note ? note.textContent : null]);
        if (w.__rec) requestAnimationFrame(loop);
      };
      requestAnimationFrame(loop);
    });
    const asked = page.waitForRequest(`**/api/people/${FATHER}`);
    await card(page, FATHER).click();
    await asked;
    // Pressed again before the father's answer is in: his son's chip in the panel.
    await panel(page).locator(`.scroll > .relatives a[data-person="${ISTVAN}"]`).click();
    await expect(focused(page)).toHaveAttribute('data-person', ISTVAN);
    await expect(panelNote(page).locator('.note-text')).toHaveText('István megjegyzése.');
    // The father's answer comes after István's.
    await page.waitForResponse(`**/api/people/${FATHER}`);
    await page.waitForTimeout(400);
    await expect(panelNote(page).locator('.note-text')).toHaveText('István megjegyzése.');
    const frames = await page.evaluate(() => {
      const w = window as unknown as { __frames: [string, string | null][]; __rec: boolean };
      w.__rec = false;
      return w.__frames;
    });
    const wrong = frames.filter(
      ([who, note]) =>
        (who === ISTVAN && note === 'Az apa megjegyzése.') ||
        (who === FATHER && note === 'István megjegyzése.') ||
        (who === HOME && note !== null && note.includes('megjegyzése')),
    );
    expect(wrong, 'frames with somebody else’s note').toEqual([]);
    expect(held).toBe(1);
    // Back on the father: his late answer was kept, so his note is there at once.
    await panel(page).locator(`.scroll > .relatives a[data-person="${FATHER}"]`).click();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(panelNote(page).locator('.note-text')).toHaveText('Az apa megjegyzése.');
    expect(held).toBe(1);
  });

  test('a failed answer shows no note and no new message', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, SHORT);
    problems.allow(/^net::ERR_FAILED GET https:\/\/[^/]+\/api\/people\/I6$/);
    problems.allow(/Failed to load resource: net::ERR_FAILED/);
    await page.route(`**/api/people/${FATHER}`, (route) =>
      route.request().method() === 'GET' ? route.abort('failed') : route.fallback(),
    );
    const failed = page.waitForEvent('requestfailed');
    await openTree(page, FATHER);
    await failed;
    await page.waitForTimeout(300);
    await expect(panelNote(page)).toHaveCount(0);
    await expect(panel(page).locator('[role="alert"], [role="status"]')).toHaveCount(0);
    await expect(panel(page).locator('p.change')).toHaveCount(0);
  });
});

test('the relatives move at most once, and not at all when the note is known', async ({
  page,
  site,
}, testInfo) => {
  test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
  const { member } = await signIn(site, page);
  await setNote(member, FATHER, SHORT);
  await openTree(page, HOME, '/');
  await ready(page);

  /** Presses somebody and records the top of the panel's first chip in every frame for `wait` ms. */
  const press = async (id: string, where: Locator, wait = 1500) => {
    await page.evaluate(() => {
      const w = window as unknown as {
        __tops: [string, number | null, string | null][];
        __rec: boolean;
        __shift: number;
        __shifts?: PerformanceObserver;
      };
      w.__tops = [];
      w.__rec = true;
      w.__shift = 0;
      // Layout shifts of the whole page (the tree's glide is a transform, not counted).
      w.__shifts?.disconnect();
      w.__shifts = new PerformanceObserver((list) => {
        for (const entry of list.getEntries() as unknown as { value: number }[]) {
          w.__shift += entry.value;
        }
      });
      w.__shifts.observe({ type: 'layout-shift' });
      const loop = () => {
        const who = document.querySelector<HTMLElement>('aside.panel a.who')?.dataset.person ?? '';
        const chip = document.querySelector('aside.panel .relatives li');
        const note = document.querySelector<HTMLElement>('aside.panel [data-note]');
        w.__tops.push([
          who,
          chip ? Math.round(chip.getBoundingClientRect().top) : null,
          note?.dataset.state ?? null,
        ]);
        if (w.__rec) requestAnimationFrame(loop);
      };
      requestAnimationFrame(loop);
    });
    await where.click();
    await expect(focused(page)).toHaveAttribute('data-person', id);
    await page.waitForTimeout(wait);
    return page.evaluate((person) => {
      const w = window as unknown as {
        __tops: [string, number | null, string | null][];
        __rec: boolean;
        __shift: number;
      };
      w.__rec = false;
      const mine = w.__tops.filter(([who]) => who === person);
      const tops = mine.map(([, top]) => top);
      const moves = tops.filter((top, i) => i > 0 && top !== tops[i - 1]).length;
      return {
        frames: tops.length,
        loadingFrames: mine.filter(([, , state]) => state === 'loading').length,
        moves,
        first: tops[0],
        last: tops.at(-1),
        layoutShift: Math.round(w.__shift * 10_000) / 10_000,
      };
    }, id);
  };

  const chip = (id: string) => panel(page).locator(`.scroll > .relatives a[data-person="${id}"]`);
  // The first time the father's note comes late (1.2 s, long after the
  // glide): the tree said he has one, so its room is kept from the first frame.
  let slow = true;
  await page.route(`**/api/people/${FATHER}`, async (route: Route) => {
    if (route.request().method() === 'GET' && slow) {
      slow = false;
      await new Promise((resolve) => setTimeout(resolve, 1200));
    }
    await route.fallback();
  });
  const first = await press(FATHER, card(page, FATHER), 2200);
  await expect(panelNote(page).locator('.note-text')).toHaveText(SHORT);
  const noNote = await press(ISTVAN, chip(ISTVAN));
  const again = await press(FATHER, chip(FATHER));
  save('note-panel-shift.desktop.json', { firstTime: first, withoutNote: noNote, again });
  expect(first.loadingFrames, 'the room is kept while the text is on its way').toBeGreaterThan(0);
  expect(first.moves, 'the first time, the text 1.2 s late: nothing moves').toBe(0);
  expect(noNote.moves, 'a person without a note: nothing moves').toBe(0);
  expect(again.moves, 'the note is known: it is there in the first frame').toBe(0);
});

test('the relatives stay under a resting pointer when a late note comes', async ({
  page,
  site,
}, testInfo) => {
  test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
  const { member } = await signIn(site, page);
  await setNote(member, FATHER, LONG);
  await openTree(page, HOME, '/');
  await ready(page);
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(`**/api/people/${FATHER}`, async (route: Route) => {
    if (route.request().method() === 'GET') await held;
    await route.fallback();
  });
  await card(page, FATHER).click();
  await expect(focused(page)).toHaveAttribute('data-person', FATHER);
  await settleTree(page);
  await expect(panelNote(page)).toHaveAttribute('data-state', 'loading');
  // The pointer rests on the first relative while the note is on its way.
  const chip = panel(page).locator('.scroll > .relatives a[data-person]').first();
  const target = await chip.getAttribute('data-person');
  const box = (await chip.boundingBox())!;
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  release();
  await expect(panelNote(page)).toHaveAttribute('data-state', 'loaded');
  await expect(more(page)).toBeVisible();
  const under = await page.evaluate(
    ([px, py]) =>
      document.elementFromPoint(px!, py!)?.closest<HTMLElement>('a[data-person]')?.dataset.person,
    [x, y],
  );
  expect(under, 'the same relative is under the pointer').toBe(target);
  expect((await chip.boundingBox())!.y).toBe(box.y);
  await page.mouse.click(x, y);
  await expect(focused(page)).toHaveAttribute('data-person', target!);
});

test.describe('the panel stays current', () => {
  test('after the edit form, its undo and a change by another member', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(120_000);
    const phone = isPhone(testInfo);
    const { member, admin } = await signIn(site, page);
    await setNote(member, FATHER, 'Régi megjegyzés.');
    const note = () =>
      phone ? pageNote(page).locator('.note-text') : panelNote(page).locator('.note-text');
    if (phone) {
      await page.goto(`/person/${FATHER}`);
    } else {
      await openTree(page, FATHER);
    }
    await expect(note()).toHaveText('Régi megjegyzés.');

    // The edit form.
    await page.locator('[data-action="edit"]:visible').first().click();
    const form = page.locator('form.edit');
    await expect(form).toHaveAttribute('data-stage', 'ready');
    await form
      .locator('[data-field="note"]')
      .getByLabel(hu('edit.note'), { exact: true })
      .fill('Új megjegyzés.\nMásodik sor.');
    await page.locator('[data-action="save"]').click();
    await expect(page).toHaveURL(`${ORIGIN}/${phone ? 'person' : 'tree'}/${FATHER}`);
    expect(await serverNote(member, FATHER)).toBe('Új megjegyzés.\nMásodik sor.');
    await expect(note()).toHaveText('Új megjegyzés.\nMásodik sor.');

    // Taken back, through the question.
    await pressUndo(page, page.locator('.saved').getByRole('button', { name: hu('action.undo') }));
    await expect.poll(() => serverNote(member, FATHER)).toBe('Régi megjegyzés.');
    await expect(note()).toHaveText('Régi megjegyzés.');

    // Another member of the family changes it; this tab looks again when it is shown.
    await setNote(admin, FATHER, 'Valaki más írta.');
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect(note()).toHaveText('Valaki más írta.');
  });
});

test.describe('a change by another member reaches the panel on the next press', () => {
  test('changed, then deleted, while the tree copy is not refreshed', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
    const { member, admin } = await signIn(site, page);
    await setNote(member, FATHER, 'Első változat.');
    await openTree(page, FATHER);
    const text = panelNote(page).locator('.note-text');
    const change = panel(page).locator('p.change');
    await expect(text).toHaveText('Első változat.');
    await expect(change).toContainText(hu('person.lastChange.you'));
    const ownSeq = await change.getAttribute('data-change');

    // Somebody else changes it; this tab's tree is not told (no poll, no visibility change).
    await setNote(admin, FATHER, 'Második változat, másik családtag írta.');
    const chip = (id: string) => panel(page).locator(`.scroll > .relatives a[data-person="${id}"]`);
    await chip(ISTVAN).click();
    await expect(focused(page)).toHaveAttribute('data-person', ISTVAN);
    await chip(FATHER).click();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(text).toHaveText('Második változat, másik családtag írta.');
    await expect(change).not.toHaveAttribute('data-change', ownSeq!);
    await expect(change).not.toContainText(hu('person.lastChange.you'));
    await expect(change.getByRole('button')).toHaveCount(0);

    // The person page and back: the same, fresh at once.
    await panel(page).locator('a.who').click();
    await expect(pageNote(page).locator('.note-text')).toHaveText(
      'Második változat, másik családtag írta.',
    );
    await page.goBack();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(text).toHaveText('Második változat, másik családtag írta.');

    // Deleted by the other member: gone after the next press, heading and all.
    await setNote(admin, FATHER, '');
    await chip(ISTVAN).click();
    await expect(focused(page)).toHaveAttribute('data-person', ISTVAN);
    await chip(FATHER).click();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(panelNote(page)).toHaveCount(0);
    await expect(panel(page)).not.toContainText('változat');
  });
});

test.describe('a low panel at A+', () => {
  for (const [width, height] of [
    [1280, 800],
    [1024, 768],
  ] as const) {
    test(`"Tovább" whole and the relatives named below (${width}x${height})`, async ({
      page,
      site,
    }, testInfo) => {
      test.skip(isPhone(testInfo), 'the side panel is on a wide screen');
      await page.setViewportSize({ width, height });
      const { member } = await signIn(site, page, 'hu', 'large');
      await setNote(member, FATHER, LONG);
      await openTree(page, FATHER);
      await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
      await expect(more(page)).toBeVisible();
      await ready(page);
      const found = await page.evaluate(() => {
        const box = (selector: string) => {
          const element = document.querySelector(selector);
          if (!element) return null;
          const { top, bottom } = element.getBoundingClientRect();
          return { top: Math.round(top), bottom: Math.round(bottom) };
        };
        return {
          panel: box('aside.panel .scroll'),
          more: box('aside.panel [data-action="note-more"]'),
          chip: box('aside.panel .scroll > .relatives li'),
          below: box('aside.panel .below'),
          belowText: document.querySelector('aside.panel .below')?.textContent ?? '',
        };
      });
      save(`note-panel-low-${width}x${height}.desktop.json`, found);
      const floor = found.below ? found.below.top : found.panel!.bottom;
      expect(found.more!.bottom, '"Tovább" whole, above the foot').toBeLessThanOrEqual(floor);
      if (found.chip!.bottom > floor) {
        // The first relative is below the edge: the foot says so.
        expect(found.below, '"Lejjebb: …" in view').not.toBeNull();
        expect(found.belowText).toContain(hu('panel.below'));
        expect(found.below!.bottom).toBeLessThanOrEqual(found.panel!.bottom);
      }
      await page.screenshot({
        path: join(OUT, 'screenshots', `note-panel-low-${width}x${height}.desktop.png`),
        scale: 'css',
        animations: 'disabled',
      });
      await expectComfortable(page);
      // Scrolled to the end: the line goes once every group is in view.
      await panel(page)
        .locator('.scroll')
        .evaluate((element) => {
          element.scrollTop = element.scrollHeight;
        });
      await expect(panel(page).locator('.below')).toHaveCount(0);
    });
  }
});

test.describe('the phone sheet', () => {
  test('the note is in view when the sheet opens (A and A+)', async ({ page, site }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the sheet is on a phone');
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, SHORT);
    for (const size of ['normal', 'large'] as const) {
      await member.client.ok('POST', '/api/me', { lang: 'hu', textSize: size });
      await openTree(page, FATHER);
      await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
      await openSheet(page);
      await ready(page);
      const where = await page.evaluate(() => {
        const box = (selector: string) =>
          document.querySelector(selector)?.getBoundingClientRect() ?? null;
        return {
          view: window.innerHeight,
          heading: box('article.page [data-note] .label')?.bottom ?? null,
          text: box('article.page [data-note] .note-text')?.top ?? null,
          facts: box('article.page dl.facts')?.bottom ?? null,
          links: box('article.page .links')?.top ?? null,
        };
      });
      save(`note-panel-sheet-${size}.phone.json`, where);
      // Under the dates, before the buttons, and in the first screen.
      expect(where.heading!).toBeGreaterThan(where.facts!);
      expect(where.links!).toBeGreaterThan(where.text!);
      expect(where.text! + 20, `${size}: the first line of the note in view`).toBeLessThanOrEqual(
        where.view,
      );
      await expectComfortable(page);
    }
  });

  test('a 300-letter word or a long address wraps, nothing scrolls sideways', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the sheet is on a phone');
    const { member } = await signIn(site, page);
    for (const note of [
      `Hosszú${'a'.repeat(300)}szó.`,
      `https://példa.hu/${'leveltar'.repeat(10)}`,
      '<a href="javascript:window.__pwned=4">kattints</a>',
    ]) {
      await setNote(member, FATHER, note);
      await openTree(page, FATHER);
      await openSheet(page);
      await expect(pageNote(page).locator('.note-text')).toHaveText(note);
      const wide = await page.evaluate(() => [
        document.documentElement.scrollWidth,
        document.documentElement.clientWidth,
      ]);
      expect(wide[0], `no sideways scrolling: ${note.slice(0, 20)}`).toBeLessThanOrEqual(wide[1]!);
      await ready(page);
      await expectComfortable(page);
    }
  });
});

test('a viewer sees the note where an editor does', async ({ page, site }, testInfo) => {
  const admin = await site.bootstrapAdmin();
  await setNote(admin, FATHER, SHORT);
  const viewer = await site.member(admin, {
    name: 'Kerekes Ilona',
    person: HOME,
    role: 'viewer',
    lang: 'hu',
  });
  await site.signIn(page.context(), viewer);
  await openTree(page, FATHER);
  if (isPhone(testInfo)) {
    await openSheet(page);
    await expect(page.locator('[data-action="edit"]')).toHaveCount(0);
    expect(await shownLines(pageNote(page).locator('.note-text'))).toEqual(SHORT.split('\n'));
  } else {
    await expect(panel(page).locator('[data-action="edit"]')).toHaveCount(0);
    await expect(panelNoteIn(page)).toBeVisible();
    expect(await shownLines(panelNote(page).locator('.note-text'))).toEqual(SHORT.split('\n'));
    const note = await panelNote(page).boundingBox();
    const relatives = await panel(page).locator('.scroll > .relatives').boundingBox();
    expect(relatives!.y).toBeGreaterThanOrEqual(note!.y + note!.height - 1);
  }
  await ready(page);
  await expectComfortable(page);
});

// --- with "Mindenki a fán" on (the note and the whole map together) ------------------

test.describe('with "Mindenki a fán" on', () => {
  /** Turns the whole map on (in the "Nézet" sheet on a phone) and waits until it rests. */
  async function wholeOn(page: Page): Promise<number> {
    await openViewSheet(page);
    await pressEveryone(page, true);
    await closeViewSheet(page);
    await settleView(page);
    const runs = await wholeRuns(page);
    expect(runs, 'the whole map is shown').not.toBeNull();
    return runs!;
  }

  /** Presses a person's card on the map, as a finger would (the keyboard if it is not in view). */
  async function pressCard(page: Page, id: string): Promise<void> {
    const shown = (await cardsOnScreen(page)).find((c) => c.kind === 'card' && c.id === id);
    if (shown?.inView) {
      await page.mouse.click((shown.left + shown.right) / 2, (shown.top + shown.bottom) / 2);
    } else {
      await card(page, id).focus();
      await settleView(page);
      await card(page, id).press('Enter');
    }
    await expect(focused(page)).toHaveAttribute('data-person', id);
    await settleView(page);
  }

  /** The switch is still ticked: in the bar, or (phone) the word on the closed "Nézet". */
  async function stillOn(page: Page, phone: boolean): Promise<void> {
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    if (phone) await expect(viewButton(page)).toContainText(hu('tree.everyone.mark'));
    else await expect(everyoneBox(page)).toBeChecked();
  }

  test('a press shows the note as in the usual view; "Tovább" and back keep the map', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(180_000);
    const phone = isPhone(testInfo);
    const { member } = await signIn(site, page);
    await setNote(member, FATHER, LONG);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await ready(page);
    const runs = await wholeOn(page);

    // The home person's own note (from the file) is in the panel with the map on.
    if (!phone) {
      await expect(panelNoteIn(page).locator('.note-text')).toContainText('Kitalált személy');
    }

    // A press on a person with a note: the panel (the peek bar on a phone)
    // follows, the note comes, and nothing is laid out again (promise 2).
    await pressCard(page, FATHER);
    expect(await wholeRuns(page), 'a press lays nothing out').toBe(runs);
    const atFather = await focusRect(page);
    if (phone) {
      await expect(page.locator('a.peek')).toContainText('János');
      await expect(page.locator('a.peek')).not.toContainText('Asztalosmester');
      // The sheet opens over the whole map, with the whole note.
      await openSheet(page);
      await expect(pageNote(page).locator('.note-text')).toContainText('a fa nem siet');
      await page.getByRole('link', { name: hu('person.close') }).click();
    } else {
      const paragraph = panelNoteIn(page).locator('.note-text');
      await expect(paragraph).toHaveAttribute('data-cut', 'true');
      expect(await linesInView(paragraph)).toBe(3);
      await expect(panelNote(page).getByRole('heading', { level: 3 })).toHaveText(
        hu('person.note'),
      );
      expect(await wholeRuns(page), 'the note lays nothing out').toBe(runs);
      // "Tovább": the person page at the note; "Előző" back to the map.
      await more(page).click();
      await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
      await expect(pageNote(page)).toBeFocused();
      await page.getByRole('button', { name: hu('bar.back'), exact: true }).click();
    }
    await expect(page).toHaveURL(`${ORIGIN}/tree/${FATHER}`);
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await stillOn(page, phone);
    await settleView(page);
    const back = await focusRect(page);
    expect(
      Math.abs(back.left - atFather.left) <= 1 && Math.abs(back.top - atFather.top) <= 1,
      `the same person centred where the press left them: ${JSON.stringify(atFather)} -> ${JSON.stringify(back)}`,
    ).toBe(true);
    if (!phone) await expect(panelNoteIn(page)).toBeVisible();

    // A person without a note: no heading, no room.
    const other = (await cardsOnScreen(page)).find(
      (c) => c.kind === 'card' && c.inView && c.id !== FATHER && c.id !== HOME,
    );
    if (!other) throw new Error('no card without a note in view');
    const before = await wholeRuns(page);
    await pressCard(page, other.id);
    expect(await wholeRuns(page)).toBe(before);
    if (phone) {
      await openSheet(page);
      await expect(pageNote(page)).toHaveCount(0);
      await page.getByRole('link', { name: hu('person.close') }).click();
      await stillOn(page, phone);
    } else {
      await page.waitForLoadState('networkidle');
      await expect(panelNote(page)).toHaveCount(0);
      await expect(panel(page)).not.toContainText(hu('person.note'));
    }
    await ready(page);
    await expectComfortable(page);
  });

  test('an edit of the note shows the new text, and the centred card stays put', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(180_000);
    const phone = isPhone(testInfo);
    const { member, admin } = await signIn(site, page);
    await setNote(member, FATHER, 'Régi megjegyzés.');
    await openTree(page, FATHER);
    await ready(page);
    await wholeOn(page);
    let at = await focusRect(page);
    const note = () =>
      phone ? pageNote(page).locator('.note-text') : panelNoteIn(page).locator('.note-text');
    const samePlace = async (what: string): Promise<void> => {
      await settleView(page);
      const now = await focusRect(page);
      expect(
        Math.abs(now.left - at.left) <= 1 && Math.abs(now.top - at.top) <= 1,
        `${what}: ${JSON.stringify(at)} -> ${JSON.stringify(now)}`,
      ).toBe(true);
    };
    if (!phone) await expect(note()).toHaveText('Régi megjegyzés.');

    // The edit form (from the panel; on a phone from the sheet).
    if (phone) await openSheet(page);
    await page.locator('[data-action="edit"]:visible').first().click();
    const form = page.locator('form.edit');
    await expect(form).toHaveAttribute('data-stage', 'ready');
    await form
      .locator('[data-field="note"]')
      .getByLabel(hu('edit.note'), { exact: true })
      .fill('Új megjegyzés.\nMásodik sor.');
    await page.locator('[data-action="save"]').click();
    await expect(page).toHaveURL(`${ORIGIN}/${phone ? 'person' : 'tree'}/${FATHER}`);
    await expect(note()).toHaveText('Új megjegyzés.\nMásodik sor.');
    if (phone) await page.getByRole('link', { name: hu('person.close') }).click();
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await stillOn(page, phone);
    // Back from the form the map is shown anew (with the "Mentve" bar above
    // it, so the tree is lower): the card is at its "Középre" place.
    await settleView(page);
    const world = () => page.locator('.tree[data-focus] .world').getAttribute('transform');
    const placed = await world();
    await press(page, '.zoom-centre');
    await settleView(page);
    expect(await world(), 'after the edit form the card is where "Középre" puts it').toBe(placed);
    at = await focusRect(page);

    // Another member changes it while the map is in front of us: the tree
    // comes again (a new map is laid out), the centred card does not move.
    const runs = await wholeRuns(page);
    await setNote(admin, FATHER, 'Valaki más írta.');
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect.poll(() => wholeRuns(page)).toBe(runs! + 1);
    await stillOn(page, phone);
    await samePlace('after a change by another member');
    if (phone) {
      await openSheet(page);
      await expect(note()).toHaveText('Valaki más írta.');
    } else {
      await expect(note()).toHaveText('Valaki más írta.');
    }
  });
});
