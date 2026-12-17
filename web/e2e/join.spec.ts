// Joining the site with an invite link, in a real browser against the real
// server (docs/API.md, "Before signing in"). Both windows, Hungarian unless a test says
// otherwise. Screenshots of every page go to $E2E_OUT/screenshots/join-*.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import type { Page } from '@playwright/test';
import type { Me } from '../src/lib/api';
import {
  ADMIN_PASSWORD,
  expect,
  expectComfortable,
  screenshot,
  test,
  type Member,
  type Site,
} from './support/app';
import { ENGLISH_ORIGIN, ORIGIN, SESSION_COOKIE } from './support/settings';
import { en, hu } from './support/texts';

/** The one big button of the join page: both languages, whatever the page is in. */
const joinButton = (page: Page) => page.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ });
const heading = (page: Page, name: string) => page.getByRole('heading', { level: 1, name });
/** A person's card in the tree: the signed-in page once the tree has somebody in it. */
const card = (page: Page, id: string) => page.locator(`.tree a.card[data-person="${id}"]`);

/** Every file under a folder, as text. */
function filesOf(folder: string): { file: string; content: string }[] {
  return readdirSync(folder).flatMap((name) => {
    const file = join(folder, name);
    return statSync(file).isDirectory()
      ? filesOf(file)
      : [{ file, content: readFileSync(file, 'latin1') }];
  });
}

/** An account "Nagy Réka" with its invite, made by a first administrator. */
async function withInvite(site: Site, name = 'Nagy Réka') {
  const admin = await site.bootstrapAdmin();
  return { admin, ...(await site.createAccount(admin, { name })) };
}

test.describe('the first administrator', () => {
  test('opens the link from the command line, joins, sets the password and starts with themselves', async ({
    page,
    context,
    site,
    problems,
  }, testInfo) => {
    // The server's refusals of the two bad passwords below.
    problems.allow(/40[03] .*\/api\/admin\/stepup\/password\]?$/);

    const invite = await site.adminInvite('--name', 'Kovács Géza');
    // Something to come back to at the end, when the tab's history is looked at.
    await page.goto('/robots.txt');
    const entries = await page.evaluate(() => window.history.length);
    await page.goto(invite.link);

    // The join page: one big button in both languages. The token left the
    // address bar before anything was drawn.
    await expect(joinButton(page)).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/join`);
    await expect(heading(page, hu('join.title'))).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'hu');
    expect(await context.cookies()).toEqual([]);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-01-invite');

    await joinButton(page).click();

    // Signed in; a first administrator sets the admin password next.
    await expect(heading(page, hu('password.title'))).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/`);
    const cookies = await context.cookies();
    expect(cookies).toHaveLength(1);
    expect(cookies[0]).toMatchObject({
      name: SESSION_COOKIE,
      domain: 'csaladfa.example.org',
      path: '/',
      httpOnly: true,
      secure: true,
      sameSite: 'Lax',
    });
    // 180 days from now, give or take a day.
    const days = ((cookies[0]?.expires ?? 0) - Date.now() / 1000) / 86400;
    expect(days).toBeGreaterThan(179);
    expect(days).toBeLessThan(181);
    // The page cannot read it.
    expect(await page.evaluate(() => document.cookie)).toBe('');

    // The rule is on the page in plain words.
    await expect(page.getByText(hu('password.rule', { min: 15 }))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-02-admin-password');

    const field = page.getByLabel(hu('password.label'));
    const save = page.getByRole('button', { name: hu('password.save') });
    // Too short: said by the page, nothing is sent.
    await field.fill('rövid jelszó');
    await expect(page.getByText(hu('password.count', { count: 12, min: 15 }))).toBeVisible();
    await save.click();
    await expect(page.getByRole('alert')).toHaveText(hu('error.passwordShort', { min: 15 }));
    // Long enough but trivial: said by the server.
    await field.fill('aaaaaaaaaaaaaaaaaaaa');
    await save.click();
    await expect(page.getByRole('alert')).toHaveText(hu('error.passwordWeak'));
    await screenshot(page, testInfo, 'join-03-admin-password-refused');
    // The password can be looked at while typing.
    await expect(field).toHaveAttribute('type', 'password');
    await page.getByLabel(hu('password.show')).check();
    await expect(field).toHaveAttribute('type', 'text');
    await field.fill(ADMIN_PASSWORD);
    await expect(page.getByText(hu('password.enough', { count: 24 }))).toBeVisible();
    await save.click();

    // "Start with yourself", or a note that a file can be loaded later.
    await expect(heading(page, hu('start.title'))).toBeVisible();
    await expect(page.getByText(hu('start.import'))).toBeVisible();
    // The admin window is open: no password is asked for again.
    await expect(page.getByLabel(hu('start.adminPassword'))).toHaveCount(0);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-04-start-with-yourself');

    const start = page.getByRole('button', { name: hu('start.save') });
    await start.click();
    await expect(page.getByRole('alert')).toHaveText(hu('start.needName'));
    // Hungarian order: the surname comes first.
    const labels = await page.locator('form label[for^="start-"]').allTextContents();
    expect(labels.slice(0, 2).map((label) => label.trim())).toEqual([
      hu('start.surname'),
      hu('start.given'),
    ]);
    await page.getByLabel(hu('start.surname')).fill('Kovács');
    await page.getByLabel(hu('start.given')).fill('Géza');
    await page.getByLabel(hu('start.sex.male')).check();
    await page.getByLabel(hu('start.birthYear')).fill('75');
    await start.click();
    await expect(page.getByRole('alert')).toHaveText(hu('start.badYear'));
    await page.getByLabel(hu('start.birthYear')).fill('1975');
    await start.click();

    // The signed-in page: the tree, centred on the administrator, who is its
    // first person now.
    await expect(card(page, 'I1')).toBeVisible();
    await expect(card(page, 'I1')).toHaveAttribute('aria-current', 'true');
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-05-home-admin');

    // What the server has now: one person, linked to the administrator.
    const device = site.client();
    device.session = (await context.cookies())[0]?.value ?? '';
    const me = await device.ok<Me>('GET', '/api/me');
    expect(me.account).toMatchObject({ name: 'Kovács Géza', role: 'admin', lang: 'hu' });
    expect(me.person).toBe('I1');
    expect(me.tree.state).toBe('ready');
    expect(me.stepUp).toMatchObject({ active: true, hasPassword: true });
    const tree = await device.ok<{ persons: unknown[] }>('GET', '/api/tree');
    expect(tree.persons).toHaveLength(1);
    expect(tree.persons[0]).toMatchObject({
      id: 'I1',
      names: [{ type: 'birth', given: 'Géza', surname: 'Kovács' }],
      sex: 'M',
      birthYear: 1975,
    });

    // Opening the site again finds the device signed in.
    await page.reload();
    await expect(card(page, 'I1')).toBeVisible();

    // The history of the tab never held the token: the whole visit is one
    // entry, and its address is the site's.
    expect(await page.evaluate(() => window.history.length)).toBe(entries + 1);
    await page.goBack();
    expect(page.url()).toBe(`${ORIGIN}/robots.txt`);
    await page.goForward();
    expect(page.url()).toBe(`${ORIGIN}/`);
    await expect(card(page, 'I1')).toBeVisible();

    // Nor did the token, the cookie or the password reach the server's log
    // or anything it keeps on disk.
    const secrets = { token: invite.token, cookie: device.session, password: ADMIN_PASSWORD };
    const log = await site.logs();
    expect(log).toContain('familytree starting');
    for (const [what, secret] of Object.entries(secrets)) {
      expect(secret.length, what).toBeGreaterThan(20);
      expect(log.includes(secret), `the ${what} is in the server's log`).toBe(false);
      for (const { file, content } of filesOf(site.dataDir)) {
        const there = content.includes(Buffer.from(secret, 'utf8').toString('latin1'));
        expect(there, `the ${what} is in ${file}`).toBe(false);
      }
    }
  });

  test('whose admin window has closed is asked for the password before starting', async ({
    page,
    context,
    site,
    problems,
  }, testInfo) => {
    problems.allow(/403 .*\/api\/admin\/stepup\]?$/);
    const admin = await site.bootstrapAdmin();
    await admin.client.ok('POST', '/api/admin/stepup/end');
    await site.signIn(context, admin);
    await page.goto('/');

    await expect(heading(page, hu('start.title'))).toBeVisible();
    const password = page.getByLabel(hu('start.adminPassword'));
    await expect(password).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-06-start-asks-password');

    await page.getByLabel(hu('start.given')).fill('Géza');
    await password.fill('ez nem az a jelszó');
    await page.getByRole('button', { name: hu('start.save') }).click();
    await expect(page.getByRole('alert')).toHaveText(hu('error.wrongPassword'));
    // What was typed is still there; only the password field is emptied.
    await expect(page.getByLabel(hu('start.given'))).toHaveValue('Géza');
    await expect(password).toHaveValue('');

    // The server looks at the next attempt a second after a wrong one.
    await page.waitForTimeout(1200);
    await password.fill(ADMIN_PASSWORD);
    await page.getByRole('button', { name: hu('start.save') }).click();
    await expect(card(page, 'I1')).toBeVisible();
    expect((await admin.client.ok<Me>('GET', '/api/me')).person).toBe('I1');
  });

  test('may leave starting for later', async ({ page, context, site }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    await site.signIn(context, admin);
    await page.goto('/');
    await expect(heading(page, hu('start.title'))).toBeVisible();

    // A "/" in a name is saved as a space (GEDCOM's surname mark): the
    // first person's form says so while it is typed, as the other forms do.
    const surname = page.getByLabel(hu('start.surname'));
    const hint = page.locator('[data-hint="slash"]');
    await expect(hint).toHaveCount(0);
    await surname.fill('Kovács/Szabó');
    await expect(hint).toHaveText(hu('edit.name.slash'));
    await expect(hint).toHaveAttribute('role', 'status');
    await expect(surname).toHaveAttribute('aria-describedby', 'start-name-slash');
    await expect(page.getByLabel(hu('start.given'))).toHaveAttribute(
      'aria-describedby',
      'start-name-slash',
    );
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-07a-start-slash');
    await surname.fill('Kovács');
    await expect(hint).toHaveCount(0);
    await expect(surname).not.toHaveAttribute('aria-describedby');

    await page.getByRole('button', { name: hu('start.later') }).click();
    await expect(heading(page, hu('home.title', { name: 'Kovács Géza' }))).toBeVisible();
    await expect(page.getByText(hu('home.empty'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-07-home-empty-tree');

    await page.getByRole('button', { name: hu('home.start') }).click();
    await expect(heading(page, hu('start.title'))).toBeVisible();
    expect((await admin.client.ok<Me>('GET', '/api/me')).tree.state).toBe('empty');
  });
});

test.describe('an administrator without a password', () => {
  test('opens the new invitation on the device that is still signed in and sets the password', async ({
    page,
    context,
    site,
  }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    const { account, invite } = await site.createAccount(admin, {
      name: 'Nagy Réka',
      role: 'admin',
    });
    await page.goto(invite.link);
    await joinButton(page).click();
    await expect(heading(page, hu('password.title'))).toBeVisible();
    const first = (await context.cookies())[0]?.value ?? '';

    // The link is replaced by a newer one before the password is set (as
    // when the day for it runs out): this device may no longer set it, and
    // the page says what to do.
    await site.newInvite(admin, account.id);
    await page.reload();
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    await expect(page.getByText(hu('error.freshLink'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-21-fresh-link-note');

    // The note's way out: a new invitation, opened on this same device.
    const fresh = await site.newInvite(admin, account.id);
    await page.goto(fresh.link);
    await expect(page.getByText(hu('error.freshLink'))).toBeVisible();
    await expect(page.getByText(hu('home.other.freshLink'))).toBeVisible();
    expect((await site.account(admin, account.id)).invite).toMatchObject({ uses: 0 });
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-22-fresh-link-opened');
    await page.getByRole('button', { name: hu('home.other.button') }).click();

    // The device signed in afresh with it: the password screen, no "your
    // own invitation" note, a new session cookie, still one device.
    await expect(heading(page, hu('password.title'))).toBeVisible();
    await expect(page.getByText(hu('home.other.same'))).toHaveCount(0);
    const cookies = await context.cookies();
    expect(cookies).toHaveLength(1);
    expect(cookies[0]?.value).not.toBe(first);
    let now = await site.account(admin, account.id);
    expect(now).toMatchObject({ devices: 1, hasPassword: false });
    expect(now.invite).toMatchObject({ state: 'open', uses: 1 });

    await page.getByLabel(hu('password.label')).fill(ADMIN_PASSWORD);
    await page.getByRole('button', { name: hu('password.save') }).click();
    await expect(heading(page, hu('start.title'))).toBeVisible();
    now = await site.account(admin, account.id);
    expect(now).toMatchObject({ devices: 1, hasPassword: true });
  });
});

test.describe('an invited relative', () => {
  test('joins with one press and gets the language and text size of the account', async ({
    page,
    site,
  }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    const réka = await site.createAccount(admin, {
      name: 'Nagy Réka',
      role: 'editor',
      lang: 'hu',
      textSize: 'large',
    });
    await page.goto(réka.invite.link);
    await joinButton(page).click();

    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/`);
    // No password screen and no "start" for somebody who is not an administrator.
    await expect(page.getByText(hu('home.empty'))).toBeVisible();
    await expect(page.getByRole('button', { name: hu('home.start') })).toHaveCount(0);
    // Text size A+ of the account: 22 px instead of 18.
    await expect(page.locator('html')).toHaveAttribute('data-text-size', 'large');
    expect(await page.evaluate(() => getComputedStyle(document.body).fontSize)).toBe('22px');
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-08-home-large-text');

    const account = await site.account(admin, réka.account.id);
    expect(account).toMatchObject({ state: 'signed-in', devices: 1 });
    expect(account.invite).toMatchObject({ state: 'open', uses: 1 });

    // An account set to English, on another device whose browser is Hungarian.
    const emma = await site.createAccount(admin, { name: 'Emma Kovács', lang: 'en' });
    const other = await site.newDevice();
    await other.goto(emma.invite.link);
    await expect(heading(other, hu('join.title'))).toBeVisible();
    await joinButton(other).click();
    await expect(heading(other, en('home.title', { name: 'Emma Kovács' }))).toBeVisible();
    await expect(other.locator('html')).toHaveAttribute('lang', 'en');
    await expect(other.locator('html')).toHaveAttribute('data-text-size', 'normal');
    await screenshot(other, testInfo, 'join-09-home-english');
  });

  test('uses nothing up by opening the link: only the press of the button does', async ({
    page,
    site,
  }) => {
    const { admin, account, invite } = await withInvite(site);

    // A link preview or a scanner fetches the page and runs nothing.
    const preview = await site.client().get<string>('/join');
    expect(preview.status).toBe(200);
    expect(preview.body).toContain('<div id="app">');
    // A browser opens it and the page is left alone.
    await page.goto(invite.link);
    await expect(joinButton(page)).toBeVisible();
    await page.waitForLoadState('networkidle');
    let now = await site.account(admin, account.id);
    expect(now).toMatchObject({ state: 'never-opened', devices: 0 });
    expect(now.invite).toMatchObject({ state: 'unused', uses: 0 });

    // The token is not in the tab's history either: coming back to the
    // entry finds the join address without it.
    expect(page.url()).toBe(`${ORIGIN}/join`);
    await page.goto('/robots.txt');
    await page.goBack();
    expect(page.url()).toBe(`${ORIGIN}/join`);
    expect(await page.evaluate(() => window.location.hash)).toBe('');

    // Opened again in the tab that shows the join page (only the fragment of
    // the address changes, no page is loaded), and pressed: now it counts.
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    await page.goto(invite.link);
    await expect(joinButton(page)).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/join`);
    await joinButton(page).click();
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/`);
    now = await site.account(admin, account.id);
    expect(now).toMatchObject({ state: 'signed-in', devices: 1 });
    expect(now.invite).toMatchObject({ state: 'open', uses: 1 });
  });

  test('who opens the old link again on the signed-in device just goes on', async ({
    page,
    site,
  }, testInfo) => {
    const { admin, account, invite } = await withInvite(site);
    await page.goto(invite.link);
    await joinButton(page).click();
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();

    // The same message, tapped again: no button to press, no new device.
    await page.goto(invite.link);
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/`);
    await expect(joinButton(page)).toHaveCount(0);
    let now = await site.account(admin, account.id);
    expect(now.devices).toBe(1);
    expect(now.invite).toMatchObject({ state: 'open', uses: 1 });
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-10-home-link-opened-again');

    // The page offers the link to somebody else who may be at this device;
    // for the link of the account already signed in, that changes nothing.
    await page.getByRole('button', { name: hu('home.other.button') }).click();
    await expect(page.getByText(hu('home.other.same'))).toBeVisible();
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    now = await site.account(admin, account.id);
    expect(now.devices).toBe(1);
    expect(now.invite).toMatchObject({ state: 'open', uses: 1 });
  });

  test("can use their own invite on somebody else's signed-in device, when they ask to", async ({
    page,
    context,
    site,
  }) => {
    const admin = await site.bootstrapAdmin();
    const réka = await site.member(admin, { name: 'Nagy Réka' });
    const tamás = await site.createAccount(admin, { name: 'Kiss Tamás' });
    await site.signIn(context, réka);

    await page.goto(tamás.invite.link);
    // Réka's device stays Réka's, and the invite is untouched.
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    expect((await site.account(admin, tamás.account.id)).invite).toMatchObject({ uses: 0 });

    await page.getByRole('button', { name: hu('home.other.button') }).click();
    await expect(heading(page, hu('home.title', { name: 'Kiss Tamás' }))).toBeVisible();
    expect((await site.account(admin, tamás.account.id)).invite).toMatchObject({ uses: 1 });
    // Réka's session on this browser has ended.
    expect((await réka.client.get('/api/me')).status).toBe(401);
  });

  test('signs in a fourth device; once replaced, it gets the personal page and whom to call', async ({
    page,
    context,
    site,
  }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    await admin.client.ok('POST', '/api/admin/settings', {
      contact: { name: 'Kovács Géza', phone: '+36 30 123 4567' },
    });
    // An editor's link is a family link: it is not used up by three devices.
    const mária = await site.createAccount(admin, { name: 'Kovács Mária' });
    for (let device = 1; device <= 4; device += 1) {
      const { answer } = await site.redeem(mária.invite);
      expect(answer.outcome, `device ${device}`).toBe('ok');
    }
    // A new link for her ends this one, which then greets her by name.
    await site.newInvite(admin, mária.account.id);

    await page.goto(mária.invite.link);
    await joinButton(page).click();
    await expect(heading(page, hu('invite.expired.title', { name: 'Kovács Mária' }))).toBeVisible();
    await expect(heading(page, 'Kedves Kovács Mária, ez a meghívó lejárt.')).toBeVisible();
    await expect(page.getByText(hu('invite.contact', { name: 'Kovács Géza' }))).toBeVisible();
    const call = page.getByRole('link', { name: hu('invite.call', { phone: '+36 30 123 4567' }) });
    await expect(call).toHaveAttribute('href', 'tel:+36301234567');
    // Not signed in, and the address shows nothing of the link.
    expect(await context.cookies()).toEqual([]);
    expect(page.url()).toBe(`${ORIGIN}/join`);
    await expect(joinButton(page)).toHaveCount(0);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-11-invite-expired');

    expect((await site.account(admin, mária.account.id)).devices).toBe(4);

    // The same page for a browser set to English.
    const english = await site.newDevice({ locale: 'en-GB' });
    await english.goto(mária.invite.link);
    await joinButton(english).click();
    await expect(
      heading(english, en('invite.expired.title', { name: 'Kovács Mária' })),
    ).toBeVisible();
    await expect(
      english.getByRole('link', { name: en('invite.call', { phone: '+36 30 123 4567' }) }),
    ).toBeVisible();
    await screenshot(english, testInfo, 'join-12-invite-expired-english');
  });

  test('with five devices in use is told so, by name', async ({ page, site }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    const mária = await site.createAccount(admin, { name: 'Kovács Mária' });
    for (let device = 1; device <= 3; device += 1) await site.redeem(mária.invite);
    const second = await site.newInvite(admin, mária.account.id);
    for (let device = 4; device <= 5; device += 1) {
      expect((await site.redeem(second)).answer.outcome, `device ${device}`).toBe('ok');
    }
    // A third link, with which no device has come in yet: none of the five,
    // all in use, gives way to it. (A device that came in with the same
    // family link, in the same kind of browser, would: that is a browser
    // that keeps no cookie opening the link again.)
    const third = await site.newInvite(admin, mária.account.id);

    await page.goto(third.link);
    await joinButton(page).click();
    await expect(
      heading(page, hu('invite.deviceLimit.title', { name: 'Kovács Mária' })),
    ).toBeVisible();
    await expect(page.getByText(hu('invite.deviceLimit.lead'))).toBeVisible();
    // No contact has been set: the page says whom to turn to in general.
    await expect(page.getByText(hu('invite.ask'))).toBeVisible();
    await expect(page.getByRole('link')).toHaveCount(0);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-13-too-many-devices');
  });
});

test.describe('a link that the server does not know', () => {
  test('gets the page that names nobody and tells to ask the person who invited', async ({
    page,
    context,
    site,
  }, testInfo) => {
    const admin = await site.bootstrapAdmin();
    await admin.client.ok('POST', '/api/admin/settings', {
      contact: { name: 'Kovács Géza', phone: '+36 30 123 4567' },
    });
    await site.createAccount(admin, { name: 'Kovács Mária' });

    await page.goto(`/join#${'A'.repeat(43)}`);
    expect(page.url()).toBe(`${ORIGIN}/join`);
    await joinButton(page).click();
    await expect(heading(page, hu('invite.unknown.title'))).toBeVisible();
    await expect(page.getByText(hu('invite.unknown.lead'))).toBeVisible();
    const words = await page.locator('body').innerText();
    for (const secret of ['Kovács', 'Géza', 'Mária', '+36', '123']) {
      expect(words, `"${secret}" on the page`).not.toContain(secret);
    }
    await expect(page.getByRole('link')).toHaveCount(0);
    expect(await context.cookies()).toEqual([]);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-14-unknown-link');
  });

  test('is also what the invite of a disabled account gets', async ({ page, site }, testInfo) => {
    const { admin, account, invite } = await withInvite(site, 'Kovács Mária');
    await admin.client.ok('POST', `/api/admin/accounts/${account.id}/disable`);

    await page.goto(invite.link);
    await joinButton(page).click();
    await expect(heading(page, hu('invite.disabled.title'))).toBeVisible();
    await expect(page.getByText(hu('invite.ask'))).toBeVisible();
    expect(await page.locator('body').innerText()).not.toContain('Mária');
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-15-disabled-account');
  });
});

test.describe('somebody without a link', () => {
  test('sees a friendly page with no names and no hint of what is behind it', async ({
    page,
    context,
    site,
  }, testInfo) => {
    // A site nobody has set up yet says so.
    await page.goto('/');
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    await expect(page.getByText(hu('welcome.notReady'))).toBeVisible();
    await screenshot(page, testInfo, 'join-16-welcome-new-site');

    const admin = await site.bootstrapAdmin();
    await site.member(admin, { name: 'Nagy Réka' });
    await admin.client.ok('POST', '/api/tree/start', {
      facts: { given: 'Géza', surname: 'Kovács' },
    });

    for (const path of ['/', '/join', '/person/I1']) {
      await page.goto(path);
      await expect(heading(page, hu('welcome.title')), path).toBeVisible();
      await expect(page.getByText(hu('welcome.lead')), path).toBeVisible();
      await expect(page.getByText(hu('welcome.how')), path).toBeVisible();
      const words = await page.locator('body').innerText();
      for (const secret of ['Kovács', 'Géza', 'Nagy', 'Réka']) {
        expect(words, `"${secret}" on ${path}`).not.toContain(secret);
      }
      // Nothing to press but the language switch.
      await expect(page.getByRole('button')).toHaveCount(2);
      await expect(page.getByRole('link')).toHaveCount(0);
    }
    expect(await context.cookies()).toEqual([]);
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-17-welcome');

    // Magyar | English, on every public page; the choice stays on the device.
    await page.getByRole('button', { name: 'English' }).click();
    await expect(heading(page, en('welcome.title'))).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
    await page.reload();
    await expect(heading(page, en('welcome.title'))).toBeVisible();
    await screenshot(page, testInfo, 'join-18-welcome-english');
    await page.getByRole('button', { name: 'Magyar' }).click();
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
  });

  test('is greeted in the language of the address, then of the browser, then in Hungarian', async ({
    page,
    site,
  }) => {
    // The project's browser is Hungarian.
    await page.goto('/');
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    await page.goto('/?lang=en');
    await expect(heading(page, en('welcome.title'))).toBeVisible();

    const english = await site.newDevice({ locale: 'en-US' });
    await english.goto('/');
    await expect(heading(english, en('welcome.title'))).toBeVisible();
    await expect(english.locator('html')).toHaveAttribute('lang', 'en');
    await english.goto('/?lang=hu');
    await expect(heading(english, hu('welcome.title'))).toBeVisible();

    const german = await site.newDevice({ locale: 'de-DE' });
    await german.goto('/');
    await expect(heading(german, hu('welcome.title'))).toBeVisible();
  });
});

test.describe('family.example.org', () => {
  test('lands on the one site, in English, and an invite link survives the way', async ({
    page,
    site,
  }, testInfo) => {
    await page.goto(`${ENGLISH_ORIGIN}/`);
    expect(page.url()).toBe(`${ORIGIN}/?lang=en`);
    await expect(heading(page, en('welcome.title'))).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');

    const admin = await site.bootstrapAdmin();
    const emma = await site.createAccount(admin, { name: 'Emma Kovács', lang: 'en' });
    // The same link with the other host name: the forward keeps the path,
    // and the browser carries the fragment over.
    await page.goto(`${ENGLISH_ORIGIN}/join#${emma.invite.token}`);
    await expect(joinButton(page)).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/join?lang=en`);
    await expect(heading(page, en('join.title'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-19-invite-english-address');

    await joinButton(page).click();
    await expect(heading(page, en('home.title', { name: 'Emma Kovács' }))).toBeVisible();
    expect(page.url()).toBe(`${ORIGIN}/`);
  });
});

test.describe('a signed-in device', () => {
  let admin: Member;
  let réka: Member;

  test.beforeEach(async ({ context, site }) => {
    admin = await site.bootstrapAdmin();
    réka = await site.member(admin, { name: 'Nagy Réka' });
    await site.signIn(context, réka);
  });

  test('signs out only after being told what that means', async ({ page, context }, testInfo) => {
    await page.goto('/');
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();

    await page.getByRole('button', { name: hu('home.signOut') }).click();
    await expect(page.getByText(hu('home.signOut.warning'))).toBeVisible();
    await expectComfortable(page);
    await screenshot(page, testInfo, 'join-20-sign-out-question');
    // "Mégse" leaves everything as it was.
    await page.getByRole('button', { name: hu('common.cancel') }).click();
    await expect(page.getByText(hu('home.signOut.warning'))).toHaveCount(0);
    expect(await context.cookies()).toHaveLength(1);

    await page.getByRole('button', { name: hu('home.signOut') }).click();
    await page.getByRole('button', { name: hu('home.signOut.confirm') }).click();
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    expect(await context.cookies()).toEqual([]);
    expect((await réka.client.get('/api/me')).status).toBe(401);
    // The other device of the family is not touched.
    expect((await admin.client.get('/api/me')).status).toBe(200);
  });

  test('changes the language for the account, not only for the page', async ({ page }) => {
    await page.goto('/');
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    await page.getByRole('button', { name: 'English' }).click();
    await expect(heading(page, en('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    await expect
      .poll(async () => (await réka.client.ok<Me>('GET', '/api/me')).account.lang)
      .toBe('en');
    await page.reload();
    await expect(heading(page, en('home.title', { name: 'Nagy Réka' }))).toBeVisible();
  });

  test('that an administrator signed out lands on the welcome page', async ({ page, site }) => {
    await page.goto('/');
    await expect(heading(page, hu('home.title', { name: 'Nagy Réka' }))).toBeVisible();
    await admin.client.ok('POST', `/api/admin/accounts/${réka.me.account.id}/disable`);
    await page.reload();
    await expect(heading(page, hu('welcome.title'))).toBeVisible();
    expect((await site.account(admin, réka.me.account.id)).disabled).toBe(true);
  });
});
