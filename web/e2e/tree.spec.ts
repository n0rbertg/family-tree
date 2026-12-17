// The signed-in site with a tree, in a real browser against the
// real server on the small sample tree (testdata/fixtures, invented people).
// A relative signs in through a real invite and walks the main screen: the
// tree centred on themselves, a click on somebody, the side panel or the
// peek bar and its sheet, Back, the language, A+, a reload on a deep link,
// an address that does not exist. Both windows; every page is watched for
// CSP violations, console errors and failed requests (support/app.ts).
// "Képernyőre igazítás" (once called "Egész fa", which was taken to mean
// "show everyone"): its name, and that it
// and every other part of the bar and the "Nézet" sheet fit at the window
// sizes, text sizes, languages and roles of the family.
// Screenshots go to $E2E_OUT/screenshots/tree-*.
import type { Page } from '@playwright/test';
import type { Me } from '../src/lib/api';
import type { ViewModel } from '../src/lib/tree/model';
import { expect, expectComfortable, screenshot, test, type Member, type Site } from './support/app';
import { ORIGIN } from './support/settings';
import {
  barProblems,
  closeViewSheet,
  openViewSheet,
  press,
  pressEveryone,
  settleView,
  viewButton,
} from './support/tree';
import { en, hu } from './support/texts';
import { settleTree } from './support/walk';

test.use({ tree: 'small' });

/** The home person of the sample tree: parents, grandparents, a spouse, children. */
const HOME = 'I28';

const joinButton = (page: Page) => page.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ });
const card = (page: Page, id: string) => page.locator(`.tree a.card[data-person="${id}"]`);
const focused = (page: Page) => page.locator('.tree a.card[aria-current="true"]');
const heading = (page: Page, name: string) => page.getByRole('heading', { level: 1, name });

/** Who is related to whom, from the server's own answer. */
async function familyOf(member: Member, id: string) {
  const tree = await member.client.ok<ViewModel>('GET', '/api/tree');
  const persons = new Map(tree.persons.map((p) => [p.id, p]));
  const families = new Map(tree.families.map((f) => [f.id, f]));
  const person = persons.get(id);
  if (!person) throw new Error(`${id} is not in the sample tree`);
  const parents = families.get(person.famc[0] ?? '')?.partners ?? [null, null];
  const children = person.fams.flatMap((f) => families.get(f)?.children ?? []);
  const partners = person.fams.flatMap((f) =>
    (families.get(f)?.partners ?? []).filter((p): p is string => p !== null && p !== id),
  );
  const name = (who: string) => {
    const n = persons.get(who)?.names[0];
    return { hu: `${n?.surname} ${n?.given}`, en: `${n?.given} ${n?.surname}` };
  };
  return { father: parents[0], mother: parents[1], children, partners, name };
}

/** A relative linked to the home person, signed in on the test's page through their invite. */
async function joinAsRelative(site: Site, page: Page) {
  const admin = await site.bootstrapAdmin();
  const created = await site.createAccount(admin, { name: 'Kovács Zoltán', person: HOME });
  await page.goto(created.invite.link);
  await joinButton(page).click();
  await expect(card(page, HOME)).toHaveAttribute('aria-current', 'true');
  expect(page.url()).toBe(`${ORIGIN}/`);
  return { admin, ...created };
}

/** What the page says about the size of its parts, for the comfort numbers. */
async function treeHeight(page: Page): Promise<number> {
  return page.locator('.tree .stage').evaluate((stage) => stage.getBoundingClientRect().height);
}

/** The tree screen fits the window: nothing scrolls but the tree and the panel. */
async function expectNoPageScroll(page: Page): Promise<void> {
  const sizes = await page.evaluate(() => {
    const client = document.documentElement.clientHeight;
    // What sticks out below the window, for the message.
    const below = [...document.querySelectorAll('body *')]
      .filter((element) => element.getBoundingClientRect().bottom > client + 0.01)
      .slice(0, 5)
      .map((element) => {
        const box = element.getBoundingClientRect();
        return `<${element.tagName.toLowerCase()} class="${element.getAttribute('class') ?? ''}"> ${box.top.toFixed(1)}–${box.bottom.toFixed(1)}`;
      });
    return { scroll: document.documentElement.scrollHeight, client, below };
  });
  // One pixel of rounding: at A+ on a phone Chromium reports 845 for 844
  // with no element below the window.
  expect(
    sizes.scroll,
    `the page scrolls up and down: ${sizes.below.join('; ')}`,
  ).toBeLessThanOrEqual(sizes.client + 1);
}

/** No part of the bar sticks out of it. */
async function expectBarFits(page: Page): Promise<void> {
  const bar = page.locator('header.bar');
  const sizes = await bar.evaluate((element) => ({
    scroll: element.scrollWidth,
    client: element.clientWidth,
    page: document.documentElement.scrollWidth,
    window: document.documentElement.clientWidth,
  }));
  expect(sizes.scroll, 'the bar is wider than its window').toBeLessThanOrEqual(sizes.client + 1);
  expect(sizes.page, 'the page scrolls sideways').toBeLessThanOrEqual(sizes.window);
}

// A photo still on its way when the screen changes is cancelled by the
// browser: that is no fault (the same allowance as in search-person.spec.ts).
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test.describe('the main screen', () => {
  test('walks the tree: home, a click, the panel or peek bar, Back, language, A+, a deep link', async ({
    page,
    site,
  }, testInfo) => {
    const phone = testInfo.project.name === 'phone';
    const { admin, account } = await joinAsRelative(site, page);
    const member: Member = { client: admin.client, me: admin.me };
    const family = await familyOf(member, HOME);
    const father = family.father;
    const child = family.children[0];
    if (!father || !child) throw new Error('the home person has a father and children');

    // Kezdőlap: the tree centred on the account's own person. At this point
    // the screen shows neither a dashed "+ add" card nor an edit button: the
    // walk below only reads.
    await expect(page.locator('.tree .ghost')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /Szerkesztés|Rokon hozzáadása/ })).toHaveCount(0);
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
    if (phone) {
      // The tree gets clearly more than half of the screen: one row of buttons.
      expect(await treeHeight(page)).toBeGreaterThan(844 / 2);
      await expect(page.locator('a.peek')).toContainText(family.name(HOME).hu.split(' ')[0] ?? '');
      await expect(page.getByRole('button', { name: hu('tree.view') })).toBeVisible();
    } else {
      const panel = page.getByRole('complementary', { name: hu('person.panel') });
      await expect(panel.locator('a.who')).toContainText(family.name(HOME).hu);
      await expect(panel.getByRole('heading', { name: hu('person.parents') })).toBeVisible();
    }
    // The up and down edges say what they are, with a word.
    for (const edge of await page.locator('.bar button.more:not(.idle)').all()) {
      await expect(edge).toContainText(/még \d+/);
    }
    await expectComfortable(page);
    await expectNoPageScroll(page);
    await screenshot(page, testInfo, 'tree-01-home');

    // A click on the father: he glides to the centre, and the address follows.
    await card(page, father).click();
    await expect(card(page, father)).toHaveAttribute('aria-current', 'true');
    expect(page.url()).toBe(`${ORIGIN}/tree/${father}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(
      hu('tree.title', { name: family.name(father).hu }),
    );
    await screenshot(page, testInfo, 'tree-02-father');

    // The browser's Back button: home again.
    await page.goBack();
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    expect(page.url()).toBe(`${ORIGIN}/`);
    await page.goForward();
    await expect(focused(page)).toHaveAttribute('data-person', father);

    // The app's own "Előző": the same step back.
    await page.getByRole('button', { name: hu('bar.back'), exact: true }).click();
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    expect(page.url()).toBe(`${ORIGIN}/`);

    if (phone) {
      // The peek bar opens the person's full sheet, which has a visible "Bezárás".
      await page.locator('a.peek').click();
      expect(page.url()).toBe(`${ORIGIN}/person/${HOME}`);
      const close = page.getByRole('link', { name: hu('person.close') });
      await expect(close).toBeVisible();
      await expect(heading(page, family.name(HOME).hu)).toBeVisible();
      await expectComfortable(page);
      await screenshot(page, testInfo, 'tree-03-sheet');
      // A chip of the sheet goes to that relative's page.
      await page.locator(`.relatives a.chip[data-person="${child}"]`).click();
      expect(page.url()).toBe(`${ORIGIN}/person/${child}`);
      await expect(heading(page, family.name(child).hu)).toBeVisible();
      await page.goBack();
      await close.click();
      await expect(focused(page)).toHaveAttribute('data-person', HOME);
      expect(page.url()).toBe(`${ORIGIN}/`);
      // Zoom and the generations are behind "Nézet"; a step that cannot be
      // taken is left out, not shown dotted.
      await page.getByRole('button', { name: hu('tree.view') }).click();
      await expect(page.getByRole('button', { name: hu('tree.generations.more') })).toBeVisible();
      await expect(page.getByRole('button', { name: hu('tree.generations.fewer') })).toHaveCount(0);
      await page.getByRole('button', { name: hu('tree.zoom.centre') }).click();
      await page.getByRole('button', { name: hu('tree.view') }).click();
      await expect(page.getByRole('button', { name: hu('tree.zoom.centre') })).toBeHidden();
    } else {
      // A chip of the panel re-centres the tree on that relative.
      const panel = page.getByRole('complementary', { name: hu('person.panel') });
      await panel.locator(`a.chip[data-person="${child}"]`).click();
      await expect(focused(page)).toHaveAttribute('data-person', child);
      expect(page.url()).toBe(`${ORIGIN}/tree/${child}`);
      // The name opens the person's own page.
      await panel.locator('a.who').click();
      expect(page.url()).toBe(`${ORIGIN}/person/${child}`);
      await expect(heading(page, family.name(child).hu)).toBeVisible();
      await expectComfortable(page);
      await screenshot(page, testInfo, 'tree-03-person');
      await page.getByRole('link', { name: hu('bar.home'), exact: true }).click();
      await expect(focused(page)).toHaveAttribute('data-person', HOME);
      expect(page.url()).toBe(`${ORIGIN}/`);
    }

    // Magyar | English: at once, and for the account.
    await page.getByRole('button', { name: 'English' }).click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.getByRole('link', { name: en('bar.home'), exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(
      en('tree.title', { name: family.name(HOME).en }),
    );
    await expect.poll(async () => (await site.account(admin, account.id)).lang).toBe('en');
    await screenshot(page, testInfo, 'tree-04-english');

    // A+: at once, and for the account; the tree is laid out anew.
    await page.getByRole('button', { name: en('bar.textSize.large') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await expect(card(page, HOME)).toHaveAttribute('aria-current', 'true');
    await expect.poll(async () => (await site.account(admin, account.id)).textSize).toBe('large');
    if (phone) expect(await treeHeight(page)).toBeGreaterThan(844 / 2 - 80);
    else await expectBarFits(page);
    await expectNoPageScroll(page);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'tree-05-larger-text');

    // A deep link, and a reload on it: the same screen, in the account's
    // language and text size.
    await page.goto(`/tree/${father}`);
    await expect(focused(page)).toHaveAttribute('data-person', father);
    await page.reload();
    await expect(focused(page)).toHaveAttribute('data-person', father);
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await page.goto(`/person/${child}`);
    await expect(heading(page, family.name(child).en)).toBeVisible();
    await page.reload();
    await expect(heading(page, family.name(child).en)).toBeVisible();
    await screenshot(page, testInfo, 'tree-06-deep-link');

    // Back to Hungarian and A for the account (the next steps read Hungarian).
    // The switches are in the bar; a phone's sheet has only "Bezárás". (The
    // person's details first: leaving would cut their request off.)
    await page.waitForLoadState('networkidle');
    await page.goto('/');
    await page.getByRole('button', { name: 'Magyar' }).click();
    await page.getByRole('button', { name: hu('bar.textSize.normal') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');

    // Addresses that lead nowhere get a friendly page with the way home.
    await page.goto('/nincs-ilyen-oldal');
    await expect(heading(page, hu('missing.title'))).toBeVisible();
    await page.goto('/tree/I9999');
    await expect(heading(page, hu('missing.person.title'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'tree-07-missing');
    await page.getByRole('link', { name: hu('missing.home') }).click();
    await expect(focused(page)).toHaveAttribute('data-person', HOME);

    // Keresés finds people without their accents.
    await page.getByRole('link', { name: hu('bar.search'), exact: true }).click();
    expect(page.url()).toBe(`${ORIGIN}/search`);
    await page.getByLabel(hu('search.label')).fill('kovacs');
    await expect(page.locator('.list a.row').first()).toBeVisible();
    await page.locator(`.list a.row[data-person="${father}"]`).click();
    await expect(focused(page)).toHaveAttribute('data-person', father);
  });

  test('a visitor who opens a deep link before signing in lands there afterwards', async ({
    page,
    site,
  }) => {
    const admin = await site.bootstrapAdmin();
    const created = await site.createAccount(admin, { name: 'Nagy Réka', person: HOME });
    const family = await familyOf({ client: admin.client, me: admin.me }, HOME);
    const father = family.father ?? '';
    await page.goto(`/tree/${father}`);
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    // The invite link from the message, opened in the same tab.
    await page.goto(created.invite.link);
    await joinButton(page).click();
    await expect(focused(page)).toHaveAttribute('data-person', father);
    expect(page.url()).toBe(`${ORIGIN}/tree/${father}`);
  });

  test('an account that is not linked to anybody starts in the middle of the family', async ({
    page,
    context,
    site,
  }) => {
    const admin = await site.bootstrapAdmin();
    await site.signIn(context, admin);
    await page.goto('/');
    await expect(focused(page)).toBeVisible();
    const me = await admin.client.ok<Me>('GET', '/api/me');
    expect(me.person).toBeNull();
    // The person with the most parents, partners and children.
    await expect(focused(page)).toHaveAttribute('data-person', /^I\d+$/);
  });
});

test.describe('the bar on a 1024 px monitor', () => {
  test('gives way at A+: the brand goes first, then the words go under the icons', async ({
    site,
  }, testInfo) => {
    test.skip(testInfo.project.name !== 'desktop', 'a desktop window');
    const admin = await site.bootstrapAdmin();
    const member = await site.member(admin, {
      name: 'Kovács Zoltán',
      person: HOME,
      textSize: 'large',
    });
    for (const [width, height] of [
      [1024, 768],
      [1152, 864],
      [1280, 800],
    ] as const) {
      const page = await site.newDevice({ viewport: { width, height } });
      await site.signIn(page.context(), member);
      await page.goto('/');
      await expect(card(page, HOME)).toHaveAttribute('aria-current', 'true');
      await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
      await page.evaluate(() => document.fonts.ready);
      await expectBarFits(page);
      await expectNoPageScroll(page);
      await expectComfortable(page);
      await screenshot(page, testInfo, `tree-08-bar-${width}-aplus`);
      if (width === 1024) {
        await expect(page.locator('header.bar')).not.toHaveAttribute('data-fallback', 'none');
      }
    }
  });
});

// --- brothers and sisters in the tree ----------------------------------------

interface Frame {
  left: number;
  top: number;
  right: number;
  bottom: number;
}

/** Every card in the page (people and "+ add" cards) and the tree area, on the screen. */
async function treeFrames(page: Page) {
  return page.evaluate(() => {
    const rect = (element: Element) => {
      const r = element.getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
    };
    const stage = document.querySelector('.tree .stage');
    if (!stage) throw new Error('no tree');
    return {
      area: rect(stage),
      cards: [...document.querySelectorAll('.tree a.card, .tree .ghost')].map((card) => ({
        person: card.getAttribute('data-person') ?? card.getAttribute('data-key') ?? '?',
        frame: rect(card.querySelector('.frame') ?? card),
      })),
    };
  });
}

function inside(frame: Frame, area: Frame): boolean {
  return (
    frame.left >= area.left - 0.5 &&
    frame.right <= area.right + 0.5 &&
    frame.top >= area.top - 0.5 &&
    frame.bottom <= area.bottom + 0.5
  );
}

/** Pairs of cards in the page that lie on each other. */
async function expectNoOverlaps(page: Page): Promise<void> {
  const { cards } = await treeFrames(page);
  const pairs: string[] = [];
  cards.forEach((a, i) => {
    for (const b of cards.slice(i + 1)) {
      const x = Math.min(a.frame.right, b.frame.right) - Math.max(a.frame.left, b.frame.left);
      const y = Math.min(a.frame.bottom, b.frame.bottom) - Math.max(a.frame.top, b.frame.top);
      if (x > 0.5 && y > 0.5) pairs.push(`${a.person} / ${b.person}`);
    }
  });
  expect(pairs, 'cards on top of each other').toEqual([]);
}

/** The person's card, completely in the tree area: null if it is not. */
async function frameInView(page: Page, id: string): Promise<Frame | null> {
  const { area, cards } = await treeFrames(page);
  const found = cards.find((card) => card.person === id);
  return found && inside(found.frame, area) ? found.frame : null;
}

/** The number an edge button shows, 0 while it is not offered. */
async function edgeCount(page: Page, side: 'left' | 'right'): Promise<number> {
  const button = page.locator(`.tree .bar button.more-${side}`);
  if (await button.isDisabled()) return 0;
  return Number(/\d+/.exec((await button.textContent()) ?? '')?.[0] ?? NaN);
}

/** Presses an edge button until the card is completely in view; the presses it took. */
async function bringIntoView(page: Page, id: string, side: 'left' | 'right'): Promise<Frame> {
  for (let presses = 0; presses < 15; presses++) {
    const frame = await frameInView(page, id);
    if (frame) return frame;
    expect(await edgeCount(page, side), `still offered on the ${side} for ${id}`).toBeGreaterThan(
      0,
    );
    await page.locator(`.tree .bar button.more-${side}`).click();
    await settleTree(page);
  }
  throw new Error(`${id} did not come into view with the ${side} edge`);
}

/** The other children of the person's parents, in birth order, from the server's answer. */
async function siblingsFromServer(member: Member, id: string) {
  const tree = await member.client.ok<ViewModel>('GET', '/api/tree');
  const persons = new Map(tree.persons.map((p) => [p.id, p]));
  const person = persons.get(id);
  const family = tree.families.find((f) => f.id === person?.famc[0]);
  if (!person || !family) throw new Error(`${id} has no parents in the sample tree`);
  const born = (other: string) => persons.get(other)?.birthYear ?? 9999;
  const own = born(id);
  const others = family.children.filter((child) => child !== id);
  return {
    parents: family.partners.filter((p): p is string => p !== null),
    elder: others.filter((child) => born(child) < own),
    younger: others.filter((child) => born(child) > own),
  };
}

test.describe('brothers and sisters in the tree', () => {
  test('stand beside the person in the centre; pressing one centres the tree on him', async ({
    page,
    site,
  }, testInfo) => {
    const phone = testInfo.project.name === 'phone';
    const { admin } = await joinAsRelative(site, page);
    const member: Member = { client: admin.client, me: admin.me };
    const { elder, younger } = await siblingsFromServer(member, HOME);
    const sister = elder[0];
    const brother = younger[0];
    if (!sister || !brother) throw new Error('the home person has an elder and a younger sibling');
    await settleTree(page);
    await expectNoOverlaps(page);
    const me = await frameInView(page, HOME);
    if (!me) throw new Error('the home person is not in view');

    // The younger brother: in the same row, to the right (beyond the wife).
    const brotherFrame = await bringIntoView(page, brother, 'right');
    const meNow = (await treeFrames(page)).cards.find((c) => c.person === HOME)?.frame;
    if (!meNow) throw new Error('the home person left the page');
    expect(Math.abs(brotherFrame.top - meNow.top), 'the brother is in the same row').toBeLessThan(
      1,
    );
    expect(brotherFrame.bottom - brotherFrame.top).toBeCloseTo(meNow.bottom - meNow.top, 0);
    expect(brotherFrame.left).toBeGreaterThan(meNow.right);
    await expectNoOverlaps(page);
    await screenshot(page, testInfo, 'tree-09-brother');

    // Pressing him centres the tree on him, and the home person is his
    // sibling now: in his row, on his left.
    await card(page, brother).click();
    await expect(focused(page)).toHaveAttribute('data-person', brother);
    expect(page.url()).toBe(`${ORIGIN}/tree/${brother}`);
    await settleTree(page);
    const himself = await frameInView(page, brother);
    if (!himself) throw new Error('the brother is not in view after the re-centre');
    const meFrame = await bringIntoView(page, HOME, 'left');
    const himNow = (await treeFrames(page)).cards.find((c) => c.person === brother)?.frame;
    if (!himNow) throw new Error('the brother left the page');
    expect(Math.abs(meFrame.top - himNow.top), 'the home person is in his row').toBeLessThan(1);
    expect(meFrame.right).toBeLessThan(himNow.left);
    await expectNoOverlaps(page);
    if (!phone) {
      // The side panel keeps its group of brothers and sisters.
      const panel = page.getByRole('complementary', { name: hu('person.panel') });
      await expect(
        panel.locator(`[data-group="person.siblings"] a.chip[data-person="${HOME}"]`),
      ).toBeVisible();
    }
    await screenshot(page, testInfo, 'tree-10-from-the-brother');

    // The elder sister of the home person: in his row, to his left.
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await settleTree(page);
    const sisterFrame = await bringIntoView(page, sister, 'left');
    const meAgain = (await treeFrames(page)).cards.find((c) => c.person === HOME)?.frame;
    if (!meAgain) throw new Error('the home person left the page');
    expect(Math.abs(sisterFrame.top - meAgain.top)).toBeLessThan(1);
    expect(sisterFrame.right).toBeLessThan(meAgain.left);
  });

  test('a family of twelve: the person and both parents in view, the rest behind the edges', async ({
    page,
    site,
  }, testInfo) => {
    const { admin } = await joinAsRelative(site, page);
    const member: Member = { client: admin.client, me: admin.me };
    // The fourth of the twelve children; he has a wife and children too.
    const { parents } = await siblingsFromServer(member, HOME);
    const tree = await member.client.ok<ViewModel>('GET', '/api/tree');
    const twelve = tree.families.find((f) => f.children.length === 12);
    if (!twelve) throw new Error('the sample tree has a family of twelve');
    const focus = twelve.children[3] ?? '';
    // HOME's father is one of the twelve: the test is about that family.
    expect(twelve.children).toContain(parents[0]);
    const { elder, younger } = await siblingsFromServer(member, focus);
    expect(elder.length + younger.length).toBe(11);
    const person = tree.persons.find((p) => p.id === focus);
    const wife = tree.families
      .find((f) => f.id === person?.fams[0])
      ?.partners.find((p) => p !== null && p !== focus);
    if (!wife) throw new Error('the fourth child has a wife');

    await page.goto(`/tree/${focus}`);
    await expect(focused(page)).toHaveAttribute('data-person', focus);
    await settleTree(page);
    for (const id of [focus, wife, ...twelve.partners.filter((p): p is string => p !== null)]) {
      expect(await frameInView(page, id), `${id} is in view at the home position`).not.toBeNull();
    }
    await expectNoOverlaps(page);
    await screenshot(page, testInfo, 'tree-11-twelve');

    // Every brother and sister is reached with the edge buttons, and the
    // edges count at least those that are not in view.
    for (const [side, group] of [
      ['right', younger],
      ['left', elder],
    ] as const) {
      await page.goto(`/tree/${focus}`);
      await expect(focused(page)).toHaveAttribute('data-person', focus);
      await settleTree(page);
      const notInView: string[] = [];
      for (const id of group) if (!(await frameInView(page, id))) notInView.push(id);
      expect(
        await edgeCount(page, side),
        `${side}: ${notInView.join(', ')}`,
      ).toBeGreaterThanOrEqual(notInView.length);
      const seen = new Set(group.filter((id) => !notInView.includes(id)));
      for (let presses = 0; presses < 30 && (await edgeCount(page, side)) > 0; presses++) {
        await page.locator(`.tree .bar button.more-${side}`).click();
        await settleTree(page);
        for (const id of group) if (await frameInView(page, id)) seen.add(id);
        await expectNoOverlaps(page);
      }
      expect([...seen].sort(), `every sibling on the ${side} came into view`).toEqual(
        [...group].sort(),
      );
      expect(await edgeCount(page, side)).toBe(0);
    }
  });
});

// --- "Képernyőre igazítás" ----------------------------------------------------

/** The windows of the measurement: the bar in each of its arrangements. */
const FIT_WINDOWS = {
  // 1920: one row at A, two at A+ (the tree is 1,520 px beside the panel);
  // 1440, 1280 and 1240: two rows (1,040, 920 and 900 px of tree); 1024: a
  // narrow tree (684 px) with "Nézet".
  desktop: [
    [1920, 1080],
    [1440, 900],
    [1280, 800],
    [1240, 800],
    [1024, 768],
  ],
  // 360x640, 320x640 and 320x568: small phones (and a PC zoomed to 400 %),
  // where the open sheet is taller than the room above the peek bar. 320x620
  // and 320x546: just above the heights (A+, A) under which the peek bar
  // steps aside while the sheet is open (TreeScreen.svelte).
  phone: [
    [390, 844],
    [360, 740],
    [360, 640],
    [320, 640],
    [320, 620],
    [320, 568],
    [320, 546],
  ],
} as const;

/**
 * With the "Nézet" sheet open, every part of the bar can be pressed: "Nézet"
 * (the one way to close the sheet) and the edges as they are, each part of
 * the sheet once scrolled into view inside it. Nothing lies over them (the
 * peek bar, the tree). The sheet is scrolled back to its top afterwards.
 */
async function reachProblems(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const problems: string[] = [];
    const bar = document.querySelector('.tree[data-focus] .bar');
    if (!bar) return ['no bar'];
    const name = (element: Element) =>
      (element.getAttribute('class') ?? '').replace(/\s*svelte-[\w-]+/g, '').trim() ||
      element.tagName;
    const shown = (element: Element) => {
      const r = element.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && getComputedStyle(element).visibility !== 'hidden';
    };
    const covered = (element: Element): string | null => {
      const r = element.getBoundingClientRect();
      const top = document.elementFromPoint((r.left + r.right) / 2, (r.top + r.bottom) / 2);
      if (top && element.contains(top)) return null;
      return top ? name(top) : 'nothing (outside the window)';
    };
    for (const part of bar.querySelectorAll(':scope > button, :scope > label.everyone')) {
      if (!shown(part)) continue;
      const by = covered(part);
      if (by) problems.push(`${name(part)} lies under ${by}`);
    }
    const sheet = bar.querySelector('.options:not([hidden])');
    if (sheet) {
      for (const part of sheet.querySelectorAll('button, label.everyone')) {
        if (!shown(part)) continue;
        part.scrollIntoView({ block: 'nearest', inline: 'nearest' });
        const by = covered(part);
        if (by) problems.push(`in the sheet, ${name(part)} lies under ${by}`);
      }
      sheet.scrollTop = 0;
    }
    return problems;
  });
}

/**
 * The words of every button and of the switch in the tree's bar lie inside
 * the frame of their button (its padding box), and the bar's parts do not
 * lie on each other. Measured with the "Nézet" sheet open on a narrow tree.
 */
async function barTextProblems(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const problems: string[] = [];
    const bar = document.querySelector('.tree[data-focus] .bar');
    if (!bar) return ['no bar'];
    const name = (element: Element) =>
      (element.getAttribute('class') ?? '').replace(/\s*svelte-[\w-]+/g, '').trim();
    const shown = (element: Element) => {
      const r = element.getBoundingClientRect();
      return r.width > 0 && r.height > 0 && getComputedStyle(element).visibility !== 'hidden';
    };
    const parts = [...bar.querySelectorAll('button, label.everyone')].filter(shown);
    for (const part of parts) {
      const r = part.getBoundingClientRect();
      const style = getComputedStyle(part);
      const inner = {
        left: r.left + Number.parseFloat(style.borderLeftWidth),
        right: r.right - Number.parseFloat(style.borderRightWidth),
        top: r.top + Number.parseFloat(style.borderTopWidth),
        bottom: r.bottom - Number.parseFloat(style.borderBottomWidth),
      };
      if (part.scrollWidth > part.clientWidth) {
        problems.push(`${name(part)}: ${part.scrollWidth} px of words in ${part.clientWidth} px`);
      }
      const walker = document.createTreeWalker(part, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        if ((node.textContent ?? '').trim() === '') continue;
        const range = document.createRange();
        range.selectNodeContents(node);
        // Up and down the em box of the letters counts: the box of a text
        // run also holds the font's extra room above and below, which may
        // stand out of a line of line-height 1 without any letter doing so.
        const em = Number.parseFloat(getComputedStyle(node.parentElement!).fontSize);
        for (const box of range.getClientRects()) {
          if (box.width === 0) continue;
          const slack = Math.max(0, (box.height - em) / 2);
          if (
            box.left < inner.left - 0.5 ||
            box.right > inner.right + 0.5 ||
            box.top + slack < inner.top - 0.5 ||
            box.bottom - slack > inner.bottom + 0.5
          ) {
            problems.push(
              `"${node.textContent?.trim()}" leaves the frame of ${name(part)}: ` +
                `${[box.left, box.top, box.right, box.bottom].map(Math.round).join(',')} in ` +
                `${[inner.left, inner.top, inner.right, inner.bottom].map(Math.round).join(',')}`,
            );
          }
        }
      }
      if (getComputedStyle(part).textOverflow === 'ellipsis') {
        problems.push(`${name(part)} may end in an ellipsis`);
      }
    }
    // Neighbours 8 px apart at least (so that a shaky press hits one), as far
    // as they are seen: a sheet that scrolls shows a part of its buttons only.
    const seen = (element: Element): DOMRect | null => {
      const r = element.getBoundingClientRect();
      const sheet = element.closest('.options');
      if (!sheet || !bar.contains(sheet)) return r;
      const s = sheet.getBoundingClientRect();
      const top = Math.max(r.top, s.top + sheet.clientTop);
      const bottom = Math.min(r.bottom, s.top + sheet.clientTop + sheet.clientHeight);
      return bottom - top > 0.5 ? new DOMRect(r.left, top, r.width, bottom - top) : null;
    };
    parts.forEach((a, i) => {
      const p = seen(a);
      if (!p) return;
      for (const b of parts.slice(i + 1)) {
        const q = seen(b);
        if (!q) continue;
        const dx = Math.max(q.left - p.right, p.left - q.right);
        const dy = Math.max(q.top - p.bottom, p.top - q.bottom);
        if (Math.max(dx, dy) < 7.5) {
          problems.push(`${name(a)} and ${name(b)} are ${Math.round(Math.max(dx, dy))} px apart`);
        }
      }
    });
    return problems;
  });
}

/**
 * The words of the four edge buttons, measured against the room inside
 * their frames (content box: frame, border and padding off): "Balra",
 * "Jobbra", "Fel", "Le" on the whole map, "még 3" in the usual view. Each
 * word must fit its button, at A and at A+, in both languages, from a
 * 320 px window up ("Jobbra" was once 73 px in a 66 px button).
 */
async function edgeWords(page: Page) {
  return page.evaluate(() => {
    const bar = document.querySelector('.tree[data-focus] .bar');
    return [...(bar?.querySelectorAll<HTMLElement>('button.more') ?? [])].map((button) => {
      const style = getComputedStyle(button);
      const r = button.getBoundingClientRect();
      const room =
        r.width -
        ['borderLeftWidth', 'borderRightWidth', 'paddingLeft', 'paddingRight']
          .map((side) => Number.parseFloat(style[side as 'paddingLeft']))
          .reduce((a, b) => a + b, 0);
      // The widest line of words (an arrow is drawn beside or under it).
      let word = 0;
      const walker = document.createTreeWalker(button, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        if ((node.textContent ?? '').trim() === '') continue;
        const range = document.createRange();
        range.selectNodeContents(node);
        word = Math.max(word, range.getBoundingClientRect().width);
      }
      return {
        side: [...button.classList].find((c) => c.startsWith('more-'))?.slice(5) ?? '?',
        text: (button.textContent ?? '').replace(/\s+/g, ' ').trim(),
        word: Math.round(word * 10) / 10,
        room: Math.round(room * 10) / 10,
        button: Math.round(r.width * 10) / 10,
        overflow: button.scrollWidth > button.clientWidth,
      };
    });
  });
}

/**
 * "Nézet" does not move when its sheet opens or closes, and a second press at
 * the very spot of the first one closes the sheet again (an older person's
 * double tap must not land on "−" instead). The peek bar of the selected
 * person stays on screen while the sheet is open. Leaves the sheet closed.
 *
 * `cramped`: a window where not even one row of the sheet would show above
 * the peek bar (TreeScreen.svelte: under 360 px wide and under 545 px high
 * at A, 619 px at A+). There, and only there, the peek bar steps aside and
 * "Nézet" moves down; it must still close the sheet where it now is.
 */
async function expectViewButtonStill(page: Page, where: string, cramped: boolean): Promise<void> {
  const view = viewButton(page);
  if ((await view.count()) === 0) return;
  if (cramped) {
    await view.click();
    await page.locator('.tree[data-focus] .bar .options:not([hidden])').waitFor();
    await expect(page.locator('a.peek'), `${where}: the peek bar steps aside`).toBeHidden();
    await view.click();
    await page.locator('.tree[data-focus] .bar .options[hidden]').waitFor({ state: 'attached' });
    await expect(page.locator('a.peek'), `${where}: the peek bar is back`).toBeVisible();
    return;
  }
  const round = (b: { x: number; y: number; width: number; height: number } | null) =>
    b && [b.x, b.y, b.width, b.height].map((n) => Math.round(n));
  const before = await view.boundingBox();
  expect(before, `${where}: "Nézet" on screen`).not.toBeNull();
  const peek = page.locator('a.peek');
  const hadPeek = await peek.isVisible();
  const x = before!.x + before!.width / 2;
  const y = before!.y + before!.height / 2;
  await page.mouse.click(x, y);
  await page.locator('.tree[data-focus] .bar .options:not([hidden])').waitFor();
  await page.evaluate(
    () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
  );
  const opened = await view.boundingBox();
  expect(round(opened), `${where}: "Nézet" after it opened the sheet`).toEqual(round(before));
  if (hadPeek) await expect(peek, `${where}: the peek bar with the sheet open`).toBeVisible();
  // The same spot again: the sheet closes.
  await page.mouse.click(x, y);
  await page.locator('.tree[data-focus] .bar .options[hidden]').waitFor({ state: 'attached' });
  await expect(view).toHaveAttribute('aria-expanded', 'false');
  await page.evaluate(
    () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
  );
  expect(round(await view.boundingBox()), `${where}: "Nézet" after it closed`).toEqual(
    round(before),
  );
}

/** Sizes of the bar and of the button, for the record (the test's log). */
async function fitRecord(page: Page) {
  return page.evaluate(() => {
    const tree = document.querySelector('.tree[data-focus]')!;
    const bar = tree.querySelector('.bar')!;
    const fit = bar.querySelector('.zoom-fit')!;
    const r = fit.getBoundingClientRect();
    const range = document.createRange();
    range.selectNodeContents(fit);
    const lines = new Set([...range.getClientRects()].map((box) => Math.round(box.top))).size;
    const zoom = [...bar.querySelectorAll('.zoom button')].map((b) => {
      const q = b.getBoundingClientRect();
      return [Math.round(q.left), Math.round(q.top), Math.round(q.width), Math.round(q.height)];
    });
    return {
      tree: Math.round(tree.getBoundingClientRect().width),
      stage: Math.round(tree.querySelector('.stage')!.getBoundingClientRect().height),
      bar: Math.round(bar.getBoundingClientRect().height),
      fit: [Math.round(r.width), Math.round(r.height), lines],
      zoom,
      // The open sheet: its height on screen and of its contents (more means it scrolls).
      sheet: [...bar.querySelectorAll('.options:not([hidden])')].map((o) => [
        o.clientHeight,
        o.scrollHeight,
      ])[0],
    };
  });
}

test.describe('"Képernyőre igazítás"', () => {
  for (const role of ['viewer', 'editor'] as const) {
    test(`has its name and fits the bar and the sheet everywhere (${role})`, async ({
      site,
    }, testInfo) => {
      test.setTimeout(600_000);
      const phone = testInfo.project.name === 'phone';
      const admin = await site.bootstrapAdmin();
      for (const lang of ['hu', 'en'] as const) {
        for (const textSize of ['normal', 'large'] as const) {
          // One account per language and text size; a person is linked to
          // one account only, so the tree is opened at HOME by address.
          const member = await site.member(admin, {
            name: `Szabó Ilona ${lang} ${textSize}`,
            role,
            lang,
            textSize,
          });
          const [w0, h0] = FIT_WINDOWS[phone ? 'phone' : 'desktop'][0];
          const page = await site.newDevice({ viewport: { width: w0, height: h0 } });
          await site.signIn(page.context(), member);
          for (const [width, height] of FIT_WINDOWS[phone ? 'phone' : 'desktop']) {
            await page.setViewportSize({ width, height });
            await page.goto(`/tree/${HOME}`);
            await expect(focused(page)).toHaveAttribute('data-person', HOME);
            await expect(page.locator('html')).toHaveAttribute(
              'data-text-size',
              textSize === 'large' ? 'large' : 'normal',
            );
            await page.evaluate(() => document.fonts.ready);
            await settleTree(page);
            const where = `${width}x${height} ${lang} ${textSize} ${role}`;
            const fit = page.locator('.tree[data-focus] .bar button.zoom-fit');
            // The visible words, and a name that starts with them and says what it does.
            const words = lang === 'hu' ? hu('tree.zoom.fit') : en('tree.zoom.fit');
            await expect(fit).toHaveText(words);
            // On a narrow tree the button is in the "Nézet" sheet. Its name
            // is its words: nothing that promises every card or everybody.
            const sheet = await openViewSheet(page);
            await expect(fit).toHaveAccessibleName(words);
            await expect(fit).not.toHaveText(
              lang === 'hu' ? hu('tree.everyone') : en('tree.everyone'),
            );
            if (sheet) await closeViewSheet(page);

            for (const whole of [false, true]) {
              if (whole) {
                await openViewSheet(page);
                await pressEveryone(page, true);
                await closeViewSheet(page);
                await settleView(page);
              }
              // Every edge word fits its button ("Jobbra" at A+ under 360 px
              // was once 73 px in a 66 px button on the whole map).
              const edges = await edgeWords(page);
              expect(edges, `${where} whole=${whole}: four edges`).toHaveLength(4);
              for (const edge of edges) {
                expect
                  .soft(
                    edge.word <= edge.room + 0.5 && !edge.overflow,
                    `${where} whole=${whole}: "${edge.text}" ${edge.word} px in ${edge.room} px`,
                  )
                  .toBe(true);
              }
              console.log(
                `edge-measure ${testInfo.project.name} ${where} whole=${whole} ` +
                  JSON.stringify(edges.map(({ side, word, room }) => [side, word, room])),
              );
              expect.soft(await barProblems(page), `${where} whole=${whole}`).toEqual([]);
              await expectViewButtonStill(
                page,
                `${where} whole=${whole}`,
                width < 360 && height < (textSize === 'large' ? 619 : 545),
              );
              const closed = await fitRecord(page);
              await expectComfortable(page);
              const opened = await openViewSheet(page);
              expect.soft(await barTextProblems(page), `${where} whole=${whole}`).toEqual([]);
              expect.soft(await reachProblems(page), `${where} whole=${whole}`).toEqual([]);
              if (opened) {
                // A real press on "Nézet" reaches it (fails fast if something
                // lies over it, instead of waiting for the test's end).
                await viewButton(page).click({ trial: true, timeout: 5_000 });
              }
              await expectComfortable(page);
              const open = await fitRecord(page);
              if (lang === 'hu' && role === 'viewer') {
                await screenshot(
                  page,
                  testInfo,
                  `tree-12-fit-${width}x${height}-${lang}-${textSize}-${whole ? 'whole' : 'usual'}-${role}`,
                );
              }
              if (opened) await closeViewSheet(page);
              // Kept in the test's log: the numbers behind the layout.
              console.log(
                `fit-measure ${testInfo.project.name} ${where} whole=${whole} ` +
                  JSON.stringify({ closed, open }),
              );
              if (whole) {
                await openViewSheet(page);
                await pressEveryone(page, false);
                await closeViewSheet(page);
              }
            }

            if (width === w0) {
              // Pressing it still fits the drawn cards: the centred person
              // stays in view, and no name gets smaller than 16 px.
              await press(page, 'button.zoom-fit');
              await settleTree(page);
              const after = await page.evaluate(() => {
                const view = document.querySelector('.tree[data-focus]')!;
                const k = Number(view.getAttribute('data-scale'));
                let smallest = Infinity;
                for (const name of view.querySelectorAll('.cards text.name')) {
                  smallest = Math.min(smallest, Number(name.getAttribute('font-size')) * k);
                }
                const stage = view.querySelector('.stage')!.getBoundingClientRect();
                const card = view.querySelector('a.card[aria-current="true"] .frame');
                const c = card?.getBoundingClientRect();
                const inView =
                  !!c &&
                  c.left >= stage.left - 0.5 &&
                  c.right <= stage.right + 0.5 &&
                  c.top >= stage.top - 0.5 &&
                  c.bottom <= stage.bottom + 0.5;
                return { k, smallest, inView };
              });
              expect(after.inView, `${where}: the centred person after the press`).toBe(true);
              expect(after.smallest, `${where}: names drawn`).toBeLessThan(40);
              expect(after.smallest, `${where}: names after the press`).toBeGreaterThanOrEqual(
                15.99,
              );
              if (lang === 'hu' && textSize === 'normal' && role === 'viewer') {
                await screenshot(page, testInfo, 'tree-12-fit-pressed');
              }
            }
          }
          await page.context().close();
        }
      }
    });
  }
});
