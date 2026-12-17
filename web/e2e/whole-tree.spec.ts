// "Mindenki a fán" (Everyone on the tree): the
// optional whole-tree view, off by default, in a real browser against the
// real server, on the small sample tree (41 invented people) and the
// 2,000-person one. Both windows (1280x800, where the switch is in the bar,
// and 390x844, where it is in the "Nézet" sheet). The criteria that need no
// long timing runs (those are in whole-tree-timing.spec.ts):
//   off by default, and its code not fetched until it may be wanted;
//   everyone reachable with the edge buttons alone (small: all 41; big: samples);
//   the four promises: on/off keeps the centred card (P1); a press moves the
//   view but never the map (P2); names never under 16 px (P3); "Középre"
//   brings the centred person back after a long drag (P4);
//   a "máshol a fán" card leads to the person's real card;
//   only the cards near the window are in the page while dragging;
//   edge buttons with words that fit a 390 px phone at A+;
//   no glide and no fade with reduced motion;
//   the switch lasts for the visit, not for a new one;
//   a worded failure with "Próbálja újra" when the chunk cannot be fetched;
//   Hungarian and English.
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts). Screenshots go to $E2E_OUT/screenshots/whole-*.
import { gzipSync } from 'node:zlib';
import type { Page, Request } from '@playwright/test';
import type { ViewModel } from '../src/lib/tree/model';
import { expect, expectComfortable, screenshot, test, type Member } from './support/app';
import { auditScreen } from './support/measure';
import {
  barProblems,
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
  sweepWithEdges,
  treeView,
  viewButton,
  wholeRuns,
} from './support/tree';
import { en, hu, text } from './support/texts';
import { HOME, focused, openPerson, ready, signIn } from './support/walk';

/** The whole-tree chunk (and its stylesheet). */
const CHUNK = /\/assets\/whole-tree-[\w-]+\.(js|css)$/;

/** Requests for the whole-tree chunk from now on. */
function chunkRequests(page: Page): string[] {
  const seen: string[] = [];
  page.on('request', (request: Request) => {
    if (CHUNK.test(request.url())) seen.push(request.url());
  });
  return seen;
}

/** The family as the server sends it. */
async function familyOf(member: Member) {
  const tree = await member.client.ok<ViewModel>('GET', '/api/tree');
  const persons = new Map(tree.persons.map((p) => [p.id, p]));
  const families = new Map(tree.families.map((f) => [f.id, f]));
  const name = (id: string) => {
    const n = persons.get(id)?.names[0];
    return { hu: `${n?.surname} ${n?.given}`, en: `${n?.given} ${n?.surname}` };
  };
  return { tree, persons, families, name };
}

function near(a: number, b: number, tolerance = 1): boolean {
  return Math.abs(a - b) <= tolerance;
}

function expectSameRect(
  before: { left: number; top: number; width: number; height: number },
  after: { left: number; top: number; width: number; height: number },
  what: string,
): void {
  const same =
    near(before.left, after.left) &&
    near(before.top, after.top) &&
    near(before.width, after.width) &&
    near(before.height, after.height);
  expect(same, `${what}: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`).toBe(true);
}

/** The live region's words (announcements are there for screen readers, some also visible). */
const liveText = (page: Page) => page.locator('.tree[data-focus] .whole-note');

// A photo still on its way when the screen changes is cancelled by the
// browser: that is no fault (as in tree.spec.ts).
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test.describe('the whole tree on the small sample tree', () => {
  test.use({ tree: 'small' });

  test('is off by default, and its code is fetched only when it may be wanted', async ({
    page,
    site,
  }, testInfo) => {
    const requests = chunkRequests(page);
    await signIn(site, page);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await ready(page);
    await expect(everyoneBox(page)).not.toBeChecked();
    expect(await wholeRuns(page)).toBeNull();
    await expect(page.locator('.tree[data-focus] svg.canvas')).toHaveAttribute(
      'aria-label',
      hu('site.name'),
    );
    expect(requests, 'no whole-tree code on a plain page load').toEqual([]);

    const phone = isPhone(testInfo);
    if (phone) {
      // In the "Nézet" sheet, its first row; the closed button has no mark.
      await expect(viewButton(page)).toHaveText(hu('tree.view'));
      await expect(everyoneLabel(page)).toBeHidden();
      await openViewSheet(page);
    }
    const label = everyoneLabel(page);
    await expect(label).toBeVisible();
    await expect(label).toHaveText(hu('tree.everyone'));
    const geometry = await label.evaluate((element) => {
      const r = element.getBoundingClientRect();
      const box = element.querySelector('input')!.getBoundingClientRect();
      const bar = element.closest('.bar')!;
      const others = [...bar.querySelectorAll('button')]
        .filter((b) => getComputedStyle(b).visibility !== 'hidden' && !b.closest('[hidden]'))
        .map((b) => b.getBoundingClientRect())
        .filter((o) => o.width > 0);
      // The gap to the nearest other target, along whichever side is apart.
      const gaps = others.map((o) =>
        Math.max(o.left - r.right, r.left - o.right, o.top - r.bottom, r.top - o.bottom),
      );
      const firstRow = [...bar.querySelectorAll('button.more')]
        .filter((b) => getComputedStyle(b).visibility !== 'hidden')
        .map((b) => b.getBoundingClientRect().top);
      const options = bar.querySelector('.options')!.getBoundingClientRect();
      return {
        height: r.height,
        width: r.width,
        box: { width: box.width, height: box.height },
        gap: Math.min(...gaps),
        top: r.top,
        edgeTops: firstRow,
        optionsTop: options.top,
        native: element.querySelector('input')!.type,
      };
    });
    expect(geometry.native).toBe('checkbox');
    expect(geometry.height).toBeGreaterThanOrEqual(56);
    expect(geometry.box).toEqual({ width: 28, height: 28 });
    expect(geometry.gap, 'at least 8 px from every other button').toBeGreaterThanOrEqual(8);
    if (!phone) {
      // 1280 px: the tree is 900-1,239 px wide, so the bar has two rows and
      // the switch is in the first, beside the edge buttons.
      expect(geometry.top).toBeLessThan(geometry.optionsTop);
    }
    // Phone: the sheet opened, so the chunk is on its way. Wide: focus on the
    // switch (or a pointer over it) asks for it.
    if (!phone) {
      expect(requests).toEqual([]);
      await everyoneBox(page).focus();
    }
    await expect.poll(() => requests.filter((url) => url.endsWith('.js')).length).toBe(1);
    await expect(everyoneBox(page)).not.toBeChecked();
    expect(await wholeRuns(page)).toBeNull();
    // A file of its own, of at most 20 kB gzipped (the usual view never loads it).
    const script = requests.find((url) => url.endsWith('.js'))!;
    const bytes = await page.evaluate(
      async (src) => [...new Uint8Array(await (await fetch(src)).arrayBuffer())],
      script,
    );
    expect(gzipSync(Buffer.from(bytes), { level: 9 }).length).toBeLessThanOrEqual(20 * 1000);
    await expectComfortable(page);
    await closeViewSheet(page);
  });

  test('shows everyone, keeps the centred card, and a press only moves the view', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(240_000);
    const phone = isPhone(testInfo);
    const { admin } = await signIn(site, page);
    const family = await familyOf(admin);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await ready(page);

    // P1: on keeps the centred card exactly where it is.
    await openViewSheet(page);
    await settleView(page);
    const standard = await focusRect(page);
    await pressEveryone(page, true);
    await settleView(page);
    expectSameRect(standard, await focusRect(page), 'P1, switching on');
    await expect(everyoneBox(page)).toBeChecked();
    await expect(liveText(page)).toHaveText(
      hu('tree.everyone.shown', { n: family.tree.persons.length }),
    );
    await expect(page.locator('.tree[data-focus] svg.canvas')).toHaveAttribute(
      'aria-label',
      new RegExp(
        `^Mindenki a fán: ${family.tree.persons.length}\u00a0személy, \\d+\u00a0nemzedék$`,
      ),
    );
    // The generation buttons go; zoom, Képernyőre igazítás and Középre stay.
    await expect(page.locator('.tree[data-focus] .bar .generations')).toBeHidden();
    await expect(page.locator('.tree[data-focus] .bar .zoom-centre')).toBeVisible();
    await expect(page.locator('.tree[data-focus] .bar .zoom-fit')).toBeVisible();
    await closeViewSheet(page);
    if (phone) {
      // While on, the closed "Nézet" button says so in a word.
      await expect(viewButton(page)).toContainText(hu('tree.everyone.mark'));
    }
    await settleView(page);
    // The edges say where they go in a word; the count is in their label.
    for (const side of ['left', 'right', 'up', 'down'] as const) {
      const button = edgeButton(page, side);
      if (await button.isDisabled()) continue;
      await expect(button).toHaveText(hu(`tree.edge.${side}`));
      await expect(button).toHaveAttribute('aria-label', /\d+/);
    }
    await expectComfortable(page);
    await screenshot(page, testInfo, 'whole-01-on');
    const runs = await wholeRuns(page);
    expect(runs).toBe(1);

    // P2: a press on another card changes the address, the panel and the
    // heading, moves the view to that card, and moves no card on the map.
    const shown = await cardsOnScreen(page);
    const target = shown.find((c) => c.kind === 'card' && !c.focus && c.inView);
    if (!target) throw new Error('no other card in view');
    const others = shown.filter((c) => c.id !== target.id).slice(0, 10);
    await page.mouse.click((target.left + target.right) / 2, (target.top + target.bottom) / 2);
    await expect(focused(page)).toHaveAttribute('data-person', target.id);
    expect(new URL(page.url()).pathname).toBe(`/tree/${target.id}`);
    const targetName = family.name(target.id).hu;
    await expect(page.locator('main h1')).toHaveText(hu('tree.title', { name: targetName }));
    if (phone) await expect(page.locator('a.peek')).toContainText(targetName.split(' ')[0]!);
    else
      await expect(
        page.getByRole('complementary', { name: hu('person.panel') }).locator('a.who'),
      ).toContainText(targetName);
    await settleView(page);
    expect(await wholeRuns(page), 'P2: a press lays nothing out').toBe(runs);
    const after = new Map((await cardsOnScreen(page)).map((c) => [c.id, c.place]));
    for (const other of others) {
      if (after.has(other.id)) expect(after.get(other.id), other.id).toBe(other.place);
    }
    // It ends at the "Középre" position of that card.
    const pressed = await treeView(page).locator('.world').getAttribute('transform');
    await press(page, '.zoom-centre');
    await settleView(page);
    expect(await treeView(page).locator('.world').getAttribute('transform')).toBe(pressed);

    // Everyone of the family is reachable with the edge buttons alone:
    // brothers' and sisters' children, in-laws' parents, everybody.
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const { seen, presses } = await sweepWithEdges(page);
    const missing = family.tree.persons.map((p) => p.id).filter((id) => !seen.has(id));
    expect(missing, `not reached with ${presses} presses of the edge buttons`).toEqual([]);
    // Shown on the whole map and not in the usual view: a sibling's child
    // and an in-law's parent of the home person.
    const home = family.persons.get(HOME)!;
    const siblings = (family.families.get(home.famc[0] ?? '')?.children ?? []).filter(
      (id) => id !== HOME,
    );
    const nephews = siblings.flatMap((id) =>
      (family.persons.get(id)?.fams ?? []).flatMap((f) => family.families.get(f)?.children ?? []),
    );
    // An in-law's parents: of a couple whose partners both have parents,
    // the second partner's (the couple hangs under the first one's).
    const inLawParents = family.tree.families.flatMap((f): string[] => {
      const [first, second] = f.partners;
      const parentsOf = (id: string | null): (string | null)[] =>
        family.families.get(family.persons.get(id ?? '')?.famc[0] ?? '')?.partners ?? [];
      if (parentsOf(first).length === 0) return [];
      return parentsOf(second).filter((q): q is string => q !== null);
    });
    expect(nephews.length, 'the sample tree has a sibling with children').toBeGreaterThan(0);
    expect(inLawParents.length, 'the sample tree has an in-law with parents').toBeGreaterThan(0);
    for (const id of [...nephews, ...inLawParents]) expect(seen.has(id), id).toBe(true);
    expect(await wholeRuns(page), 'browsing lays nothing out').toBe(runs);

    // P3 and the rest of the page's rules with the whole map on the screen.
    const audit = await auditScreen(page, 'whole tree', { maxStops: 60 });
    expect(audit.problems).toEqual([]);

    // P1: off keeps the centred card too, and the usual view is back.
    // (After the walk the centred person is far away: "Középre" first.)
    await press(page, '.zoom-centre');
    await settleView(page);
    await openViewSheet(page);
    await settleView(page);
    const wholeRect = await focusRect(page);
    await pressEveryone(page, false);
    await settleView(page);
    expectSameRect(wholeRect, await focusRect(page), 'P1, switching off');
    await expect(liveText(page)).toHaveText(hu('tree.everyone.hidden'));
    await expect(page.locator('.tree[data-focus] .bar .generations')).toBeVisible();
    await expect(page.locator('.tree[data-focus] svg.canvas')).toHaveAttribute(
      'aria-label',
      hu('site.name'),
    );
    await closeViewSheet(page);
    if (phone) await expect(viewButton(page)).toHaveText(hu('tree.view'));
  });

  test('after the switch is turned off, the usual view behaves as the usual view (phone sheet)', async ({
    page,
    site,
  }, testInfo) => {
    // On a phone "Középre" in the open sheet centres the card for the
    // shorter tree, and closing the sheet centres it again for the taller
    // one. After the whole map was on and off, it must do the same: the
    // switch keeps the card in place only for its own change.
    test.skip(!isPhone(testInfo), "the sheet is the narrow bar's");
    const { member } = await signIn(site, page);
    const person = 'I6';
    const world = () => page.locator('.tree[data-focus] .world').getAttribute('transform');
    const centreAndClose = async (): Promise<string | null> => {
      await openViewSheet(page);
      await page.locator('.tree[data-focus] .bar .zoom-centre').click();
      await settleView(page);
      await closeViewSheet(page);
      await settleView(page);
      return world();
    };

    await page.goto(`/tree/${person}`);
    await expect(focused(page)).toHaveAttribute('data-person', person);
    await ready(page);
    await openViewSheet(page);
    await pressEveryone(page, true);
    await closeViewSheet(page);
    await settleView(page);
    // Moved by hand, then the switch off again.
    const stage = (await page.locator('.tree[data-focus] .stage').boundingBox())!;
    await page.mouse.move(stage.x + stage.width / 2, stage.y + stage.height / 2);
    await page.mouse.down();
    await page.mouse.move(stage.x + stage.width / 2 - 60, stage.y + stage.height / 2 - 40, {
      steps: 6,
    });
    await page.mouse.up();
    await settleView(page);
    await openViewSheet(page);
    await pressEveryone(page, false);
    await closeViewSheet(page);
    await settleView(page);
    const after = await centreAndClose();

    // The same person in the usual view of a new visit.
    const fresh = await site.newDevice();
    await site.signIn(fresh.context(), member);
    await fresh.goto(`/tree/${person}`);
    await expect(focused(fresh)).toHaveAttribute('data-person', person);
    await ready(fresh);
    await openViewSheet(fresh);
    await fresh.locator('.tree[data-focus] .bar .zoom-centre').click();
    await settleView(fresh);
    await closeViewSheet(fresh);
    await settleView(fresh);
    expect(after).toBe(await fresh.locator('.tree[data-focus] .world').getAttribute('transform'));
  });

  test('lasts for the visit: the person page and a reload keep it, a new visit starts off', async ({
    page,
    site,
  }) => {
    const { member } = await signIn(site, page);
    await page.goto('/');
    await ready(page);
    await openViewSheet(page);
    await pressEveryone(page, true);
    await closeViewSheet(page);
    await openPerson(page, HOME);
    await page.goto('/');
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    await page.reload();
    await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
    await openViewSheet(page);
    await expect(everyoneBox(page)).toBeChecked();
    await closeViewSheet(page);

    // Another browser (a new visit) of the same account starts with the usual view.
    const other = await site.newDevice();
    await site.signIn(other.context(), member);
    const requests = chunkRequests(other);
    await other.goto('/');
    await expect(focused(other)).toHaveAttribute('data-person', HOME);
    await ready(other);
    expect(await wholeRuns(other)).toBeNull();
    expect(requests).toEqual([]);
  });

  test('says so, and offers to try again, when its code cannot be fetched', async ({
    page,
    site,
    problems,
  }) => {
    // A new version deployed meanwhile: the old chunk is gone.
    problems.allow(CHUNK);
    problems.allow(/whole-tree|Failed to fetch dynamically imported module|ERR_FAILED/);
    await signIn(site, page);
    await page.goto('/');
    await ready(page);
    await page.route(CHUNK, (route) => route.abort('failed'));
    await openViewSheet(page);
    const standard = await focusRect(page);
    await everyoneLabel(page).locator('span').click();
    await expect(liveText(page)).toContainText(hu('tree.everyone.failed'));
    await expect(everyoneBox(page)).not.toBeChecked();
    expect(await wholeRuns(page)).toBeNull();
    expectSameRect(standard, await focusRect(page), 'the usual view stays');

    // The message can be put away, and goes when the view is moved on.
    await liveText(page)
      .getByRole('button', { name: hu('tree.everyone.close') })
      .click();
    await expect(liveText(page)).not.toContainText(hu('tree.everyone.failed'));
    await everyoneLabel(page).locator('span').click();
    await expect(liveText(page)).toContainText(hu('tree.everyone.failed'));
    // The message stands at the bottom of the tree, away from the centred
    // card at the top (a press on a card or a move of the map puts it away).
    const note = await liveText(page).locator('.message').boundingBox();
    const stage = await page.locator('.tree[data-focus] .stage').boundingBox();
    expect(
      note && stage && Math.abs(note.y + note.height + 8 - (stage.y + stage.height)) <= 1,
      `at the bottom of the tree: ${JSON.stringify(note)} in ${JSON.stringify(stage)}`,
    ).toBe(true);

    // "Próbálja újra" loads the page anew (the old chunk will not come
    // back), and the switch, kept for the visit, brings the whole map.
    await page.unroute(CHUNK);
    const loaded = page.waitForEvent('load');
    await liveText(page)
      .getByRole('button', { name: hu('common.retry') })
      .click();
    await loaded;
    await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
    await openViewSheet(page);
    await expect(everyoneBox(page)).toBeChecked();
    await expect(liveText(page)).not.toContainText(hu('tree.everyone.failed'));
  });

  test('the switch stays under the finger that ticks it, at A and A+, on four widths', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    const phone = isPhone(testInfo);
    await signIn(site, page);
    // A desktop beside the side panel (1,280: two-row bar) and a 1,024 px
    // window (the switch in the "Nézet" sheet); phones of 390 and 360 px.
    const sizes = phone
      ? [
          { width: 390, height: 844 },
          { width: 360, height: 780 },
        ]
      : [
          { width: 1280, height: 800 },
          { width: 1024, height: 768 },
        ];
    for (const textSize of ['normal', 'large'] as const) {
      for (const size of sizes) {
        await page.setViewportSize(size);
        await page.goto('/');
        await ready(page);
        if ((await page.locator('html').getAttribute('data-text-size')) !== textSize) {
          await page.getByRole('button', { name: hu(`bar.textSize.${textSize}`) }).click();
          await expect(page.locator('html')).toHaveAttribute('data-text-size', textSize);
          await page.waitForLoadState('networkidle');
        }
        await openViewSheet(page);
        await settleView(page);
        // pressEveryone checks that the switch keeps its place and size.
        await pressEveryone(page, true);
        await settleView(page);
        await pressEveryone(page, false);
        await closeViewSheet(page);
      }
    }
  });

  test('speaks English too, and re-lays out at A+ with the centred card in place', async ({
    page,
    site,
  }) => {
    const { admin } = await signIn(site, page, 'en');
    const family = await familyOf(admin);
    await page.goto('/');
    await ready(page);
    await openViewSheet(page);
    await expect(everyoneLabel(page)).toHaveText(en('tree.everyone'));
    await expect(page.locator('.tree[data-focus] .bar .options[role="group"]')).toHaveAttribute(
      'aria-label',
      en('tree.view.label'),
    );
    await pressEveryone(page, true);
    await expect(liveText(page)).toHaveText(
      en('tree.everyone.shown', { n: family.tree.persons.length }),
    );
    await closeViewSheet(page);
    if ((await viewButton(page).count()) > 0) {
      await expect(viewButton(page)).toContainText(en('tree.everyone.mark'));
    }
    await settleView(page);
    for (const side of ['left', 'right', 'up', 'down'] as const) {
      const button = edgeButton(page, side);
      if (!(await button.isDisabled())) await expect(button).toHaveText(en(`tree.edge.${side}`));
    }
    // A data, text size or language change lays the map out again, and the
    // centred card keeps its middle on the screen.
    const runs = (await wholeRuns(page)) ?? 0;
    const before = await focusRect(page);
    await page.getByRole('button', { name: text('en', 'bar.textSize.large') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await expect.poll(() => wholeRuns(page)).toBeGreaterThan(runs);
    await settleView(page);
    const after = await focusRect(page);
    expect(
      near(before.left + before.width / 2, after.left + after.width / 2) &&
        near(before.top + before.height / 2, after.top + after.height / 2),
      `the centre of the card stays: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`,
    ).toBe(true);
    // At A+ the English label takes two lines, within the 56 px of its row:
    // the bar (and the room for the tree) is as high as without the switch.
    await openViewSheet(page);
    const label = await everyoneLabel(page).boundingBox();
    const edges = await page
      .locator('.tree[data-focus] .bar button.more')
      .evaluateAll((buttons) => buttons.map((b) => b.getBoundingClientRect().height));
    expect(label!.height, 'the switch is no higher than the edge buttons').toBeLessThanOrEqual(
      Math.max(...edges) + 0.01,
    );
    await closeViewSheet(page);
    await page.getByRole('button', { name: text('en', 'bar.textSize.normal') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
    await page.waitForLoadState('networkidle');
  });
});

test.describe('the whole tree on the 2,000-person tree', () => {
  test.use({ tree: 'big' });

  test('keeps the keyboard on the switch while the map is laid out', async ({ page, site }) => {
    test.setTimeout(120_000);
    await signIn(site, page);
    await page.goto('/');
    await ready(page);
    await openViewSheet(page);
    await settleView(page);
    await everyoneBox(page).focus();
    // Whether the switch said that it waits (more than 300 people: it does).
    await page.evaluate(() => {
      const input = document.querySelector('.tree[data-focus] .everyone input')!;
      const state = window as unknown as { __waited?: boolean };
      state.__waited = false;
      new MutationObserver(() => {
        if (input.getAttribute('aria-disabled') === 'true') state.__waited = true;
      }).observe(input, { attributes: true, attributeFilter: ['aria-disabled'] });
    });
    await page.keyboard.press('Space');
    await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
    await settleView(page);
    expect(
      await page.evaluate(() => (window as unknown as { __waited?: boolean }).__waited),
      'the switch said that it waits',
    ).toBe(true);
    await expect(everyoneBox(page)).toBeFocused();
    await expect(everyoneBox(page)).toBeChecked();
    await expect(everyoneBox(page)).not.toHaveAttribute('aria-disabled', 'true');
    // Space again turns it off, from where the keyboard is.
    await page.keyboard.press('Space');
    await page.locator('.tree[data-focus]:not([data-whole])').waitFor({ timeout: 60_000 });
    await expect(everyoneBox(page)).toBeFocused();
    await closeViewSheet(page);
  });

  test('lays out with a worded wait, culls while dragging, jumps from a reference card', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    const phone = isPhone(testInfo);
    const { admin } = await signIn(site, page);
    const family = await familyOf(admin);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await ready(page);
    // Everything the live region says, as it says it.
    await page.evaluate(() => {
      const said: string[] = [];
      (window as unknown as { __said: string[] }).__said = said;
      const note = document.querySelector('.tree[data-focus] .whole-note')!;
      new MutationObserver(() => said.push(note.textContent?.trim() ?? '')).observe(note, {
        childList: true,
        subtree: true,
        characterData: true,
      });
    });
    await openViewSheet(page);
    await settleView(page);
    const standard = await focusRect(page);
    await pressEveryone(page, true);
    await settleView(page);
    expectSameRect(standard, await focusRect(page), 'P1 on the big tree');
    const said = await page.evaluate(() => (window as unknown as { __said: string[] }).__said);
    expect(said, 'a line says what is going on while the map is made').toContain(
      hu('tree.everyone.loading'),
    );
    await expect(liveText(page)).toHaveText(hu('tree.everyone.shown', { n: 2000 }));
    await closeViewSheet(page);
    await settleView(page);
    const runs = await wholeRuns(page);
    await screenshot(page, testInfo, 'whole-02-big');

    // Only the cards near the window are in the page while somebody drags
    // the map 3,000 px.
    const stage = (await page.locator('.tree[data-focus] .stage').boundingBox())!;
    const limit = phone ? 15 : 40;
    const counts: number[] = [];
    let dragged = 0;
    const y = stage.y + stage.height / 2;
    while (dragged < 3000) {
      const from = stage.x + stage.width - 30;
      const to = stage.x + 30;
      await page.mouse.move(from, y);
      await page.mouse.down();
      for (let x = from; x > to; x -= 40) {
        await page.mouse.move(x, y);
        counts.push(
          await page
            .locator('.tree[data-focus] .cards a.card, .tree[data-focus] .cards a.reference')
            .count(),
        );
      }
      await page.mouse.up();
      dragged += from - to;
    }
    expect(
      Math.max(...counts),
      `cards in the page while dragging: ${counts.join(' ')}`,
    ).toBeLessThanOrEqual(limit);
    expect(Math.min(...counts)).toBeGreaterThan(0);
    console.log(
      `[whole-tree] ${testInfo.project.name}: cards in the page during a ${dragged} px drag: ` +
        `${Math.min(...counts)}-${Math.max(...counts)} (limit ${limit})`,
    );
    expect(await wholeRuns(page), 'dragging lays nothing out').toBe(runs);

    // P4: "Középre" brings the centred person back after a long drag.
    await settleView(page);
    await press(page, '.zoom-centre');
    await settleView(page);
    const centred = (await cardsOnScreen(page)).find((c) => c.focus);
    expect(centred?.inView, 'the centred card is back in view').toBe(true);

    // A "máshol a fán" card leads to the person's one real card.
    await page.emulateMedia({ reducedMotion: 'reduce' });
    let reference = (await cardsOnScreen(page)).find((c) => c.kind === 'reference' && c.inView);
    for (let i = 0; !reference && i < 120; i++) {
      const side = i < 60 ? 'right' : 'left';
      if (await edgeButton(page, side).isDisabled()) {
        if (await edgeButton(page, 'down').isDisabled()) break;
        await edgeButton(page, 'down').click();
      } else {
        await edgeButton(page, side).click();
      }
      await settleView(page);
      reference = (await cardsOnScreen(page)).find((c) => c.kind === 'reference' && c.inView);
    }
    if (!reference) throw new Error('no "máshol a fán" card found with the edge buttons');
    await screenshot(page, testInfo, 'whole-04-reference');
    const label = await page
      .locator(`.tree[data-focus] a.reference[data-reference="${reference.id}"]`)
      .first()
      .getAttribute('aria-label');
    expect(label).toContain(hu('tree.reference.label', { name: '', years: '' }).split('. ')[1]);
    await expect(
      page.locator(`.tree[data-focus] a.reference[data-reference="${reference.id}"]`).first(),
    ).toContainText(hu('tree.reference.short'));
    await page.mouse.click(
      (reference.left + reference.right) / 2,
      (reference.top + reference.bottom) / 2,
    );
    await expect(focused(page)).toHaveAttribute('data-person', reference.id);
    expect(new URL(page.url()).pathname).toBe(`/tree/${reference.id}`);
    await settleView(page);
    const real = (await cardsOnScreen(page)).find((c) => c.focus);
    expect(real?.kind).toBe('card');
    expect(real?.inView, 'the real card is in view').toBe(true);
    expect(await wholeRuns(page), 'a reference card lays nothing out').toBe(runs);

    // Samples of the big tree: anybody chosen (by address, as Keresés does)
    // is on the map, in view and centred; separate branches included.
    const samples = ['I1', 'I19', 'I20', 'I32', 'I38', 'I52', 'I96', 'I1999'].filter((id) =>
      family.persons.has(id),
    );
    for (const id of samples) {
      await page.goto(`/tree/${id}`);
      await expect(focused(page)).toHaveAttribute('data-person', id);
      await expect(page.locator('.tree[data-focus][data-whole]')).toBeVisible();
      await settleView(page);
      const card = (await cardsOnScreen(page)).find((c) => c.focus);
      expect(card?.inView, `${id} is in view`).toBe(true);
    }
  });

  test('edge buttons with words fit a 390 px phone at A+, and reduced motion jumps', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(240_000);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await signIn(site, page, 'hu', 'large');
    await page.goto('/');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await ready(page);
    await openViewSheet(page);
    await pressEveryone(page, true);
    await closeViewSheet(page);
    await settleView(page);
    const overflow = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>('.tree[data-focus] .bar button.more')].map(
        (button) => ({
          side: button.className,
          scroll: button.scrollWidth,
          client: button.clientWidth,
          label: button.getAttribute('aria-label') ?? '',
        }),
      ),
    );
    for (const button of overflow) {
      expect(button.scroll, `${button.side} overflows`).toBeLessThanOrEqual(button.client);
      expect(button.label).toMatch(/\d+/);
    }
    expect(await barProblems(page)).toEqual([]);
    await screenshot(page, testInfo, 'whole-03-large');
    if (isPhone(testInfo)) {
      // A narrower phone: the words still fit.
      await page.setViewportSize({ width: 360, height: 780 });
      await settleView(page);
      const narrow = await page.evaluate(() =>
        [...document.querySelectorAll<HTMLElement>('.tree[data-focus] .bar button.more')].map(
          (button) => ({
            side: button.className,
            scroll: button.scrollWidth,
            client: button.clientWidth,
          }),
        ),
      );
      for (const button of narrow) {
        expect(button.scroll, `${button.side} overflows at 360 px`).toBeLessThanOrEqual(
          button.client,
        );
      }
      expect(await barProblems(page)).toEqual([]);
      await page.setViewportSize({ width: 390, height: 844 });
      await settleView(page);
    }

    // Reduced motion: a press jumps (one step) and nothing fades in.
    const target = (await cardsOnScreen(page)).find(
      (c) => c.kind === 'card' && !c.focus && c.inView,
    );
    if (!target) throw new Error('no other card in view');
    await page.evaluate(() => {
      const world = document.querySelector('.tree[data-focus] .world')!;
      const steps: string[] = [];
      (window as unknown as { __steps: string[] }).__steps = steps;
      new MutationObserver(() => steps.push(world.getAttribute('transform') ?? '')).observe(world, {
        attributes: true,
        attributeFilter: ['transform'],
      });
    });
    await page.mouse.click((target.left + target.right) / 2, (target.top + target.bottom) / 2);
    await expect(focused(page)).toHaveAttribute('data-person', target.id);
    await settleView(page);
    const steps = await page.evaluate(() => (window as unknown as { __steps: string[] }).__steps);
    expect(new Set(steps).size, `transforms on the way: ${steps.join(' | ')}`).toBeLessThanOrEqual(
      1,
    );
    const animations = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '.tree[data-focus] .cards a.card, .tree[data-focus] .cards a.reference',
        ),
      ]
        .map((element) => getComputedStyle(element.closest('.card, .reference')!).animationName)
        .filter((name) => name !== 'none'),
    );
    expect(animations).toEqual([]);
    // P3: names never under 16 px at the smallest zoom.
    await openViewSheet(page);
    for (let i = 0; i < 8; i++) await page.locator('.tree[data-focus] .bar .zoom-out').click();
    await closeViewSheet(page);
    await settleView(page);
    const smallest = await page.evaluate(() => {
      let min = Infinity;
      for (const name of document.querySelectorAll('.tree[data-focus] .cards text.name')) {
        const height = (name as SVGTextElement).getBoundingClientRect().height;
        const px = Number(name.getAttribute('font-size'));
        const k = Number(document.querySelector('.tree[data-focus]')?.getAttribute('data-scale'));
        min = Math.min(min, px * k);
        void height;
      }
      return min;
    });
    expect(smallest).toBeGreaterThanOrEqual(15.99);
  });
});
