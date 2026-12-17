// How the view-only site behaves, in a real browser
// against the real server (testdata/fixtures, invented people). Both windows.
//
//   - the browser's Back and Forward through five steps return to each
//     screen with its state (the centred person, the typed search, the
//     chosen row);
//   - a reload on every address shows the same screen;
//   - the share of an 844 px phone screen the tree gets (clearly more than
//     half at A);
//   - the father of twelve: the focus person, his wife and his parents stay
//     in view, also when one of the twelve is in the centre;
//   - a twice-related ancestor is drawn twice, each copy with its mark;
//   - prefers-reduced-motion turns the 0.5 s glide into a jump;
//   - the language and A/A+ survive a reload, because they are saved on the
//     account (a second device gets them too).
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts).
import type { Page, TestInfo } from '@playwright/test';
import type { ViewModel } from '../src/lib/tree/model';
import { OUT, expect, test } from './support/app';
import { ORIGIN } from './support/settings';
import { hu, en } from './support/texts';
import { HOME, card, focused, openTree, ready, settleTree, signIn } from './support/walk';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const FATHER = 'I6';
const TWELVE = 'I1';
const TWICE_RELATED = 'I19';

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
const h1 = (page: Page) => page.locator('main h1').first();
const heading = (page: Page, name: string) =>
  page.getByRole('heading', { level: 1, name, exact: true });

function save(testInfo: TestInfo, name: string, data: unknown): void {
  const folder = join(OUT, 'measurements');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, `${name}.${testInfo.project.name}.json`),
    `${JSON.stringify(data, null, 2)}\n`,
  );
}

/** The cards of the tree that are wholly inside the tree's window and not covered. */
async function cardsInView(page: Page) {
  return page.evaluate(() => {
    const tree = document.querySelector('.tree[data-focus]');
    const stage = tree?.querySelector('.stage')?.getBoundingClientRect();
    if (!tree || !stage) throw new Error('no tree');
    return [...tree.querySelectorAll('a.card')].map((element) => {
      const frame = element.querySelector('.frame')?.getBoundingClientRect();
      if (!frame) throw new Error('a card without a frame');
      const inside =
        frame.left >= stage.left - 0.5 &&
        frame.right <= stage.right + 0.5 &&
        frame.top >= stage.top - 0.5 &&
        frame.bottom <= stage.bottom + 0.5;
      const hit = document.elementFromPoint(
        (frame.left + frame.right) / 2,
        (frame.top + frame.bottom) / 2,
      );
      return {
        person: element.getAttribute('data-person') ?? '',
        key: element.getAttribute('data-key') ?? '',
        copies: Number(element.getAttribute('data-copies')),
        badge: element.querySelector('.twice text')?.textContent?.trim() ?? null,
        label: element.getAttribute('aria-label') ?? '',
        visible: inside && hit !== null && element.contains(hit),
      };
    });
  });
}

/** Presses a button of the tree's bar; on a phone the view buttons are behind "Nézet". */
async function pressView(page: Page, name: string): Promise<void> {
  const button = page.locator('.tree[data-focus] .bar').getByRole('button', { name, exact: true });
  const view = page.locator('.tree[data-focus] .bar button.view[aria-expanded="false"]');
  const opened = !(await button.isVisible()) && (await view.count()) > 0;
  if (opened) await view.click();
  await button.click();
  if (opened)
    await page.locator('.tree[data-focus] .bar button.view[aria-expanded="true"]').click();
}

// A photo still on its way when the screen changes is cancelled by the
// browser: that is no fault (the same allowance as the other specs).
test.beforeEach(({ problems }) => {
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test.describe('on the small tree', () => {
  test.use({ tree: 'small' });

  test('Back and Forward through five steps return to each screen with its state', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(120_000);
    const phone = isPhone(testInfo);
    await signIn(site, page);
    await openTree(page, HOME, '/');

    interface Step {
      url: string;
      check: () => Promise<void>;
    }
    const steps: Step[] = [
      {
        url: `${ORIGIN}/`,
        check: () => expect(focused(page)).toHaveAttribute('data-person', HOME),
      },
    ];

    // 1. A click on the father: the tree centred on him.
    await card(page, FATHER).click();
    steps.push({
      url: `${ORIGIN}/tree/${FATHER}`,
      check: () => expect(focused(page)).toHaveAttribute('data-person', FATHER),
    });
    await steps[1]?.check();

    // 2. His page: the panel's name, or the phone's peek bar.
    if (phone) await page.locator('a.peek').click();
    else
      await page
        .getByRole('complementary', { name: hu('person.panel') })
        .locator('a.who')
        .click();
    steps.push({
      url: `${ORIGIN}/person/${FATHER}`,
      check: () => expect(heading(page, 'Kovács János')).toBeVisible(),
    });
    await steps[2]?.check();

    // 3. Keresés with a name typed (from the person page: the bar, or on a
    //    phone the sheet's "Bezárás" first).
    if (phone) await page.getByRole('link', { name: hu('person.close') }).click();
    else await page.getByRole('link', { name: hu('bar.search'), exact: true }).click();
    if (phone) {
      // "Bezárás" stepped back to the father's tree: Keresés from there.
      await expect(page).toHaveURL(steps[1]?.url ?? '');
      await page.getByRole('link', { name: hu('bar.search'), exact: true }).click();
      steps.splice(2, 1);
    }
    await expect(page).toHaveURL(`${ORIGIN}/search`);
    await page.getByLabel(hu('search.label')).fill('kovacs istvan');
    await expect(page.getByRole('status')).toHaveText(hu('search.count', { n: 4 }));
    steps.push({
      url: `${ORIGIN}/search`,
      check: async () => {
        await expect(page.getByLabel(hu('search.label'))).toHaveValue('kovacs istvan');
        await expect(page.locator('.list a.row')).toHaveCount(4);
        // The row chosen in the next step has the focus again.
        await expect(page.locator('.list a.row[data-person="I3"]')).toBeFocused();
      },
    });

    // 4. A namesake chosen: the tree centred on him.
    await page.locator('.list a.row[data-person="I3"]').click();
    steps.push({
      url: `${ORIGIN}/tree/I3`,
      check: () => expect(focused(page)).toHaveAttribute('data-person', 'I3'),
    });
    await steps.at(-1)?.check();

    // 5. His father in the tree.
    await card(page, TWELVE).click();
    steps.push({
      url: `${ORIGIN}/tree/${TWELVE}`,
      check: () => expect(focused(page)).toHaveAttribute('data-person', TWELVE),
    });
    await steps.at(-1)?.check();

    // On a phone, the sheet step is replaced: Keresés, then About from it.
    if (phone) {
      await page.getByRole('link', { name: hu('bar.search'), exact: true }).click();
      await page.getByRole('link', { name: hu('about.link') }).click();
      steps.push({
        url: `${ORIGIN}/about`,
        check: () => expect(h1(page)).toHaveText(hu('about.title')),
      });
    }
    expect(steps.length, 'five steps after the start').toBeGreaterThanOrEqual(6);

    const visited: string[] = [];
    // Back, step by step, to the start.
    for (let i = steps.length - 2; i >= 0; i -= 1) {
      const step = steps[i];
      if (!step) continue;
      await page.goBack();
      // The phone's extra Keresés entry before About is passed by.
      if (page.url() !== step.url && page.url() === `${ORIGIN}/search` && i === steps.length - 2) {
        await page.goBack();
      }
      await expect(page).toHaveURL(step.url);
      await step.check();
      visited.push(`back ${step.url}`);
    }
    // Forward, step by step, to the end.
    for (let i = 1; i < steps.length; i += 1) {
      const step = steps[i];
      if (!step) continue;
      await page.goForward();
      if (page.url() !== step.url && page.url() === `${ORIGIN}/search` && i === steps.length - 1) {
        await page.goForward();
      }
      await expect(page).toHaveURL(step.url);
      await step.check();
      visited.push(`forward ${step.url}`);
    }
    save(testInfo, 'view-history', { steps: steps.map((s) => s.url), visited });
  });

  test('a reload on every address shows the same screen', async ({ page, site }) => {
    test.setTimeout(120_000);
    await signIn(site, page);
    const addresses: [string, () => Promise<void>][] = [
      ['/', () => expect(focused(page)).toHaveAttribute('data-person', HOME)],
      [`/tree/${FATHER}`, () => expect(focused(page)).toHaveAttribute('data-person', FATHER)],
      [`/person/${FATHER}`, () => expect(heading(page, 'Kovács János')).toBeVisible()],
      [
        `/person/${TWELVE}`,
        () => expect(page.locator('[data-fact="died"] dd')).toHaveText(/†1987/),
      ],
      ['/search', () => expect(h1(page)).toHaveText(hu('search.title'))],
      ['/about', () => expect(page.getByText(hu('about.people', { n: 41 }))).toBeVisible()],
      ['/person/I9999', () => expect(h1(page)).toHaveText(hu('missing.person.title'))],
      ['/tree/I9999', () => expect(h1(page)).toHaveText(hu('missing.person.title'))],
      ['/nincs-ilyen-oldal', () => expect(h1(page)).toHaveText(hu('missing.title'))],
    ];
    for (const [path, check] of addresses) {
      await page.goto(path);
      await check();
      await page.waitForLoadState('networkidle');
      await page.reload();
      await expect(page).toHaveURL(`${ORIGIN}${path}`);
      await check();
    }
    // Keresés keeps what was typed over a reload.
    await page.goto('/search');
    await page.getByLabel(hu('search.label')).fill('gyurko');
    await expect(page.getByRole('status')).toHaveText(/\d/);
    await page.reload();
    await expect(page.getByLabel(hu('search.label'))).toHaveValue('gyurko');
    await expect(page.locator('.list a.row').first()).toBeVisible();
  });

  test('the tree gets clearly more than half of an 844 px phone screen', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(!isPhone(testInfo), 'a phone screen');
    const shares: Record<string, number> = {};
    await signIn(site, page);
    for (const size of ['normal', 'large'] as const) {
      await openTree(page, HOME, '/');
      if (size === 'large') {
        await page.getByRole('button', { name: hu('bar.textSize.large') }).click();
        await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
      }
      await ready(page);
      const height = await page
        .locator('.tree[data-focus] .stage')
        .evaluate((stage) => stage.getBoundingClientRect().height);
      shares[size] = Math.round((height / 844) * 1000) / 1000;
    }
    await page.getByRole('button', { name: hu('bar.textSize.normal') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
    await page.waitForLoadState('networkidle');
    save(testInfo, 'view-tree-share', shares);
    console.log(`the tree's share of a 390x844 screen: ${JSON.stringify(shares)}`);
    // "Clearly more than half": at least 60 % at A. At A+ the bars are taller;
    // the tree still keeps half.
    expect(shares.normal).toBeGreaterThanOrEqual(0.6);
    expect(shares.large).toBeGreaterThanOrEqual(0.5);
  });

  test('a twice-related ancestor is drawn twice, each copy with its mark', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(120_000);
    const phone = isPhone(testInfo);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const { admin } = await signIn(site, page);
    // Who should be there twice, from the server's own data: ancestors of the
    // child of first cousins reached along two lines within three generations.
    const model = await admin.client.ok<ViewModel>('GET', '/api/tree');
    const persons = new Map(model.persons.map((p) => [p.id, p]));
    const families = new Map(model.families.map((f) => [f.id, f]));
    let level = [TWICE_RELATED];
    const reached: string[] = [];
    for (let up = 0; up < 3; up += 1) {
      level = level.flatMap(
        (id) =>
          families.get(persons.get(id)?.famc[0] ?? '')?.partners.filter((p): p is string => !!p) ??
          [],
      );
      reached.push(...level);
    }
    const twice = [...new Set(reached.filter((id, i) => reached.indexOf(id) !== i))].sort();
    expect(twice.length, 'the sample tree has a twice-related ancestor').toBeGreaterThan(0);

    await openTree(page, TWICE_RELATED);
    // The default view (two generations up on a wide screen, one on a phone) has nobody twice.
    await settleTree(page);
    expect((await cardsInView(page)).filter((c) => c.copies > 1)).toEqual([]);
    // Great-grandparents: three generations, with the button.
    for (let presses = phone ? 2 : 1; presses > 0; presses -= 1) {
      await pressView(page, hu('tree.generations.more'));
    }
    await expect(page.locator('.tree[data-focus]')).toHaveAttribute('data-generations', '3');
    await settleTree(page);

    // Every copy of them, found by moving along with the edge buttons alone.
    const seen = new Map<string, Set<string>>();
    const look = async () => {
      for (const found of await cardsInView(page)) {
        if (!twice.includes(found.person) || !found.visible) continue;
        expect(found.copies, `${found.person} is marked as there twice`).toBe(2);
        expect(found.badge).toBe(`2× ${hu('tree.duplicate.short')}`);
        expect(found.label).toContain(hu('tree.duplicate.label'));
        const keys = seen.get(found.person) ?? new Set<string>();
        keys.add(found.key);
        seen.set(found.person, keys);
      }
    };
    await look();
    const edge = (side: string) => page.locator(`.tree[data-focus] .bar button.more-${side}`);
    for (const side of ['up', 'left', 'right']) {
      await pressView(page, hu('tree.zoom.centre'));
      await settleTree(page);
      for (let presses = 0; presses < 8 && (await edge(side).isEnabled()); presses += 1) {
        await edge(side).click();
        await settleTree(page);
        await look();
        if (side === 'up') {
          for (const sideways of ['left', 'right']) {
            for (let more = 0; more < 6 && (await edge(sideways).isEnabled()); more += 1) {
              await edge(sideways).click();
              await settleTree(page);
              await look();
            }
          }
        }
      }
    }
    const copies = Object.fromEntries([...seen].map(([person, keys]) => [person, keys.size]));
    save(testInfo, 'view-twice-related', { focus: TWICE_RELATED, twice, copiesSeen: copies });
    for (const person of twice) {
      expect(copies[person], `${person}: both copies seen, each with its mark`).toBe(2);
    }
  });

  test('prefers-reduced-motion turns the glide into a jump', async ({ page, site }, testInfo) => {
    await signIn(site, page);
    /** Clicks a card and records the transform of the tree in every frame for 0.8 s. */
    const frames = async (id: string): Promise<string[]> => {
      await page.evaluate(() => {
        const seen: string[] = [];
        (window as unknown as { __frames: string[] }).__frames = seen;
        const world = document.querySelector('.tree[data-focus] .world');
        const started = performance.now();
        const tick = () => {
          const stage = document.querySelector('.tree[data-focus] .stage');
          seen.push(
            `${world?.getAttribute('transform') ?? ''} ${stage?.clientWidth}x${stage?.clientHeight}`,
          );
          if (performance.now() - started < 800) requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      });
      await card(page, id).click();
      await expect(focused(page)).toHaveAttribute('data-person', id);
      await page.waitForTimeout(900);
      const seen = await page.evaluate(
        () => (window as unknown as { __frames: string[] }).__frames,
      );
      return seen.filter((value, i) => i === 0 || value !== seen[i - 1]);
    };

    await openTree(page, HOME, '/');
    await ready(page);
    const glide = await frames(FATHER);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await settleTree(page);
    const jump = await frames(HOME);
    save(testInfo, 'view-motion', {
      glideDistinctFrames: glide.length,
      reducedDistinctFrames: jump.length,
      glide,
      jump,
    });
    // A glide passes through many places; a jump goes there at once.
    expect(glide.length, 'the glide moves through several frames').toBeGreaterThan(5);
    expect(
      jump.length,
      'with reduced motion: from where it was to where it goes',
    ).toBeLessThanOrEqual(2);
  });

  test('the language and A/A+ survive a reload: they are saved on the account', async ({
    page,
    site,
  }) => {
    const { admin, member } = await signIn(site, page);
    await openTree(page, HOME, '/');
    await page.getByRole('button', { name: 'English' }).click();
    await page.getByRole('button', { name: en('bar.textSize.large') }).click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await expect.poll(async () => (await site.account(admin, member.account.id)).lang).toBe('en');
    await expect
      .poll(async () => (await site.account(admin, member.account.id)).textSize)
      .toBe('large');
    await page.waitForLoadState('networkidle');

    // The browser's own settings are Hungarian (hu-HU): what wins is the account.
    await page.reload();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    await expect(page.getByRole('link', { name: en('bar.home'), exact: true })).toBeVisible();

    // Nothing of it lives in this browser: a second device of the account has it too.
    const other = await site.newDevice();
    await site.signIn(other.context(), member);
    await other.goto(`/tree/${FATHER}`);
    await expect(other.locator('html')).toHaveAttribute('lang', 'en');
    await expect(other.locator('html')).toHaveAttribute('data-text-size', 'large');

    // And back, which is kept as well.
    await page.getByRole('button', { name: 'Magyar' }).click();
    await page.getByRole('button', { name: hu('bar.textSize.normal') }).click();
    await expect.poll(async () => (await site.account(admin, member.account.id)).lang).toBe('hu');
    await expect
      .poll(async () => (await site.account(admin, member.account.id)).textSize)
      .toBe('normal');
    await page.waitForLoadState('networkidle');
    await page.reload();
    await expect(page.locator('html')).toHaveAttribute('lang', 'hu');
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
  });
});

test.describe('the father of twelve, on the 2,000-person tree', () => {
  test.use({ tree: 'big' });

  test('keeps the focus person, his wife and his parents in view, at A and A+', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(180_000);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const { admin } = await signIn(site, page);
    const model = await admin.client.ok<ViewModel>('GET', '/api/tree');
    const persons = new Map(model.persons.map((p) => [p.id, p]));
    const families = new Map(model.families.map((f) => [f.id, f]));
    const big = model.families.find((f) => f.children.length === 12 && f.partners.includes(TWELVE));
    if (!big) throw new Error(`${TWELVE} is not the father of twelve`);
    const wife = big.partners.find((p) => p !== TWELVE && p !== null) ?? null;
    const parents = (families.get(persons.get(TWELVE)?.famc[0] ?? '')?.partners ?? []).filter(
      (p): p is string => p !== null,
    );
    expect(parents.length, 'he has parents in the big tree').toBeGreaterThan(0);
    const child = big.children[5] ?? '';

    const results = [];
    for (const size of ['normal', 'large'] as const) {
      if (size === 'large') {
        await openTree(page, HOME, '/');
        await page.getByRole('button', { name: hu('bar.textSize.large') }).click();
        await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
      }
      // The father of twelve in the centre: himself, his wife, his parents.
      await openTree(page, TWELVE);
      await ready(page);
      let shown = await cardsInView(page);
      const inView = (id: string | null) =>
        id === null || shown.some((c) => c.person === id && c.visible);
      expect(inView(TWELVE), `${size}: the father of twelve is in view`).toBe(true);
      expect(inView(wife), `${size}: his wife is in view`).toBe(true);
      for (const parent of parents) {
        expect(inView(parent), `${size}: his parent ${parent} is in view`).toBe(true);
      }
      const atFather = shown.filter((c) => c.visible).length;
      await page.screenshot({
        path: join(OUT, 'screenshots', `view-twelve-${size}.${testInfo.project.name}.png`),
        scale: 'css',
      });
      // One of the twelve in the centre: both parents in view.
      // (On a phone the child's card may be beyond the edge: by its address.)
      if (shown.some((c) => c.person === child && c.visible)) await card(page, child).click();
      else await page.goto(`/tree/${child}`);
      await expect(focused(page)).toHaveAttribute('data-person', child);
      await settleTree(page);
      shown = await cardsInView(page);
      expect(inView(child), `${size}: the child is in view`).toBe(true);
      expect(inView(TWELVE), `${size}: the father is in view from the child`).toBe(true);
      expect(inView(wife), `${size}: the mother is in view from the child`).toBe(true);
      results.push({ size, cardsInViewAtFather: atFather, child });
    }
    await page.getByRole('button', { name: hu('bar.textSize.normal') }).click();
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'normal');
    await page.waitForLoadState('networkidle');
    save(testInfo, 'view-twelve-children', { father: TWELVE, wife, parents, results });
  });
});
