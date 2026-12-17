// "Mindenki a fán" (everybody on one map), walked through the way the
// family will use it, as a viewer and as an editor, in three windows
// (1280x800 and 1024x768 on the desktop project, 390x844 on the phone),
// at A and A+, in Hungarian and in English:
//
//   - the switch turned on from the usual view of several people: somebody
//     with brothers, sisters and children (the home person), an in-law
//     (on the small tree one whose parents are far away, so that she stands
//     under them as a "máshol a fán" card; on the 2,000-person tree one whose
//     parents stand beside the couple), the twelve-child family, the
//     person whose great-grandparents are in the usual view twice, and (on
//     the 2,000-person tree) a person of a separate branch; each time the
//     centred card keeps its place (P1; P1-P4 are the four promises listed
//     in whole-tree.spec.ts) and nobody is shown twice;
//   - the map moved by dragging, by the edge buttons, by "−", "+",
//     "Képernyőre igazítás" and "Középre", and by the keyboard (Tab
//     through the cards, Enter on a card and on an edge button);
//   - cards pressed (the map is not laid out again, P2);
//   - Keresés while the view is on: where one lands;
//   - the person page and back with Előző;
//   - an editor adds a relative while the view is on, and takes it back
//     through the "Biztosan visszavonja?" question;
//   - a "máshol a fán" card and where it leads (2,000-person tree);
//   - the switch turned off again.
// Every state is measured with the site's own helpers (support/measure.ts):
// text of at least 18 px (names at least 16 px at the smallest zoom), contrast
// of 7:1, targets of 56 px at least 8 px apart, no page wider than the
// window, a visible focus at every Tab stop, words beside every icon.
//
// And "everyone is there": the whole map of both sample trees is dragged
// past the window from one corner to the other, and the people whose cards
// were seen are exactly the people of the server's tree, each on one card
// that never moves (a "máshol a fán" card is the only other place a name
// may appear).
import type { Page, TestInfo } from '@playwright/test';
import type { Role, TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import type { ViewModel } from '../src/lib/tree/model';
import { expect, screenshot, test, type Site } from './support/app';
import { auditScreen } from './support/measure';
import {
  cardsOnScreen,
  closeViewSheet,
  edgeButton,
  everyoneBox,
  everyoneLabel,
  focusRect,
  isPhone,
  openViewSheet,
  press,
  pressEveryone,
  settleView,
  treeView,
  wholeRuns,
} from './support/tree';
import { text } from './support/texts';
import { pressUndo } from './support/undo';
import { HOME, focused, ready } from './support/walk';

/** The small sample tree (testdata/fixtures/small.viewmodel.json), invented people. */
const SMALL = {
  /** Kovács Zoltán: two brothers and sisters, three children (the home person). */
  home: HOME,
  /**
   * Gyurkó Mária: married into the Kovács family. Her parents (Gyurkó Lajos,
   * with his three wives, and Fehér Ilona) are a long way off on the map, so
   * she stands under them as a "máshol a fán" card (a couple hangs under the
   * first recorded partner's parents).
   */
  inLaw: 'I24',
  inLawParents: ['I20', 'I23'],
  /** Kovács István (1912): twelve children. */
  twelve: 'I1',
  /** Szentgyörgyvölgyi-Nagy Zsombor: Kovács István (1912) is his great-grandfather twice. */
  twiceRelated: 'I19',
  twiceAncestor: 'I1',
  /** Gyurkó Dezső: found with Keresés. */
  searched: { id: 'I26', hu: 'Gyurkó Dezső', en: 'Dezső Gyurkó' },
} as const;

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;

interface Walker {
  role: Role;
  lang: Lang;
  size: TextSize;
}

/** Each window: the role, language and text size of each walk (every pair of A/A+ and hu/en, both roles). */
const WALKERS: readonly Walker[] = [
  { role: 'viewer', lang: 'hu', size: 'normal' },
  { role: 'viewer', lang: 'en', size: 'large' },
  { role: 'editor', lang: 'hu', size: 'large' },
  { role: 'editor', lang: 'en', size: 'normal' },
];

async function signInAs(site: Site, page: Page, walker: Walker) {
  const admin = await site.bootstrapAdmin();
  const member = await site.member(admin, {
    name: 'Kovács Zoltán',
    person: HOME,
    lang: walker.lang,
    textSize: walker.size,
    role: walker.role,
  });
  await site.signIn(page.context(), member);
  const tree = await admin.client.ok<ViewModel>('GET', '/api/tree');
  return { admin, member, tree };
}

/** The window of a walk: the project's, or 1024x768 for the narrower desktop. */
function windowName(page: Page): string {
  const size = page.viewportSize();
  return `${size?.width ?? 0}x${size?.height ?? 0}`;
}

function near(a: number, b: number, tolerance = 1): boolean {
  return Math.abs(a - b) <= tolerance;
}

async function expectSameRect(
  page: Page,
  before: Awaited<ReturnType<typeof focusRect>>,
  what: string,
) {
  const after = await focusRect(page);
  const same =
    near(before.left, after.left) &&
    near(before.top, after.top) &&
    near(before.width, after.width) &&
    near(before.height, after.height);
  expect(same, `${what}: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`).toBe(true);
}

/** The smallest name on the tree as it is drawn now, in px on the screen. */
async function smallestName(page: Page): Promise<number> {
  return page.evaluate(() => {
    const view = document.querySelector('.tree[data-focus]');
    const stage = view?.querySelector('.stage')?.getBoundingClientRect();
    const k = Number(view?.getAttribute('data-scale'));
    let min = Infinity;
    for (const name of view?.querySelectorAll('.cards text.name') ?? []) {
      const r = name.getBoundingClientRect();
      if (!stage || r.right < stage.left || r.left > stage.right) continue;
      if (r.bottom < stage.top || r.top > stage.bottom) continue;
      min = Math.min(min, Number(name.getAttribute('font-size')) * k);
    }
    return min;
  });
}

/**
 * Every comfort rule of a screen, measured on the page as it is now
 * (support/measure.ts), with a picture of it; a Tab walk when `walk`.
 */
async function measure(
  page: Page,
  testInfo: TestInfo,
  label: string,
  state: string,
  walk = false,
): Promise<void> {
  await ready(page);
  await screenshot(page, testInfo, `walk-${label}-${state}`);
  // A card reached with Tab glides into the window in 500 ms; the walk looks
  // at each stop after two frames, so it is made under reduced motion (the
  // view jumps), as the other audits of the tree do.
  const reduced = await page.evaluate(
    () => window.matchMedia('(prefers-reduced-motion: reduce)').matches,
  );
  if (walk) await page.emulateMedia({ reducedMotion: 'reduce' });
  const audit = await auditScreen(page, `${label} ${state}`, { walk, maxStops: 45 });
  if (walk && !reduced) await page.emulateMedia({ reducedMotion: 'no-preference' });
  expect.soft(audit.problems, `${label}: ${state}`).toEqual([]);
  const wide = await page.evaluate(() => ({
    scroll: document.documentElement.scrollWidth,
    client: document.documentElement.clientWidth,
  }));
  expect
    .soft(wide.scroll, `${label}: ${state}: no sideways scrolling`)
    .toBeLessThanOrEqual(wide.client);
  if ((await treeView(page).count()) > 0 && (await treeView(page).isVisible())) {
    // Names at the zoom the view is at now (reading zoom unless told).
    const k = Number(await treeView(page).getAttribute('data-scale'));
    const smallest = await smallestName(page);
    if (Number.isFinite(smallest)) {
      expect
        .soft(smallest, `${label}: ${state}: names at zoom ${k}`)
        .toBeGreaterThanOrEqual(k >= 1 ? 17.99 : 15.99);
    }
  }
}

/** The centred card is in the window and the URL says who it is. */
async function expectCentredOn(page: Page, id: string): Promise<void> {
  await expect(focused(page)).toHaveAttribute('data-person', id);
  await settleView(page);
  const card = (await cardsOnScreen(page)).find((c) => c.focus);
  expect(card?.inView, `${id} is in view`).toBe(true);
}

/** Turns the switch on (or off) from the view that is shown, checking P1. */
async function switchTo(page: Page, on: boolean, what: string): Promise<void> {
  await openViewSheet(page);
  await settleView(page);
  const before = await focusRect(page);
  await pressEveryone(page, on);
  await settleView(page);
  await expectSameRect(page, before, `P1, ${what}`);
  await closeViewSheet(page);
  await settleView(page);
}

/** "Középre" ends where the view of that card at rest is. */
async function homeTransform(page: Page): Promise<string> {
  await press(page, '.zoom-centre');
  await settleView(page);
  return (await treeView(page).locator('.world').getAttribute('transform')) ?? '';
}

async function walkSmall(page: Page, site: Site, testInfo: TestInfo, walker: Walker) {
  const phone = isPhone(testInfo);
  const say: Say = (key, values = {}) => text(walker.lang, key, values);
  const label = `${windowName(page)}-${walker.role}-${walker.lang}-${walker.size}`;
  const { member, tree } = await signInAs(site, page, walker);
  const people = tree.persons.length;

  // 1. The home person: brothers, sisters and children. The switch is off.
  await page.goto('/');
  await expectCentredOn(page, SMALL.home);
  await ready(page);
  await openViewSheet(page);
  await expect(everyoneBox(page)).not.toBeChecked();
  await expect(everyoneLabel(page)).toHaveText(say('tree.everyone'));
  await closeViewSheet(page);
  await switchTo(page, true, 'on at the home person');
  await expect(page.locator('.tree[data-focus] .whole-note')).toHaveText(
    say('tree.everyone.shown', { n: people }),
  );
  const runs = await wholeRuns(page);
  expect(runs).toBe(1);
  // Nobody twice, and no "2×" mark on the whole map.
  await expect(page.locator('.tree[data-focus] .cards .twice')).toHaveCount(0);
  await measure(page, testInfo, label, '01-on-home', true);

  // 2. Moving it: a drag, the edge buttons, the zoom buttons, the keyboard.
  const world = treeView(page).locator('.world');
  const at = async () => (await world.getAttribute('transform')) ?? '';
  const stage = (await page.locator('.tree[data-focus] .stage').boundingBox())!;
  const start = await at();
  await page.mouse.move(stage.x + stage.width * 0.75, stage.y + stage.height * 0.5);
  await page.mouse.down();
  for (let i = 1; i <= 10; i++) {
    await page.mouse.move(stage.x + stage.width * (0.75 - i * 0.03), stage.y + stage.height * 0.45);
  }
  await page.mouse.up();
  await settleView(page);
  expect(await at(), 'a drag moves the map').not.toBe(start);
  expect(await wholeRuns(page), 'dragging lays nothing out').toBe(runs);
  for (const side of ['right', 'down', 'left', 'up'] as const) {
    const button = edgeButton(page, side);
    if (await button.isDisabled()) continue;
    await expect(button).toHaveText(say(`tree.edge.${side}`));
    const before = await at();
    await button.click();
    await settleView(page);
    expect(await at(), `"${say(`tree.edge.${side}`)}" moves the map`).not.toBe(before);
  }
  await measure(page, testInfo, label, '02-moved');
  // The keyboard: Enter on an edge button, Tab through the cards (each is
  // brought whole into the window), Enter on a card.
  const keyboardEdge = (await edgeButton(page, 'left').isDisabled())
    ? edgeButton(page, 'right')
    : edgeButton(page, 'left');
  const beforeKey = await at();
  await keyboardEdge.focus();
  await page.keyboard.press('Enter');
  await settleView(page);
  expect(await at(), 'Enter on an edge button moves the map').not.toBe(beforeKey);
  await homeTransform(page);
  const tabbed: string[] = [];
  await page.locator('.tree[data-focus] .cards a.card').first().focus();
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press('Tab');
    await settleView(page);
    const stop = await page.evaluate(() => {
      const active = document.activeElement;
      if (!active?.matches('.tree[data-focus] .cards a')) return null;
      const r = active.getBoundingClientRect();
      const s = active.closest('.tree')!.querySelector('.stage')!.getBoundingClientRect();
      return {
        id: active.getAttribute('data-person') ?? active.getAttribute('data-reference') ?? '',
        inside:
          r.left >= s.left - 0.5 &&
          r.right <= s.right + 0.5 &&
          r.top >= s.top - 0.5 &&
          r.bottom <= s.bottom + 0.5,
        ring: getComputedStyle(active.querySelector('.frame')!).strokeDasharray,
      };
    });
    if (!stop) break;
    tabbed.push(stop.id);
    expect(stop.inside, `Tab to ${stop.id}: the whole card is in the window`).toBe(true);
    expect(stop.ring, `Tab to ${stop.id}: a visible focus`).not.toBe('none');
  }
  expect(tabbed.length, 'Tab goes through the cards').toBeGreaterThan(2);
  const keyed = tabbed.at(-1)!;
  await page.keyboard.press('Enter');
  await expectCentredOn(page, keyed);
  expect(await wholeRuns(page), 'Enter on a card lays nothing out').toBe(runs);
  await measure(page, testInfo, label, '03-keyboard');
  // "−" to the smallest zoom: names stay at 16 px at least (P3); "Képernyőre
  // igazítás"; "Középre" brings the centred card back to its place.
  for (let i = 0; i < 8; i++) {
    await press(page, '.zoom-out');
    await settleView(page);
  }
  expect(await smallestName(page), 'P3: names at the smallest zoom').toBeGreaterThanOrEqual(15.99);
  await measure(page, testInfo, label, '04-smallest-zoom');
  await press(page, '.zoom-fit');
  await settleView(page);
  expect(await smallestName(page), 'P3: names with "Képernyőre igazítás"').toBeGreaterThanOrEqual(
    15.99,
  );
  await measure(page, testInfo, label, '05-fit');
  await press(page, '.zoom-in');
  await settleView(page);
  await homeTransform(page);
  await expectCentredOn(page, keyed);

  // 3. A press on a card: the address, the panel and the heading follow; the
  // map is not laid out again (P2).
  await press(page, '.zoom-centre');
  await settleView(page);
  const shown = await cardsOnScreen(page);
  const target = shown.find((c) => c.kind === 'card' && !c.focus && c.inView);
  if (!target) throw new Error('no other card in view');
  const places = new Map(shown.map((c) => [`${c.kind}:${c.id}`, c.place]));
  await page.mouse.click((target.left + target.right) / 2, (target.top + target.bottom) / 2);
  await expectCentredOn(page, target.id);
  expect(new URL(page.url()).pathname).toBe(`/tree/${target.id}`);
  expect(await wholeRuns(page), 'P2: a press lays nothing out').toBe(runs);
  for (const c of await cardsOnScreen(page)) {
    const before = places.get(`${c.kind}:${c.id}`);
    if (before !== undefined) expect(c.place, `${c.id} stays on the map`).toBe(before);
  }
  await measure(page, testInfo, label, '06-pressed');

  // 4. Keresés while the view is on: the chosen person is centred on the map.
  await page.goto('/search');
  await page.getByLabel(say('search.label')).fill(SMALL.searched[walker.lang]);
  await expect(page.locator('.list a.row').first()).toBeVisible();
  await measure(page, testInfo, label, '07-search');
  await page.locator('.list a.row').first().click();
  await expect(page).toHaveURL(new RegExp(`/tree/${SMALL.searched.id}$`));
  await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
  await expectCentredOn(page, SMALL.searched.id);
  await ready(page);
  // It lands where "Középre" would put it.
  const landed = (await world.getAttribute('transform')) ?? '';
  expect(await homeTransform(page), 'Keresés lands at the "Középre" place').toBe(landed);
  await measure(page, testInfo, label, '08-found', true);

  // 5. The person page and back (Előző on a desktop; the phone's person
  // page has "Bezárás" in place of the top bar): the whole map, the same person.
  const open = phone ? page.locator('a.peek') : page.locator('aside.panel a.who');
  await open.click();
  await expect(page).toHaveURL(new RegExp(`/person/${SMALL.searched.id}$`));
  await expect(page.locator('main h1').first()).toBeVisible();
  await page.waitForLoadState('networkidle');
  if (phone) await page.getByRole('link', { name: say('person.close'), exact: true }).click();
  else await page.getByRole('button', { name: say('bar.back'), exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/tree/${SMALL.searched.id}$`));
  await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
  await expectCentredOn(page, SMALL.searched.id);
  await measure(page, testInfo, label, '09-back');

  // 6. An editor adds a relative while the view is on, and takes it back.
  if (walker.role === 'editor') {
    const parent = SMALL.home;
    await page.goto(`/tree/${parent}`);
    await expectCentredOn(page, parent);
    await ready(page);
    if (phone) {
      await page.locator('a.peek').click();
      await expect(page).toHaveURL(new RegExp(`/person/${parent}$`));
    }
    await page
      .getByRole('link', { name: say('action.addRelative'), exact: true })
      .first()
      .click();
    await page.getByRole('link', { name: say('add.relation.child'), exact: true }).click();
    const form = page.locator('form.add');
    await form
      .locator('[data-field="given"]')
      .getByLabel(say('edit.given'), { exact: true })
      .fill('Kolos');
    await form
      .locator('[data-field="birth"]')
      .getByLabel(say('edit.year'), { exact: true })
      .fill('2004');
    // Kovács Zoltán has one wife: the other parent is asked only with more.
    const other = form.locator('[data-field="other"] input[type="radio"]');
    if ((await other.count()) > 0) await other.first().check();
    await page.getByRole('button', { name: say('edit.save'), exact: true }).click();
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    const added = new URL(page.url()).pathname.split('/').pop()!;
    expect(added).not.toBe(parent);
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    await expectCentredOn(page, added);
    await expect(treeView(page).locator('svg.canvas')).toHaveAttribute(
      'aria-label',
      new RegExp(`${people + 1}`),
    );
    await measure(page, testInfo, label, '10-added');
    await pressUndo(
      page,
      page.locator('.saved').getByRole('button', { name: say('action.undo'), exact: true }),
      { lang: walker.lang },
    );
    await expect(page.locator('.saved')).toContainText(say('saved.undone'));
    // Back at the parent: '/' is the home person's address (from the phone's
    // person page the add came from there).
    await expect
      .poll(() => new URL(page.url()).pathname)
      .toMatch(new RegExp(`^/(tree/${parent})?$`));
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    await expectCentredOn(page, parent);
    await expect(treeView(page).locator('svg.canvas')).toHaveAttribute(
      'aria-label',
      new RegExp(`${people}`),
    );
    expect((await member.client.get(`/api/people/${added}`)).status).toBe(404);
    await measure(page, testInfo, label, '11-undone');
  } else {
    // A viewer has no "Rokon hozzáadása", on the map or anywhere.
    await expect(
      page.getByRole('link', { name: say('action.addRelative'), exact: true }),
    ).toHaveCount(0);
    await expect(page.locator('.tree[data-focus] .ghost')).toHaveCount(0);
  }

  // 7. Off again, at the home person.
  await page.goto('/');
  await expectCentredOn(page, SMALL.home);
  await switchTo(page, false, 'off at the home person');
  await expect(page.locator('.tree[data-focus] .whole-note')).toHaveText(
    say('tree.everyone.hidden'),
  );
  await measure(page, testInfo, label, '12-off');

  // 8. On from the usual view of other people, each time with the card kept.
  for (const [id, state] of [
    [SMALL.inLaw, '13-in-law'],
    [SMALL.twelve, '14-twelve-children'],
    [SMALL.twiceRelated, '15-twice-related'],
  ] as const) {
    await page.goto(`/tree/${id}`);
    await expectCentredOn(page, id);
    await ready(page);
    if (id === SMALL.twiceRelated && !phone) {
      // The usual view shows the great-grandparents twice, with the mark,
      // once it shows three generations up (on a phone those cards are off
      // the narrow window, and so not in the page).
      const twice = page.locator('.tree[data-focus] .cards .twice');
      for (let i = 0; i < 4 && (await twice.count()) === 0; i++) {
        await openViewSheet(page);
        await page.locator('.tree[data-focus] .bar button.further').click();
        await closeViewSheet(page);
        await settleView(page);
      }
      await expect(twice.first()).toBeAttached();
    }
    await switchTo(page, true, `on at ${id}`);
    if (id === SMALL.inLaw) {
      // Her husband beside her; her own parents are far off (she is a
      // "máshol a fán" card under them), not in the window.
      const cards = await cardsOnScreen(page);
      const me = cards.find((c) => c.focus)!;
      const husband = cards.find((c) => c.id === 'I6' && c.kind === 'card');
      expect(husband, 'her husband is drawn').toBeDefined();
      expect(Math.abs(me.left - husband!.right), 'her husband right beside her').toBeLessThan(40);
      for (const parentId of SMALL.inLawParents) {
        expect(
          cards.find((c) => c.id === parentId && c.inView),
          `${parentId} far off`,
        ).toBeUndefined();
      }
    }
    if (id === SMALL.twiceRelated) {
      await expect(page.locator('.tree[data-focus] .cards .twice')).toHaveCount(0);
    }
    await measure(page, testInfo, label, state);
    await switchTo(page, false, `off at ${id}`);
  }
}

test.describe('the whole tree, walked through on the small sample tree', () => {
  test.use({ tree: 'small' });

  test.beforeEach(({ problems }) => {
    problems.allow(
      /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
    );
    problems.allow(/^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/people\/I\d+$/);
  });

  for (const walker of WALKERS) {
    test(`${walker.role}, ${walker.lang}, ${walker.size === 'large' ? 'A+' : 'A'}`, async ({
      page,
      site,
    }, testInfo) => {
      test.setTimeout(240_000);
      await walkSmall(page, site, testInfo, walker);
    });
  }

  test.describe('a 1024x768 window', () => {
    test.use({ viewport: { width: 1024, height: 768 } });
    for (const walker of WALKERS) {
      test(`${walker.role}, ${walker.lang}, ${walker.size === 'large' ? 'A+' : 'A'}`, async ({
        page,
        site,
      }, testInfo) => {
        test.skip(isPhone(testInfo), 'a desktop window');
        test.setTimeout(240_000);
        await walkSmall(page, site, testInfo, walker);
      });
    }
  });
});

test.describe('the whole tree, walked through on the 2,000-person tree', () => {
  test.use({ tree: 'big' });

  test.beforeEach(({ problems }) => {
    problems.allow(
      /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
    );
    problems.allow(/^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/people\/I\d+$/);
  });

  async function walkBig(page: Page, site: Site, testInfo: TestInfo, walker: Walker) {
    const say: Say = (key, values = {}) => text(walker.lang, key, values);
    const label = `big-${windowName(page)}-${walker.role}-${walker.lang}-${walker.size}`;
    await signInAs(site, page, walker);
    // A person of a separate branch of the family.
    await page.goto('/tree/I96');
    await expectCentredOn(page, 'I96');
    await ready(page);
    await switchTo(page, true, 'on at a separate branch');
    await expect(page.locator('.tree[data-focus] .whole-note')).toHaveText(
      say('tree.everyone.shown', { n: 2000 }),
    );
    await expect(page.locator('.tree[data-focus] .branches text').first()).toBeAttached();
    await measure(page, testInfo, label, '01-separate-branch', true);
    const runs = await wholeRuns(page);

    // An in-law whose parents stand beside the couple: Csordás Margit (I112),
    // wife of Budai József (I102); her parents Csordás József and Fekete
    // Eszter (I113, I114) in the row above, near her.
    await page.goto('/tree/I112');
    await expectCentredOn(page, 'I112');
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    {
      const cards = await cardsOnScreen(page);
      const me = cards.find((c) => c.focus)!;
      for (const parentId of ['I113', 'I114']) {
        const parentCard = cards.find((c) => c.id === parentId && c.kind === 'card' && c.inView);
        expect(parentCard, `${parentId}, a parent of the in-law, is in view`).toBeDefined();
        expect(parentCard!.bottom).toBeLessThan(me.top);
      }
      expect(
        cards.find((c) => c.id === 'I102' && c.inView),
        'her husband',
      ).toBeDefined();
    }
    await measure(page, testInfo, label, '01b-in-law');

    // The twelve-child family and the remarried great-grandfather: found
    // by address, as Keresés does, each centred on the same map.
    for (const id of ['I1', 'I20', 'I19']) {
      await page.goto(`/tree/${id}`);
      await expectCentredOn(page, id);
      await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    }
    await measure(page, testInfo, label, '02-remarried');

    // A "máshol a fán" card, and where it leads.
    await page.emulateMedia({ reducedMotion: 'reduce' });
    let reference = (await cardsOnScreen(page)).find((c) => c.kind === 'reference' && c.inView);
    for (let i = 0; !reference && i < 150; i++) {
      const side = i < 75 ? 'right' : 'left';
      const button = (await edgeButton(page, side).isDisabled())
        ? edgeButton(page, 'down')
        : edgeButton(page, side);
      if (await button.isDisabled()) break;
      await button.click();
      await settleView(page);
      reference = (await cardsOnScreen(page)).find((c) => c.kind === 'reference' && c.inView);
    }
    if (!reference) throw new Error('no "máshol a fán" card found with the edge buttons');
    const element = page
      .locator(`.tree[data-focus] a.reference[data-reference="${reference.id}"]`)
      .first();
    await expect(element).toContainText(say('tree.reference.short'));
    // No Tab walk here (the first state had one): it would pan the view,
    // and this card with it out of the drawn part of the map.
    await measure(page, testInfo, label, '03-reference');
    await element.focus();
    await page.keyboard.press('Enter');
    await expectCentredOn(page, reference.id);
    const real = (await cardsOnScreen(page)).find((c) => c.focus);
    expect(real?.kind).toBe('card');
    expect(await wholeRuns(page), 'a reference card lays nothing out').toBe(runs);
    await measure(page, testInfo, label, '04-reference-landed');
    await switchTo(page, false, 'off on the big tree');
  }

  test('a separate branch, a remarriage and a "máshol a fán" card (editor, hu, A)', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(240_000);
    await walkBig(page, site, testInfo, { role: 'editor', lang: 'hu', size: 'normal' });
  });

  test('a separate branch, a remarriage and a "máshol a fán" card (viewer, en, A+)', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(240_000);
    await walkBig(page, site, testInfo, { role: 'viewer', lang: 'en', size: 'large' });
  });

  test.describe('a 1024x768 window', () => {
    test.use({ viewport: { width: 1024, height: 768 } });
    test('a separate branch, a remarriage and a "máshol a fán" card (viewer, hu, A+)', async ({
      page,
      site,
    }, testInfo) => {
      test.skip(isPhone(testInfo), 'a desktop window');
      test.setTimeout(240_000);
      await walkBig(page, site, testInfo, { role: 'viewer', lang: 'hu', size: 'large' });
    });
  });
});

// --- everyone is there ---------------------------------------------------------

/**
 * Drags the whole map past the window, band after band of rows from the top
 * left corner to the bottom right, as far as the map goes, and notes every
 * card that was completely in the window at some point, with the place it
 * has on the map.
 */
async function dragOverTheMap(page: Page) {
  const stage = (await page.locator('.tree[data-focus] .stage').boundingBox())!;
  const world = treeView(page).locator('.world');
  const at = async () => (await world.getAttribute('transform')) ?? '';
  const seen = new Map<string, Set<string>>();
  const references = new Set<string>();
  const look = async () => {
    for (const c of await cardsOnScreen(page)) {
      if (c.kind === 'reference') {
        references.add(c.id);
        continue;
      }
      if (!c.inView) continue;
      const places = seen.get(c.id) ?? new Set<string>();
      places.add(c.place);
      seen.set(c.id, places);
    }
  };
  // Steps that leave room for the widest card on both sides.
  const stepX = Math.max(120, stage.width - 320);
  const stepY = Math.max(80, stage.height - 200);
  const drag = async (dx: number, dy: number): Promise<boolean> => {
    const before = await at();
    const x0 = stage.x + stage.width / 2 - dx / 2;
    const y0 = stage.y + stage.height / 2 - dy / 2;
    await page.mouse.move(x0, y0);
    await page.mouse.down();
    await page.mouse.move(x0 + dx / 2, y0 + dy / 2);
    await page.mouse.move(x0 + dx, y0 + dy);
    await page.mouse.up();
    await page.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
    return (await at()) !== before;
  };
  let drags = 0;
  // To the top left corner.
  while (await drag(stage.width - 40, stage.height - 40)) drags++;
  while (await drag(stage.width - 40, 0)) drags++;
  while (await drag(0, stage.height - 40)) drags++;
  await look();
  let rightwards = true;
  for (;;) {
    while (await drag(rightwards ? -stepX : stepX, 0)) {
      drags++;
      await look();
    }
    rightwards = !rightwards;
    if (!(await drag(0, -stepY))) break;
    drags++;
    await look();
  }
  return { seen, references, drags };
}

for (const tree of ['small', 'big'] as const) {
  test.describe(`everyone of the ${tree} sample tree is on the map, once`, () => {
    test.use({ tree });

    test.beforeEach(({ problems }) => {
      problems.allow(
        /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
      );
    });

    test("the cards seen while dragging over the whole map are the server's people", async ({
      page,
      site,
    }, testInfo) => {
      test.skip(tree === 'big' && isPhone(testInfo), 'the 2,000 on the desktop window only');
      test.setTimeout(900_000);
      const { tree: model } = await signInAs(site, page, {
        role: 'viewer',
        lang: 'hu',
        size: 'normal',
      });
      await page.goto('/');
      await ready(page);
      await openViewSheet(page);
      await pressEveryone(page, true);
      await closeViewSheet(page);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await settleView(page);
      const runs = await wholeRuns(page);
      const { seen, references, drags } = await dragOverTheMap(page);
      const server = new Set(model.persons.map((p) => p.id));
      const missing = [...server].filter((id) => !seen.has(id));
      const extra = [...seen.keys()].filter((id) => !server.has(id));
      const twice = [...seen].filter(([, places]) => places.size > 1).map(([id]) => id);
      console.log(
        `[whole-walk] ${tree} ${testInfo.project.name}: ${seen.size} people seen on ${drags} drags, ` +
          `${references.size} people also on a "máshol a fán" card`,
      );
      expect(missing, 'people of the server not seen on the map').toEqual([]);
      expect(extra, 'cards of people the server does not have').toEqual([]);
      expect(twice, 'people with a card in two places').toEqual([]);
      for (const id of references) expect(server.has(id), `reference card of ${id}`).toBe(true);
      expect(await wholeRuns(page), 'dragging lays nothing out').toBe(runs);
    });
  });
}
