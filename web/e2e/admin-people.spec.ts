// The first half of the admin area: the admin password asked for when needed and the action carried
// out after it, an account made for a relative with the language and text
// size preset, the invite shown once with a QR code drawn in the page that
// holds exactly the link, the relative joining with it, a role change, a
// device signed out, the account disabled, the window locked, and the area
// refused to everybody who is not an administrator. Both windows, Hungarian.
// Screenshots go to $E2E_OUT/screenshots/admin-*.
import type { Page } from '@playwright/test';
import { modulesFromPath, readQr } from '../src/lib/admin/testing';
import {
  ADMIN_PASSWORD,
  expect,
  expectComfortable,
  screenshot,
  test,
  type Member,
  type Site,
} from './support/app';
import { auditScreen } from './support/measure';
import { ORIGIN } from './support/settings';
import { hu, pattern } from './support/texts';
import { ready } from './support/walk';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // An action that meets a closed admin window is answered 403
  // step-up-required (that is how the page learns to ask for the password),
  // and the wrong password of the test is answered 403 as well. The browser
  // notes every such answer in its console. Nothing else is let through.
  problems.allow(/^403 (GET|POST) https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+$/);
  problems.allow(
    /^Failed to load resource: the server responded with a status of 403 \(Forbidden\) \[https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+\]$/,
  );
});

const area = (page: Page) => page.locator('.adm-page');
const heading = (page: Page) => page.getByRole('heading', { level: 1 });
const prompt = (page: Page) => page.locator('form[data-prompt]');
const action = (page: Page, name: string) => page.locator(`[data-action="${name}"]`).first();

/** The first administrator, signed in on the page's browser, the admin window closed. */
async function admin(site: Site, page: Page): Promise<Member> {
  const member = await site.bootstrapAdmin('Kovács Géza');
  // The helper leaves the window open; a real visit starts with it closed.
  await member.client.ok('POST', '/api/admin/stepup/end');
  await site.signIn(page.context(), member);
  return member;
}

/** Enters the admin password in the prompt that is on the screen. */
async function enterPassword(page: Page, password = ADMIN_PASSWORD): Promise<void> {
  await expect(prompt(page)).toBeVisible();
  await page.locator('#admin-password').fill(password);
  await prompt(page).locator('button[type="submit"]').click();
}

/** What the server says to a device about who it is: 200 signed in, 401 not. */
async function meStatus(page: Page): Promise<number> {
  return page.evaluate(async () => (await fetch('/api/me')).status);
}

/** Everything the page could keep or show: address, history, storage. */
async function traces(page: Page): Promise<string> {
  return page.evaluate(() =>
    JSON.stringify({
      url: location.href,
      history: history.state as unknown,
      local: { ...localStorage },
      session: { ...sessionStorage },
      cookies: document.cookie,
      title: document.title,
    }),
  );
}

test('an administrator makes an account, shares the invite and looks after the account', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(180_000);
  const boss = await admin(site, page);

  // What the admin's page shows and keeps, watched from the start.
  const said: string[] = [];
  const addresses: string[] = [];
  page.on('console', (message) => said.push(message.text()));
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame()) addresses.push(frame.url());
  });

  // From "Névjegy": the button is there for administrators.
  await page.goto('/about');
  await action(page, 'admin').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin`);
  await expect(heading(page)).toHaveText(hu('admin.title'));
  await expect(page.locator('[data-window="closed"]')).toBeVisible();
  // The home lists the sections, the unread notices beside "Értesítések"
  // (the administrator's own new device and password, at least).
  // All nine sections are built (the tree's five came with admin-tree.spec.ts).
  await expect(page.locator('[data-sections] [data-section]')).toHaveCount(9);
  await expect(page.locator('[data-later]')).toHaveCount(0);
  await expect(page.locator('[data-section="notices"] [data-unread]')).not.toHaveAttribute(
    'data-unread',
    '0',
  );
  await ready(page);
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-01-home');

  // "Fiókok és meghívók" needs the admin password: the prompt comes up.
  await page.locator('[data-section="accounts"] a').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/accounts`);
  await expect(prompt(page)).toBeVisible();
  await expect(page.locator('#admin-password')).toBeFocused();
  await screenshot(page, testInfo, 'admin-02-prompt');

  // A wrong password says how long to wait, in words.
  await enterPassword(page, 'ez nem a jó jelszó, nem bizony');
  await expect(prompt(page).getByRole('alert')).toHaveText(
    hu('admin.error.wrongPassword', { wait: '1 másodperc' }),
  );
  await expectComfortable(page);
  await page.waitForTimeout(1_200);
  // The right one opens the window, and the page that asked comes up.
  await enterPassword(page);
  await expect(prompt(page)).toHaveCount(0);
  await expect(page.locator('[data-window="open"]')).toContainText(
    pattern('hu', 'admin.window.open'),
  );
  await expect(page.locator('[data-accounts] [data-account]')).toHaveCount(1);

  // A new account: Kovács Erzsébet, editor, Magyar, A+.
  await action(page, 'new-account').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/new`);
  await page.locator('#account-name').fill('Kovács Erzsébet');
  await page.locator('[data-role-option="editor"]').click();
  await page.locator('[data-field="lang"] label', { hasText: 'Magyar' }).click();
  await page.locator('[data-field="textSize"] label', { hasText: hu('admin.size.large') }).click();
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-03-new-account');
  await action(page, 'save').click();

  // The share sheet: the link once, its QR code drawn in the page.
  await expect(page).toHaveURL(/\/admin\/accounts\/a[0-9a-f]+\/invite$/);
  const id = /\/accounts\/(a[0-9a-f]+)\/invite$/.exec(page.url())?.[1] ?? '';
  const sheet = page.locator('[data-share]');
  await expect(sheet).toBeVisible();
  await expect(sheet).toContainText(hu('admin.share.once'));
  // An editor's link is a family link: until when, on several devices; no
  // word of 24 hours or three devices, which are an administrator's rule.
  await expect(sheet).toContainText(pattern('hu', 'admin.invite.family'));
  await expect(sheet).toContainText(hu('admin.share.replaces'));
  await expect(sheet).not.toContainText('24 órán');
  const link = await page.locator('#share-link').inputValue();
  expect(link).toMatch(new RegExp(`^${ORIGIN}/join#[A-Za-z0-9_-]{43}$`));
  const qr = sheet.locator('svg.qr');
  const side = Number(await qr.getAttribute('data-qr-side'));
  const d = (await qr.locator('path').getAttribute('d')) ?? '';
  expect(readQr(modulesFromPath(d, side))).toBe(link);
  // The message, in the account's language, greets her by name.
  const message = await page.locator('#share-message').inputValue();
  expect(message.startsWith(hu('admin.share.message.dear', { name: 'Kovács Erzsébet' }))).toBe(
    true,
  );
  expect(message).toContain(link);
  await page.locator('#share-greeting').fill('Erzsi néni');
  await expect(page.locator('#share-message')).toHaveValue(/^Kedves Erzsi néni!/);
  // Copying says what it did (into the clipboard, or the link selected for copying by hand).
  await action(page, 'copy').click();
  await expect(sheet.getByRole('status')).toBeVisible();
  expect([hu('admin.share.copied'), hu('admin.share.copyFailed')]).toContain(
    (await sheet.getByRole('status').textContent())?.trim(),
  );
  if ((await sheet.getByRole('status').textContent())?.trim() === hu('admin.share.copyFailed')) {
    // No clipboard here: the link is selected, ready for Ctrl+C.
    await expect(page.locator('#share-link')).toBeFocused();
    expect(
      await page.evaluate(() => {
        const box = document.querySelector<HTMLTextAreaElement>('#share-link');
        return box ? box.value.slice(box.selectionStart, box.selectionEnd) : '';
      }),
    ).toBe(link);
  }
  await ready(page);
  await expectComfortable(page);
  const audit = await auditScreen(page, 'admin-share', { maxStops: 80 });
  expect.soft(audit.problems, 'the share sheet').toEqual([]);
  await screenshot(page, testInfo, 'admin-04-share');
  // On paper: the sheet alone.
  await page.emulateMedia({ media: 'print' });
  await expect(page.locator('.adm-actions [data-action="copy"]')).toBeHidden();
  await expect(qr).toBeVisible();
  await screenshot(page, testInfo, 'admin-05-print');
  await page.emulateMedia({ media: 'screen' });

  // Another device opens the link: signed in, Hungarian, A+.
  const other = await site.newDevice();
  await other.goto(link);
  await other.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ }).click();
  // The tree, since the site has one.
  await expect(other.locator('.tree[data-focus]')).toBeVisible();
  await expect(other.locator('html')).toHaveAttribute('lang', 'hu');
  await expect(other.locator('html')).toHaveAttribute('data-text-size', 'large');
  expect(await meStatus(other)).toBe(200);

  // Closing the sheet forgets the link; the account page says where she stands.
  await action(page, 'close-share').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/${id}`);
  await expect(page.locator('#share-link')).toHaveCount(0);
  await expect(heading(page)).toHaveText('Kovács Erzsébet');
  await page.reload();
  await expect(page.locator('[data-device]')).toHaveCount(1);
  await expect(page.locator('[data-facts] [data-role]')).toHaveAttribute('data-role', 'editor');
  await expect(page.locator('[data-invite="open"]')).toContainText(
    pattern('hu', 'admin.invite.family'),
  );
  await ready(page);
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-06-account');

  // The role: what the change does is said before it is saved.
  await action(page, 'change-role').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/${id}/role`);
  await page.locator('[data-role-option="admin"]').click();
  await expect(page.locator('[data-consequences]')).toContainText(
    hu('admin.role.toAdmin.signOut', { name: 'Kovács Erzsébet' }),
  );
  await page.locator('[data-role-option="viewer"]').click();
  await expect(page.locator('[data-consequences]')).toContainText(
    hu('admin.role.stays', { name: 'Kovács Erzsébet' }),
  );
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-07-role');
  await action(page, 'save').click();
  await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/${id}`);
  await expect(page.getByText(hu('admin.role.saved'), { exact: true })).toBeVisible();
  await expect(page.locator('[data-facts] [data-role]')).toHaveAttribute('data-role', 'viewer');
  expect((await site.account(boss, id)).role).toBe('viewer');
  // Her device stays signed in.
  expect(await meStatus(other)).toBe(200);

  // Her device signed out: asked first, then gone.
  const device = page.locator('[data-device]');
  await device.locator('[data-action="sign-out-device"]').click();
  await expect(device.locator('[data-confirm]')).toBeVisible();
  await screenshot(page, testInfo, 'admin-08-sign-out');
  await device.locator('[data-action="confirm"]').click();
  await expect(page.getByText(hu('admin.device.signedOut'), { exact: true })).toBeVisible();
  await expect(page.locator('[data-device]')).toHaveCount(0);
  expect(await meStatus(other)).toBe(401);

  // Disabled: asked first.
  await action(page, 'disable').click();
  await expect(page.locator('[data-part="disable"] [data-confirm]')).toContainText(
    hu('admin.disable.question'),
  );
  await action(page, 'confirm').click();
  await expect(page.locator('[data-disabled]')).toBeVisible();
  await expect(page.getByText(hu('admin.disable.done'), { exact: true })).toBeVisible();
  expect((await site.account(boss, id)).disabled).toBe(true);
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-09-disabled');

  // Locked: the window closes, and the next action asks again.
  await action(page, 'lock').click();
  await expect(page.locator('[data-window="closed"]')).toContainText(hu('admin.window.locked'));
  await action(page, 'enable').click();
  await expect(prompt(page)).toBeVisible();
  // Given up: nothing changes, and the page says why.
  await prompt(page)
    .getByRole('button', { name: hu('common.cancel') })
    .click();
  await expect(prompt(page)).toHaveCount(0);
  await expect(page.locator('[data-disabled]')).toBeVisible();
  // Asked again, the action is carried out after the password.
  await action(page, 'enable').click();
  await enterPassword(page);
  await expect(page.getByText(hu('admin.enable.done'), { exact: true })).toBeVisible();
  expect((await site.account(boss, id)).disabled).toBe(false);

  // The invite link was in no address, history entry, storage or console line.
  const token = link.split('#')[1] ?? '';
  expect(token.length).toBeGreaterThan(20);
  expect(addresses.some((address) => address.includes(token))).toBe(false);
  expect(said.some((line) => line.includes(token))).toBe(false);
  expect(await traces(page)).not.toContain(token);
  expect(await site.logs()).not.toContain(token);
});

test('the notices say what happened in sentences, and settings keep the contact', async ({
  page,
  site,
}, testInfo) => {
  await admin(site, page);
  await page.goto('/admin/notices');
  await expect(heading(page)).toHaveText(hu('admin.section.notices'));
  // Reading the notices needs no password.
  await expect(prompt(page)).toHaveCount(0);
  const notices = page.locator('[data-notice]');
  await expect(notices.first()).toBeVisible();
  await expect(page.locator('[data-notice="password-set"]')).toBeVisible();
  // One heading structure: the page's name once, then its two parts, each
  // with a name of its own (the list's heading used to repeat the page's).
  await expect(
    page.locator('[data-part="alerts"] [data-alerts], [data-alert]').first(),
  ).toBeVisible();
  const headings = await page
    .locator('.adm-content')
    .evaluate((content) =>
      [...content.querySelectorAll('h1, h2, h3, h4')].map((h) => [
        h.tagName,
        h.textContent?.trim(),
      ]),
    );
  expect(headings).toEqual([
    ['H1', hu('admin.section.notices')],
    ['H2', hu('admin.alerts.title')],
    ['H2', hu('admin.notices.list')],
  ]);
  expect(hu('admin.notices.list')).not.toBe(hu('admin.section.notices'));
  for (const text of await notices.allTextContents()) expect(text).not.toMatch(/\{[a-z]+\}/);
  await ready(page);
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-10-notices');
  // Marking them read needs it.
  await action(page, 'read-all').click();
  await enterPassword(page);
  await expect(page.locator('[data-notice][data-unread="true"]')).toHaveCount(0);

  await page.goto('/admin/settings');
  await page.locator('#contact-name').fill('Kovács Géza');
  await page.locator('#contact-phone').fill('+36 30 123 4567');
  await action(page, 'save').click();
  await expect(page.getByText(hu('admin.settings.saved'), { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.locator('#contact-phone')).toHaveValue('+36 30 123 4567');
  await expectComfortable(page);
  await screenshot(page, testInfo, 'admin-11-settings');
});

test('editors and viewers cannot reach the admin area', async ({ page, site }, testInfo) => {
  const boss = await site.bootstrapAdmin();
  for (const role of ['editor', 'viewer'] as const) {
    const member = await site.member(boss, { name: `Nagy Réka ${role}`, role });
    const device = await site.newDevice();
    await site.signIn(device.context(), member);
    await device.goto('/about');
    await expect(device.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(device.locator('[data-action="admin"]')).toHaveCount(0);
    await device.goto('/admin/accounts');
    await expect(device.locator('[data-admin="refused"]')).toBeVisible();
    await expect(device.locator('[data-refused]')).toHaveText(hu('admin.notAdmin'));
    await expect(device.locator('form[data-prompt]')).toHaveCount(0);
    if (role === 'viewer') await screenshot(device, testInfo, 'admin-12-refused');
  }
  // The page that is not signed in at all is the join page, not the admin area.
  await page.goto('/admin');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(area(page)).toHaveCount(0);
});
