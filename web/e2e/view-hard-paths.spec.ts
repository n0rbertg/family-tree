// The view-only site's harder paths: failures, focus, short windows. In a real
// browser against the real server (small sample tree, invented people).
//
//   - a page that cannot start says so, in both languages, instead of an
//     empty page (a broken bundle, a browser too old for it);
//   - the failure paths of the tree: the first load during a restart (502),
//     a refresh that fails (the note that the copy may be old), a session
//     that ends elsewhere (and the way back to the address after a new
//     invite), a person deleted while shown, a burst of visibility changes;
//   - a phone's sheet: "Bezárás" and Escape leave it for the tree in one
//     press, however many relatives were opened on the way;
//   - the keyboard focus after a card, a chip or a relative was chosen;
//   - short and zoomed windows: the tree keeps a usable height, the bar
//     never scrolls sideways at A+, the page does not scroll by a few pixels;
//   - the title of the tab names the screen; headings in order; the dagger
//     spoken as a word.
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts); a test allows only what it causes on purpose.
import type { Page, TestInfo } from '@playwright/test';
import type { ViewModel } from '../src/lib/tree/model';
import { ADMIN_PASSWORD, expect, screenshot, test } from './support/app';
import { ORIGIN } from './support/settings';
import { en, hu } from './support/texts';
import { HOME, card, focused, openTree, settleTree, signIn } from './support/walk';

const FATHER = 'I6';
const GRANDFATHER = 'I1';

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';

// A photo or a font still on its way when the screen changes is cancelled by
// the browser: no fault (the same allowance as the other specs).
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/(api\/media\/[0-9a-f]{64}\/(avatar|thumb)|assets\/[^/]+\.woff2)$/,
  );
});
const BUNDLE = /\/assets\/index-[^/]+\.js$/;

/** Makes the tab look hidden and visible again: the tree is asked for again. */
async function revisit(page: Page): Promise<void> {
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
}

test.describe('a page that cannot start', () => {
  test('says so in both languages when the bundle cannot run', async ({ page, problems }) => {
    // Stands for a browser that cannot read the bundle (a syntax it does not
    // know), and for a download that broke.
    problems.allow(/./);
    await page.route(BUNDLE, (route) =>
      route.fulfill({ status: 200, contentType: 'text/javascript', body: 'let x = ;' }),
    );
    await page.goto('/');
    const box = page.locator('#start-failed');
    await expect(box).toBeVisible({ timeout: 15_000 });
    await expect(box.getByRole('heading', { name: hu('common.startFailed') })).toBeVisible();
    await expect(box.getByRole('heading', { name: en('common.startFailed') })).toBeVisible();
    await expect(box).toContainText(hu('common.startFailed.lead'));
    await expect(box).toContainText(en('common.startFailed.lead'));
    await expect(
      box.getByRole('link', { name: `${hu('common.reload')} / ${en('common.reload')}` }),
    ).toBeVisible();
    expect(problems.csp).toEqual([]);
  });

  test('says so at once in a browser that lacks what the app uses', async ({
    page,
    problems,
  }, testInfo) => {
    problems.allow(/./);
    // A browser of 2021: no Array.prototype.findLastIndex (ES2023).
    await page.addInitScript(() => {
      // @ts-expect-error -- taken away on purpose
      delete Array.prototype.findLastIndex;
    });
    const started = Date.now();
    await page.goto('/');
    const box = page.locator('#start-failed');
    await expect(box).toBeVisible();
    // Not after the delay a slow connection gets: the page knows already.
    expect(Date.now() - started).toBeLessThan(5_000);
    await expect(box).toContainText(hu('common.startFailed.lead'));
    await expect(page.locator('.shell, main.card')).toHaveCount(0);
    expect(problems.csp).toEqual([]);
    await screenshot(page, testInfo, 'review-start-failed');
  });

  test('a normal start leaves nothing of it in the page', async ({ page }) => {
    await page.goto('/');
    await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
    await expect(page.locator('#start-failed')).toHaveCount(0);
    await expect(page).toHaveTitle(`${hu('welcome.title')} – ${hu('site.name')}`);
  });
});

test.describe('the failure paths of the tree', () => {
  test.use({ tree: 'small' });

  test('the first load during a restart says so and tries again', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b502\b.*\/api\/tree/);
    problems.allow(/status of 502/);
    await signIn(site, page);
    // nginx answers 502 while the container restarts.
    await page.route('**/api/tree', (route) =>
      route.fulfill({ status: 502, contentType: 'text/html', body: '<p>restarting</p>' }),
    );
    await page.goto('/');
    await expect(
      page.getByRole('heading', { level: 1, name: hu('tree.failed.title') }),
    ).toBeVisible();
    await expect(page.getByText(hu('tree.restarting'))).toBeVisible();
    await page.unroute('**/api/tree');
    await page.getByRole('button', { name: hu('common.retry') }).click();
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
  });

  test('a restart while the page asks who this is is not blamed on the connection', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b502\b.*\/api\/me/);
    problems.allow(/status of 502/);
    await signIn(site, page);
    await page.route('**/api/me', (route) =>
      route.fulfill({ status: 502, contentType: 'text/html', body: '<p>restarting</p>' }),
    );
    await page.goto('/');
    await expect(page.getByRole('heading', { level: 1, name: hu('offline.title') })).toBeVisible();
    await expect(page.getByText(hu('tree.restarting'))).toBeVisible();
    await expect(page.getByText(hu('offline.lead'))).toHaveCount(0);
    await page.unroute('**/api/me');
    await page.getByRole('button', { name: hu('common.retry') }).click();
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
  });

  test('a refresh that fails says the copy may be old, until one works', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b502\b.*\/api\/tree/);
    problems.allow(/status of 502/);
    await signIn(site, page);
    await openTree(page, HOME, '/');
    await page.waitForLoadState('networkidle');
    const note = page.getByRole('status').filter({ hasText: hu('tree.stale') });
    await expect(note).toHaveCount(0);
    await page.route('**/api/tree', (route) =>
      route.fulfill({ status: 502, contentType: 'text/html', body: '<p>restarting</p>' }),
    );
    await revisit(page);
    await expect(note).toBeVisible();
    // The tree that was there stays.
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await page.unroute('**/api/tree');
    await note.getByRole('button', { name: hu('common.retry') }).click();
    await expect(note).toHaveCount(0);
  });

  test('a burst of visibility changes asks for the tree at most twice', async ({ page, site }) => {
    await signIn(site, page);
    await openTree(page, HOME, '/');
    await page.waitForLoadState('networkidle');
    let asked = 0;
    page.on('request', (request) => {
      if (new URL(request.url()).pathname === '/api/tree') asked += 1;
    });
    await page.evaluate(() => {
      for (let i = 0; i < 30; i += 1) document.dispatchEvent(new Event('visibilitychange'));
    });
    await page.waitForLoadState('networkidle');
    await page.waitForTimeout(500);
    expect(asked).toBeGreaterThanOrEqual(1);
    expect(asked).toBeLessThanOrEqual(2);
  });

  test('a session that ends elsewhere goes to Welcome, and a new invite comes back', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b401\b.*\/api\/(tree|people)/);
    problems.allow(/status of 401/);
    const { admin, member } = await signIn(site, page);
    await page.goto(`/person/${FATHER}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács János' })).toBeVisible();
    await page.waitForLoadState('networkidle');
    // The device is signed out from another one (the same session, ended there).
    await member.client.ok('POST', '/api/signout');
    await revisit(page);
    await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
    // A new invite, opened in the same tab.
    const invite = await site.newInvite(admin, member.account.id);
    await page.goto(invite.link);
    await page.getByRole('button', { name: /^Belépés/ }).click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács János' })).toBeVisible();
  });

  test('a person deleted elsewhere while shown gives the friendly "not in the tree"', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b404\b.*\/api\/people\//);
    problems.allow(/status of 404/);
    const { admin } = await signIn(site, page);
    await admin.client.ok('POST', '/api/admin/stepup', { password: ADMIN_PASSWORD });
    const before = await admin.client.ok<ViewModel>('GET', '/api/tree');
    const added = await admin.client.ok<{ rev: number; person: string }>(
      'POST',
      `/api/people/${HOME}/relatives`,
      {
        rev: before.rev,
        relation: 'child',
        new: { given: 'Boglárka', surname: 'Kovács' },
        otherParentUnknown: true,
      },
    );
    await page.goto(`/person/${added.person}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács Boglárka' })).toBeVisible();
    await page.waitForLoadState('networkidle');
    const now = await admin.client.ok<ViewModel>('GET', '/api/tree');
    await admin.client.ok('POST', `/api/people/${added.person}/delete`, { rev: now.rev });
    await revisit(page);
    await expect(
      page.getByRole('heading', { level: 1, name: hu('missing.person.title') }),
    ).toBeVisible();
  });
});

test.describe('a phone sheet', () => {
  test.use({ tree: 'small' });

  test('"Bezárás" leaves the sheet for the tree in one press, also after relatives', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the sheet is the phone’s');
    await signIn(site, page);
    await openTree(page, FATHER);
    await page.locator('a.peek').click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
    // Two relatives deep.
    await page.locator(`a.chip[data-person="${GRANDFATHER}"]`).click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${GRANDFATHER}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács István' })).toBeFocused();
    await page.locator(`a.chip[data-person="${FATHER}"]`).first().click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}`);
    await page.getByRole('link', { name: hu('person.close') }).click();
    // The tree, centred on the person the sheet showed.
    await expect(page).toHaveURL(`${ORIGIN}/tree/${FATHER}`);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);

    // Straight from the tree and back: a step back, not a new step, so that
    // the history does not fill up with sheets (Forward opens it again).
    const entries = await page.evaluate(() => history.length);
    await page.locator('a.peek').click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.getByRole('link', { name: hu('person.close') }).click();
    await expect(page).toHaveURL(`${ORIGIN}/tree/${FATHER}`);
    await expect(page.getByRole('dialog')).toHaveCount(0);
    expect(await page.evaluate(() => history.length)).toBe(entries + 1);
    await page.goForward();
    await expect(page.getByRole('dialog')).toBeVisible();
  });

  test('Escape closes the sheet as "Bezárás" does', async ({ page, site }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the sheet is the phone’s');
    await signIn(site, page);
    await page.goto(`/person/${GRANDFATHER}`);
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page).toHaveURL(`${ORIGIN}/tree/${GRANDFATHER}`);
    await expect(page.getByRole('dialog')).toHaveCount(0);
  });
});

test.describe('the keyboard focus', () => {
  test.use({ tree: 'small' });

  test('follows the person chosen with Enter on a card or a chip', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'cards and the panel with a keyboard: the desktop');
    await signIn(site, page);
    await openTree(page, HOME, '/');
    await settleTree(page);
    // Enter on a card: the old card is gone with the old layout.
    await card(page, FATHER).focus();
    await page.keyboard.press('Enter');
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(focused(page)).toBeFocused();
    await settleTree(page);
    // Enter on a chip of the panel.
    const panel = page.getByRole('complementary', { name: hu('person.panel') });
    await panel.locator(`a.chip[data-person="${GRANDFATHER}"]`).focus();
    await page.keyboard.press('Enter');
    await expect(focused(page)).toHaveAttribute('data-person', GRANDFATHER);
    await expect(focused(page)).toBeFocused();
    await settleTree(page);
    await expect(focused(page)).toBeInViewport({ ratio: 1 });
  });

  test('goes to the heading of the next person page', async ({ page, site }) => {
    await signIn(site, page);
    await page.goto(`/person/${FATHER}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács János' })).toBeVisible();
    await page.locator(`a.chip[data-person="${GRANDFATHER}"]`).first().focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(`${ORIGIN}/person/${GRANDFATHER}`);
    await expect(page.getByRole('heading', { level: 1, name: 'Kovács István' })).toBeFocused();
  });

  // Tab pressed quickly, several times within one frame. The
  // focus went from "Megnézem a családfán" down to a child's chip; the browser
  // scrolled the link under the sticky "Bezárás" bar to show the chip, and
  // then the late clearing of the link (which no longer had the focus)
  // scrolled the page back and the chip out of the window.
  test('stays in view when it moves several times within one frame', async ({ page, site }) => {
    await signIn(site, page, 'hu', 'large');
    await page.goto(`/person/${HOME}`);
    await expect(page.locator('.note-text')).not.toHaveText('');
    await page.waitForLoadState('networkidle');
    await page.evaluate(() => document.fonts.ready);
    const link = page.getByRole('link', { name: hu('person.showTree') });
    const chip = page.locator('section[data-group="person.children"] a.chip').first();
    // A key press first, so that the focus that follows counts as the
    // keyboard's (:focus-visible), then back to the heading at the top.
    await page.locator('h1').first().focus();
    await page.keyboard.press('Tab');
    await expect(link).toBeFocused();
    await page.locator('h1').first().focus();
    // The person's note stands above the link on a phone: at A+ the Tab
    // above scrolled down to the link, and the heading's focus scrolls back
    // only as far as it needs. Start at the top.
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(done)));
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
    await expect(page.locator('h1').first()).toBeFocused();
    // Every stop from the heading down to the chip, all before the next frame.
    const visible = await chip.evaluate((target) => {
      const links = [...document.querySelectorAll<HTMLElement>('main a')];
      for (const element of links.slice(0, links.indexOf(target as HTMLElement) + 1)) {
        element.focus();
      }
      return target.matches(':focus-visible');
    });
    expect(visible).toBe(true);
    await expect(chip).toBeFocused();
    await page.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
    await expect(chip).toBeInViewport({ ratio: 1 });
    const box = await chip.evaluate((element) => {
      const { top, bottom } = element.getBoundingClientRect();
      return { top, bottom, height: window.innerHeight };
    });
    expect(box.top).toBeGreaterThanOrEqual(0);
    expect(box.bottom).toBeLessThanOrEqual(box.height);
  });
});

test.describe('the page in words', () => {
  test.use({ tree: 'small' });

  test('the title names the screen; headings are in order; the dagger is a word', async ({
    page,
    site,
  }, testInfo) => {
    await signIn(site, page);
    await openTree(page, HOME, '/');
    await expect(page).toHaveTitle(`${hu('tree.title', { name: 'Kovács Zoltán' })}`);
    if (!isPhone(testInfo)) {
      // The panel's name is its heading, and says in words that it opens the page.
      const panel = page.getByRole('complementary', { name: hu('person.panel') });
      await expect(panel.getByRole('heading', { level: 2 })).toHaveText(/Kovács Zoltán/);
      await expect(panel.locator('a.who')).toContainText(hu('panel.open'));
      await expect(panel.getByRole('heading', { level: 3 }).first()).toBeVisible();
    }
    await page.goto(`/person/${FATHER}`);
    await expect(page).toHaveTitle(`Kovács János – ${hu('site.name')}`);
    const headings = await page
      .locator('main h1, main h2, main h3')
      .evaluateAll((all) => all.map((h) => h.tagName));
    expect(headings[0]).toBe('H1');
    expect(headings).not.toContain('H3');
    // The father of Kovács János died: spoken "elhunyt", not "†".
    const chip = page.locator(`a.chip[data-person="${GRANDFATHER}"]`).first();
    await expect(chip).toHaveAccessibleName(/elhunyt 19\d\d/);
    await expect(chip).not.toHaveAccessibleName(/†/);
    await page.goto('/search');
    await expect(page).toHaveTitle(`${hu('search.title')} – ${hu('site.name')}`);
    await page.goto('/about');
    await expect(page).toHaveTitle(`${hu('about.title')} – ${hu('site.name')}`);
  });
});

/** What is wider or taller than the window, for a failure message. */
async function overflow(page: Page) {
  return page.evaluate(() => {
    const root = document.documentElement;
    const out: string[] = [];
    // Inside a scroll area (or anything that clips) a box may be larger than
    // the window: only what the page itself has to scroll for counts.
    const clipped = (element: Element): boolean => {
      for (let up = element.parentElement; up && up !== document.body; up = up.parentElement) {
        const style = getComputedStyle(up);
        if (style.overflowX !== 'visible' || style.overflowY !== 'visible') return true;
      }
      return false;
    };
    for (const element of document.querySelectorAll('body *')) {
      const position = getComputedStyle(element).position;
      if (clipped(element) && position !== 'absolute' && position !== 'fixed') continue;
      const box = element.getBoundingClientRect();
      if (box.width === 0 && box.height === 0) continue;
      if (box.right > root.clientWidth + 0.5 || box.bottom > window.innerHeight + 0.5) {
        const classes = (element.getAttribute('class') ?? '')
          .split(/\s+/)
          .filter((c) => c && !c.startsWith('svelte-'))
          .join('.');
        out.push(
          `<${element.tagName.toLowerCase()}${classes ? `.${classes}` : ''}> ` +
            `${Math.round(box.right)}x${Math.round(box.bottom)}`,
        );
      }
    }
    const rect = (selector: string) => {
      const box = document.querySelector(selector)?.getBoundingClientRect();
      return box ? `${Math.round(box.top)}..${Math.round(box.bottom)}` : '-';
    };
    return {
      boxes: `body ${rect('body')} app ${rect('#app')} shell ${rect('.shell')} main ${rect('main')} bottom ${rect('.bottom')} dvh ${rect('.shell') && getComputedStyle(document.querySelector('.shell') ?? document.body).height}`,
      width: `${root.scrollWidth}/${root.clientWidth}`,
      height: `${root.scrollHeight}/${window.innerHeight}`,
      out: out.slice(0, 12),
    };
  });
}

test.describe('short and zoomed windows', () => {
  test.use({ tree: 'small' });

  for (const size of ['normal', 'large'] as const) {
    for (const [width, height] of [
      [640, 400],
      [320, 200],
      [844, 390],
    ] as const) {
      test(`the tree is usable at ${width}x${height}, text size ${size}`, async ({
        page,
        site,
      }, testInfo) => {
        test.skip(isPhone(testInfo) && width !== 844, 'one window each: the desktop project');
        test.skip(!isPhone(testInfo) && width === 844, 'a phone held sideways: the phone project');
        await page.setViewportSize({ width, height });
        await signIn(site, page, 'hu', size);
        await openTree(page, HOME, '/');
        await settleTree(page);
        const stage = await page.locator('.tree[data-focus] .stage').boundingBox();
        expect(stage?.height ?? 0, 'the tree’s window').toBeGreaterThanOrEqual(180);
        // The focus card is whole inside the tree's window.
        const frame = await focused(page).locator('.frame').boundingBox();
        expect(frame).not.toBeNull();
        if (frame && stage) {
          expect(frame.y).toBeGreaterThanOrEqual(stage.y - 0.5);
          expect(frame.y + frame.height).toBeLessThanOrEqual(stage.y + stage.height + 0.5);
        }
        const measured = await overflow(page);
        const [scrollWidth, clientWidth] = measured.width.split('/').map(Number);
        expect(scrollWidth, JSON.stringify(measured)).toBeLessThanOrEqual(clientWidth ?? 0);
        await screenshot(page, testInfo, `review-short-${width}x${height}-${size}`);
      });
    }
  }

  test('the bar never scrolls sideways at A+ between 700 and 900 px', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'window sizes are set here: the desktop project');
    await signIn(site, page, 'hu', 'large');
    for (const lang of ['hu', 'en'] as const) {
      if (lang === 'en') await page.getByRole('button', { name: 'English' }).click();
      for (const width of [700, 760, 800, 853, 900, 1024]) {
        await page.setViewportSize({ width, height: 800 });
        await openTree(page, HOME, '/');
        await page.waitForTimeout(300);
        const measured = await overflow(page);
        const [scrollWidth, clientWidth] = measured.width.split('/').map(Number);
        expect(scrollWidth, `${lang} ${width}: ${JSON.stringify(measured)}`).toBeLessThanOrEqual(
          clientWidth ?? 0,
        );
        const large = await page.locator('header.bar button[data-choice="large"]').boundingBox();
        expect(large, `${lang} ${width}`).not.toBeNull();
        expect((large?.x ?? 0) + (large?.width ?? 0)).toBeLessThanOrEqual(width);
      }
    }
  });

  test('the slim strip of a phone fits 320 px at A+', async ({ page, site }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the phone project');
    await page.setViewportSize({ width: 320, height: 640 });
    await signIn(site, page, 'hu', 'large');
    for (const path of ['/search', '/about']) {
      await page.goto(path);
      await expect(page.locator('main h1').first()).toBeVisible();
      const measured = await overflow(page);
      const [scrollWidth, clientWidth] = measured.width.split('/').map(Number);
      expect(scrollWidth, `${path}: ${JSON.stringify(measured)}`).toBeLessThanOrEqual(
        clientWidth ?? 0,
      );
    }
  });

  test('a phone’s screens do not scroll as a whole by a few pixels at A+', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(!isPhone(testInfo), 'the phone project');
    await signIn(site, page, 'hu', 'large');
    for (const path of ['/search', '/about', '/nincs-ilyen']) {
      await page.goto(path);
      await expect(page.locator('main h1').first()).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      const measured = await overflow(page);
      const [scrollHeight, innerHeight] = measured.height.split('/').map(Number);
      expect(scrollHeight, `${path}: ${JSON.stringify(measured)}`).toBeLessThanOrEqual(
        (innerHeight ?? 0) + 1,
      );
    }
  });
});
