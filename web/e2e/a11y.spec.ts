// What the site offers somebody who uses a screen reader, the keyboard
// alone, or a high-contrast theme, in Hungarian and in English. The comfort
// numbers (text size, targets, contrast, a visible focus ring on every Tab
// stop, the first visible word in every control's name) are measured by the
// other specs through support/measure.ts; this one checks what they do not:
//
//   - every screen: the page's language (<html lang>) is the language shown,
//     and a word of the other language carries its own; a title that names
//     the screen; one h1; one main; every control, picture and dialog with a
//     name in the browser's accessibility tree (support/a11y.ts);
//   - the language before and after signing in, whichever way it was chosen;
//   - the keyboard: past the bar to the content, onto a person of the tree
//     and to their place in the centre;
//   - the focus after a press whose button goes away (signing in, an
//     administrator's action, a notice marked as read): never lost at the
//     top of the page;
//   - a high-contrast theme keeps the chosen language and text size apart;
//   - names that say whose: the buttons of each relationship, the edge
//     buttons of the tree counted in proper English.
import type { Page } from '@playwright/test';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { a11yFacts } from './support/a11y';
import { expect, test, type Member, type Site } from './support/app';
import { inspectScreen } from './support/inspect';
import { text } from './support/texts';
import { HOME, card, focused, ready, settleTree } from './support/walk';

/** Kovács János, the home person's father (testdata/fixtures/small.ged). */
const FATHER = 'I6';

const isPhone = (name: string) => name === 'phone';

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

/** The site's administrator and a relative linked to the home person, both in `lang`. */
async function family(site: Site, lang: Lang): Promise<{ admin: Member; member: Member }> {
  const admin = await site.bootstrapAdmin('Kovács Géza');
  await admin.client.ok('POST', '/api/me', { lang, textSize: 'normal' });
  const member = await site.member(admin, {
    name: 'Kovács Zoltán',
    person: HOME,
    lang,
    textSize: 'normal',
  });
  return { admin, member };
}

async function noProblems(page: Page, lang: Lang, screen: string): Promise<string> {
  await expect(page.locator('h1').first()).toBeVisible({ timeout: 20_000 });
  await ready(page);
  const found = await a11yFacts(page, lang);
  expect(found.problems, `${screen} (${lang})`).toEqual([]);
  return found.dom.title;
}

test.describe('every screen, in both languages', () => {
  test.use({ tree: 'small' });
  for (const lang of ['hu', 'en'] as const) {
    test(`language, title, headings and a name for everything (${lang})`, async ({
      page,
      site,
      problems,
    }) => {
      test.setTimeout(300_000);
      // The missing page answers 404 on purpose.
      problems.allow(/^404 GET https:\/\/[^/]+\/nowhere$|status of 404/);
      const say = (key: MessageKey, values: Record<string, string> = {}) => text(lang, key, values);
      const site_ = say('site.name');
      const { admin, member } = await family(site, lang);
      await site.signIn(page.context(), member);

      const titles = new Map<string, string>();
      for (const [screen, path] of [
        ['tree', '/'],
        ['person', `/person/${FATHER}`],
        ['search', '/search'],
        ['edit', `/person/${FATHER}/edit`],
        ['add', `/person/${FATHER}/add/child`],
        ['relations', `/person/${HOME}/relations`],
        ['photo', `/person/${HOME}/photo`],
        ['about', '/about'],
        ['missing', '/nowhere'],
      ] as const) {
        await page.goto(path);
        titles.set(screen, await noProblems(page, lang, screen));
      }
      // Each screen has a title of its own, in the page's language.
      expect(new Set(titles.values()).size, JSON.stringify([...titles])).toBe(titles.size);
      for (const title of titles.values()) expect(title).toContain(site_.split(' ')[0]!);

      // A photo's large view.
      const { photos } = await member.client.ok<{ photos: { id: string }[] }>(
        'GET',
        `/api/people/${HOME}/photos`,
      );
      expect(photos.length).toBeGreaterThan(0);
      await page.goto(`/person/${HOME}/photos/${photos[0]!.id}`);
      await noProblems(page, lang, 'photo view');

      // The admin area: each page names itself in the title.
      const desk = await site.newDevice();
      await site.signIn(desk.context(), admin);
      const area = say('admin.title');
      const id = member.me.account.id;
      for (const [path, key] of [
        ['/admin', null],
        ['/admin/accounts', 'admin.section.accounts'],
        ['/admin/accounts/new', 'admin.new.title'],
        [`/admin/accounts/${id}`, 'admin.section.accounts'],
        [`/admin/accounts/${id}/edit`, 'admin.edit.title'],
        [`/admin/accounts/${id}/role`, 'admin.role.title'],
        [`/admin/accounts/${id}/invite`, 'admin.invite.title'],
        ['/admin/notices', 'admin.section.notices'],
        ['/admin/settings', 'admin.section.settings'],
        ['/admin/import', 'admin.section.import'],
        ['/admin/history', 'admin.section.history'],
        ['/admin/history/revert', 'admin.revert.title'],
        ['/admin/history/snapshots', 'admin.snapshots.title'],
        ['/admin/history/audit', 'admin.audit.title'],
        ['/admin/trash', 'admin.section.trash'],
        ['/admin/storage', 'admin.section.storage'],
        ['/admin/backup', 'admin.section.backup'],
        ['/admin/password', 'admin.section.password'],
      ] as const) {
        await desk.goto(path);
        await noProblems(desk, lang, path);
        await expect(desk, path).toHaveTitle(
          key === null ? `${area} – ${site_}` : `${say(key)} – ${area} – ${site_}`,
        );
      }

      // Signed out: the welcome page, an invite, a link nobody knows and an
      // invite that was replaced, in the browser's language. Each names
      // itself in the title, without the name of the person invited.
      const locale = lang === 'en' ? 'en-GB' : 'hu-HU';
      const signedOut = new Map<string, string>();
      const stranger = await site.newDevice({ locale });
      await stranger.goto('/');
      signedOut.set('welcome', await noProblems(stranger, lang, 'welcome'));
      const replaced = (await site.newInvite(admin, id)).link;
      await stranger.goto(replaced);
      signedOut.set('join', await noProblems(stranger, lang, 'join'));
      // The words of the big button in the other language carry their own.
      const other: Lang = lang === 'hu' ? 'en' : 'hu';
      await expect(stranger.locator(`button.btn-big [lang="${other}"]`)).toHaveText(
        text(other, 'join.button'),
      );
      const unknown = await site.newDevice({ locale });
      await unknown.goto('/join#Example_Token-0123456789abcdefghijklmnopqrs');
      await unknown.locator('button.btn-big').click();
      await expect(unknown.locator('main h1')).toHaveText(say('invite.unknown.title'));
      signedOut.set('join-unknown', await noProblems(unknown, lang, 'join-unknown'));
      // A newer invite ends the one the stranger holds: the personal page.
      await site.newInvite(admin, id);
      await stranger.locator('button.btn-big').click();
      await expect(stranger.locator('main h1')).toHaveText(
        say('invite.expired.title', { name: 'Kovács Zoltán' }),
      );
      signedOut.set('invite-expired', await noProblems(stranger, lang, 'invite-expired'));
      expect(new Set(signedOut.values()).size, JSON.stringify([...signedOut])).toBe(signedOut.size);
      for (const title of signedOut.values()) {
        expect(title).toMatch(new RegExp(` – ${site_}$`));
        expect(title).not.toContain('Kovács Zoltán');
      }
    });
  }
});

test.describe('the language of the page', () => {
  test.use({ tree: 'small' });

  test('follows the address, the browser and the switch before sign-in', async ({ site }) => {
    const expectLang = async (page: Page, lang: Lang) => {
      await expect(page.locator('h1').first()).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('lang', lang);
      await expect(page).toHaveTitle(`${text(lang, 'welcome.title')} – ${text(lang, 'site.name')}`);
    };
    // ?lang=en (what the English alias address adds) on a Hungarian browser.
    const hu = await site.newDevice({ locale: 'hu-HU' });
    await hu.goto('/?lang=en');
    await expectLang(hu, 'en');
    // The English alias address itself.
    const alias = await site.newDevice({ locale: 'hu-HU' });
    await alias.goto('https://family.example.org/about');
    await expectLang(alias, 'en');
    // An English browser, then the switch; a missing page too.
    const en = await site.newDevice({ locale: 'en-GB' });
    await en.goto('/nowhere');
    await expectLang(en, 'en');
    await en.getByRole('button', { name: 'Magyar', exact: true }).click();
    await expectLang(en, 'hu');
    // The two words of the switch are each in their own language.
    await expect(en.getByRole('button', { name: 'English', exact: true })).toHaveAttribute(
      'lang',
      'en',
    );
    await expect(en.getByRole('button', { name: 'Magyar', exact: true })).toHaveAttribute(
      'lang',
      'hu',
    );
  });

  test('is the account’s after sign-in, and follows the switch', async ({ page, site }) => {
    const { member } = await family(site, 'en');
    await site.signIn(page.context(), member);
    await page.goto('/search');
    await expect(page.locator('main h1').first()).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await expect(page).toHaveTitle(`${text('en', 'search.title')} – ${text('en', 'site.name')}`);
    await page.getByRole('button', { name: 'Magyar', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('lang', 'hu');
    await expect(page).toHaveTitle(`${text('hu', 'search.title')} – ${text('hu', 'site.name')}`);
  });
});

test.describe('the keyboard', () => {
  test.use({ tree: 'small' });

  test('goes past the bar into the screen, and onto a person of the tree', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo.project.name), 'the bar at the top of a wide window');
    const { member } = await family(site, 'hu');
    await site.signIn(page.context(), member);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await ready(page);

    // From the top: the bar first (Előző is switched off on the first page).
    await page.evaluate(() => {
      const start = document.createElement('span');
      start.tabIndex = -1;
      document.body.prepend(start);
      start.focus();
    });
    const names: string[] = [];
    for (let i = 0; i < 6; i += 1) {
      await page.keyboard.press('Tab');
      if (i === 0) await page.evaluate(() => document.body.firstElementChild?.remove());
      names.push(
        await page.evaluate(() => {
          const element = document.activeElement as HTMLElement;
          return element.getAttribute('aria-label') ?? element.innerText.trim();
        }),
      );
    }
    expect(names).toEqual([
      text('hu', 'bar.home'),
      text('hu', 'bar.search'),
      'Magyar',
      'English',
      text('hu', 'bar.textSize.normal'),
      text('hu', 'bar.textSize.large'),
    ]);

    // Keresés from the keyboard: the screen's heading takes the focus, so
    // the next Tab is inside the screen, not back in the bar.
    await page.getByRole('link', { name: text('hu', 'bar.search'), exact: true }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused();
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !!document.activeElement?.closest('main'))).toBe(true);

    // Back on the tree: Tab reaches a person's card; Enter puts them in the
    // centre and the focus follows them there.
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await settleTree(page);
    await card(page, FATHER).focus();
    await page.keyboard.press('Enter');
    await expect(focused(page)).toHaveAttribute('data-person', FATHER);
    await expect(focused(page)).toBeFocused();
    await expect(focused(page)).toHaveAccessibleName(/^Kovács János, 1939/);
  });

  test('the focus is not lost when the button pressed goes away', async ({ page, site }) => {
    test.setTimeout(120_000);
    const { admin, member } = await family(site, 'hu');

    // Belépés: the button goes with the sign-in page; the tree's heading
    // has the focus once the tree is in.
    const stranger = await site.newDevice();
    await stranger.goto((await site.newInvite(admin, member.me.account.id)).link);
    await stranger.locator('button.btn-big').focus();
    await stranger.keyboard.press('Enter');
    await expect(stranger.locator('main h1')).toBeFocused({ timeout: 20_000 });

    await site.signIn(page.context(), admin);

    // The focus never lands inside a live region: one that has the focus is
    // read out again, right after it announced itself.
    const focusInLiveRegion = (): Promise<boolean> =>
      page.evaluate(
        () =>
          document.activeElement?.closest('[role="alert"], [role="status"], [aria-live]') != null,
      );

    // A notice marked as read loses its button: the focus goes to the next
    // one's button, and after the last to the heading of the list, while the
    // line that counts them says that none is left.
    await page.goto('/admin/notices');
    const read = page.locator('[data-part="notices"] [data-action="read"]');
    await expect(read.first()).toBeVisible();
    const unread = await read.count();
    for (let left = unread; left > 0; left -= 1) {
      await read.first().focus();
      await page.keyboard.press('Enter');
      await expect(read).toHaveCount(left - 1);
      if (left > 1) await expect(read.first()).toBeFocused();
      else await expect(page.locator('[data-part="notices"] h2')).toBeFocused();
      expect(await focusInLiveRegion()).toBe(false);
    }
    await expect(page.locator('[data-part="notices"] p[data-unread]')).toHaveText(
      text('hu', 'admin.home.noUnread'),
    );

    // An administrator's action asked first and then done: its question is
    // gone, the sentence that says it was done is there, and the focus is on
    // the account's name just above it.
    await page.goto(`/admin/accounts/${member.me.account.id}`);
    for (const [action, done] of [
      ['end-invite', 'admin.invite.endedNow'],
      ['sign-out-device', 'admin.device.signedOut'],
      ['disable', 'admin.disable.done'],
    ] as const) {
      await page.locator(`[data-action="${action}"]`).first().focus();
      await page.keyboard.press('Enter');
      await page.locator('[data-confirm] [data-action="confirm"]').focus();
      await page.keyboard.press('Enter');
      const said = page.locator('[data-done]').filter({ hasText: text('hu', done) });
      await expect(said, action).toBeVisible();
      await expect(page.locator('.adm-content h1'), action).toBeFocused();
      expect(await focusInLiveRegion(), action).toBe(false);
    }
  });
});

test.describe('names that say whose', () => {
  test.use({ tree: 'small' });

  test('each relationship’s buttons name the relative', async ({ page, site }) => {
    const { member } = await family(site, 'hu');
    await site.signIn(page.context(), member);
    await page.goto(`/person/${HOME}/relations`);
    // The father's row of the parents' family, the wife's row of the marriage.
    const parents = page.locator('[data-group="parents"] li').first();
    await expect(
      parents.getByRole('button', { name: text('hu', 'rel.remove'), exact: true }),
    ).toHaveAccessibleDescription(/Kovács János.*Gyurkó Mária/);
    const spouse = page.locator('[data-group="spouse"] li').first();
    await expect(
      spouse.getByRole('button', { name: text('hu', 'rel.marriage.edit'), exact: true }),
    ).toHaveAccessibleDescription(/Hegedűs Ágnes/);
    await expect(
      spouse.getByRole('button', { name: text('hu', 'rel.remove'), exact: true }),
    ).toHaveAccessibleDescription(/Hegedűs Ágnes/);
  });

  test('the edge buttons count one in proper English', async ({ page, site }, testInfo) => {
    const { member } = await family(site, 'en');
    await site.signIn(page.context(), member);
    await page.goto('/');
    await expect(focused(page)).toHaveAttribute('data-person', HOME);
    await settleTree(page);
    const labels = await page
      .locator('.tree button.more')
      .evaluateAll((buttons) => buttons.map((b) => b.getAttribute('aria-label') ?? ''));
    expect(labels.length).toBeGreaterThan(0);
    for (const label of labels) {
      expect(label).not.toMatch(/^1 more (generations|people)/);
    }
    // The home position of a wide window has one generation more below.
    if (!isPhone(testInfo.project.name)) {
      expect(labels).toContain(text('en', 'tree.more.downLabel.one', { n: '1' }));
    }
  });
});

test.describe('seeing', () => {
  test.use({ tree: 'small' });

  test('before sign-in, the language not chosen is a framed button too', async ({ page }) => {
    await page.goto('/');
    await expect(page.locator('h1')).toBeVisible();
    for (const pressed of ['true', 'false']) {
      const frame = await page
        .locator(`button.lang[aria-pressed="${pressed}"]`)
        .evaluate((element) => {
          const style = getComputedStyle(element);
          return {
            width: Number.parseFloat(style.borderTopWidth),
            style: style.borderTopStyle,
            color: style.borderTopColor,
            page: getComputedStyle(document.body).backgroundColor,
          };
        });
      expect(frame.width, pressed).toBeGreaterThanOrEqual(2);
      expect(frame.style, pressed).toBe('solid');
      expect(frame.color, pressed).not.toMatch(/^(transparent|rgba\(0, 0, 0, 0\))$/);
      expect(frame.color, pressed).not.toBe(frame.page);
    }
  });

  test('a high-contrast theme keeps the chosen language and text size apart', async ({
    page,
    site,
  }) => {
    const { member } = await family(site, 'hu');
    await page.emulateMedia({ forcedColors: 'active' });
    const differs = async (on: Page, chosen: string, other: string) => {
      const look = (selector: string) =>
        on.locator(selector).evaluate((element) => {
          const style = getComputedStyle(element);
          return `${style.backgroundColor} ${style.color}`;
        });
      expect(await look(chosen)).not.toBe(await look(other));
    };
    // Before sign-in: the language switch of the card.
    await page.goto('/');
    await expect(page.locator('h1')).toBeVisible();
    await differs(page, 'button.lang[aria-pressed="true"]', 'button.lang[aria-pressed="false"]');
    // Signed in: language and text size in the bar.
    await site.signIn(page.context(), member);
    await page.goto('/search');
    await expect(page.locator('main h1')).toBeVisible();
    await differs(page, 'header [data-choice="hu"]', 'header [data-choice="en"]');
    await differs(page, 'header [data-choice="normal"]', 'header [data-choice="large"]');
  });

  test('a person’s dates stay in their place at 320 px and A+', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(!isPhone(testInfo.project.name), 'the phone project');
    await page.setViewportSize({ width: 320, height: 640 });
    const admin = await site.bootstrapAdmin('Kovács Géza');
    for (const lang of ['hu', 'en'] as const) {
      // One account may stand for the home person; the other is nobody's.
      const member = await site.member(admin, {
        name: lang === 'hu' ? 'Kovács Zoltán' : 'Kovács Dóra',
        ...(lang === 'hu' ? { person: HOME } : {}),
        lang,
        textSize: 'large',
      });
      await site.signIn(page.context(), member);
      await page.goto(`/person/${FATHER}`);
      await expect(page.locator('[data-fact="born"] dd')).toBeVisible();
      await ready(page);
      const inspection = await page.evaluate(inspectScreen);
      expect(
        inspection.problems.filter((p) => p.includes('does not fit')),
        lang,
      ).toEqual([]);
    }
  });
});
