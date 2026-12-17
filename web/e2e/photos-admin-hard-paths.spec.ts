// Photos and administration, the harder paths, against the real server
// (testdata/fixtures, invented people), in both windows.
//
//   - "Fénykép hozzáadása": with a picture chosen, Forgatás, Mentés and
//     Mégse are in the window together with the picture at A+, on a desktop
//     and on a phone; a phone has "Fénykép készítése most" (the camera) as
//     well as "Fénykép kiválasztása";
//   - a picture over 32 MB that the browser can open is made smaller and
//     added, and a screen reader hears the stage, not every percent;
//   - an unfinished upload of another person is not dropped without asking;
//   - an upload whose answer was lost after the server attached it: after
//     "Próbálja újra" the tree card has the photo without a reload;
//   - the note "the file chosen earlier was lost" reaches the same account only;
//   - another open device sees the tree go read-only and come back, without a reload;
//   - administration: a new account or an import whose answer was lost is
//     not made twice; making somebody an administrator asks first; the
//     password prompt sends nothing during the wait; the printed invite is
//     in the invited person's language.
import { writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, Route } from '@playwright/test';
import {
  ADMIN_PASSWORD,
  expect,
  screenshot,
  test,
  type Member,
  type Problems,
  type Site,
} from './support/app';
import { drawn } from './support/pictures';
import { ORIGIN } from './support/settings';
import { hu, text } from './support/texts';
import { card, ready, signIn } from './support/walk';

test.use({ tree: 'small' });

/** Kovács János, 1939–†2010. */
const FATHER = 'I6';
/** Kovács Zalán, 2023: no photo yet. */
const YOUNGEST = 'I41';

const addScreen = (page: Page) => page.locator('section[data-photo-add]');
const failure = (page: Page) => addScreen(page).locator('[data-failure]');
const action = (scope: Page | Locator, name: string) =>
  scope.locator(`[data-action="${name}"]`).first();

interface PhotoList {
  rev: number;
  photos: { id: string; main: boolean }[];
}
const photosOf = (member: Member, person: string) =>
  member.client.ok<PhotoList>('GET', `/api/people/${person}/photos`);

/** Sends the request on to the server as it is (its answer is then dropped by the caller). */
async function passOn(route: Route) {
  const request = route.request();
  const headers = await request.allHeaders();
  const clean: Record<string, string> = {};
  for (const [name, value] of Object.entries(headers)) {
    if (!name.startsWith(':')) clean[name] = value;
  }
  clean['host'] = 'csaladfa.example.org';
  return route.fetch({ url: request.url().replace(ORIGIN, 'https://127.0.0.1'), headers: clean });
}

/** The request reaches the server and is carried out; its answer never arrives. */
function loseAnswer(problems: Problems): (route: Route) => Promise<void> {
  problems.allow(/ERR_CONNECTION_RESET/);
  return async (route) => {
    await passOn(route);
    await route.abort('connectionreset');
  };
}

/** Moves inside the app without loading the page again (the browser's Back and Forward do the same). */
async function inApp(page: Page, path: string): Promise<void> {
  await page.evaluate((to) => {
    window.history.pushState(null, '', to);
    window.dispatchEvent(new PopStateEvent('popstate'));
  }, path);
}

async function choose(page: Page, file: { name: string; mimeType: string; buffer: Buffer }) {
  const chooser = page.waitForEvent('filechooser');
  await action(addScreen(page), 'choose').click();
  await (await chooser).setFiles(file);
}

/** Wholly in the window, and not under a bar that sticks to its edge. */
function inWindow(locator: Locator): Promise<boolean> {
  return locator.evaluate((element) => {
    const box = element.getBoundingClientRect();
    if (box.height === 0 || box.top < 0 || box.bottom > window.innerHeight) return false;
    const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
    return hit !== null && (hit === element || element.contains(hit));
  });
}

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser: no fault.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}(\/(avatar|thumb))?$/,
  );
});

// --- photos ----------------------------------------------------------------------------------

test('with a picture chosen, Forgatás, Mentés and Mégse are in the window with it at A+', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(120_000);
  await signIn(site, page, 'hu', 'large');
  const phone = testInfo.project.name === 'phone';
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');

  // The camera has its own button on a phone; a desktop offers the files alone.
  if (phone) {
    await expect(action(addScreen(page), 'camera')).toHaveText(hu('photo.add.camera'));
    await expect(addScreen(page).locator('input[data-camera-input]')).toHaveAttribute(
      'capture',
      'environment',
    );
  } else {
    await expect(action(addScreen(page), 'camera')).toHaveCount(0);
    await expect(addScreen(page).locator('input[capture]')).toHaveCount(0);
  }
  await expect(addScreen(page).locator('input[data-photo-input]')).not.toHaveAttribute('capture');
  await screenshot(page, testInfo, 'review-photo-choose-aplus');

  for (const [name, width, height] of [
    ['wide', 1200, 800],
    ['tall', 800, 1200],
  ] as const) {
    await choose(page, {
      name: `${name}.jpg`,
      mimeType: 'image/jpeg',
      buffer: await drawn(page, 'upright', 'image/jpeg', width, height),
    });
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
    await expect(addScreen(page).locator('canvas[data-preview]')).toBeVisible();
    await expect(addScreen(page).locator('figcaption')).toBeFocused();
    for (const what of ['rotate', 'save', 'cancel']) {
      await expect
        .poll(() => inWindow(action(addScreen(page), what)), { message: `${name}: ${what}` })
        .toBe(true);
    }
    // The picture is in view too (its middle at least: a tall one may be cut at the top).
    await expect
      .poll(() =>
        addScreen(page)
          .locator('canvas[data-preview]')
          .evaluate((canvas) => {
            const box = canvas.getBoundingClientRect();
            const middle = box.top + box.height / 2;
            return middle > 0 && middle < window.innerHeight;
          }),
      )
      .toBe(true);
    await screenshot(page, testInfo, `review-photo-ready-aplus-${name}`);
  }
});

test('after a lost connection the message, Próbálja újra and Mégse are in the window together at A+', async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(120_000);
  await signIn(site, page, 'hu', 'large');
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');

  for (const [name, width, height] of [
    ['wide', 1200, 800],
    ['tall', 800, 1200],
  ] as const) {
    await choose(page, {
      name: `${name}.jpg`,
      mimeType: 'image/jpeg',
      buffer: await drawn(page, 'upright', 'image/jpeg', width, height),
    });
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
    problems.allow(/ERR_INTERNET_DISCONNECTED/);
    await page.route('**/api/media/upload?*', (route) => route.abort('internetdisconnected'), {
      times: 1,
    });
    await action(addScreen(page), 'save').click();
    await expect(failure(page)).toHaveAttribute('data-failure', 'network');
    await expect(failure(page)).toBeFocused();
    await expect(action(addScreen(page), 'save')).toHaveText(hu('common.retry'));
    for (const what of ['save', 'cancel']) {
      await expect
        .poll(() => inWindow(action(addScreen(page), what)), { message: `${name}: ${what}` })
        .toBe(true);
    }
    await expect
      .poll(() => inWindow(failure(page)), { message: `${name}: the message` })
      .toBe(true);
    await screenshot(page, testInfo, `review-photo-lost-aplus-${name}`);
  }
});

test('a picture over 32 MB that the browser can open is made smaller and added; a reader hears the stage', async ({
  page,
  site,
}) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  await page.goto(`/person/${YOUNGEST}/photo`);
  const small = await drawn(page, 'upright', 'image/jpeg', 300, 200);
  // A real picture with 33 MB of nothing after it: more than the site takes.
  const big = Buffer.concat([small, Buffer.alloc(33 * 1024 * 1024)]);
  const bodies: number[] = [];
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    '**/api/media/upload?*',
    async (route) => {
      bodies.push(route.request().postDataBuffer()?.length ?? -1);
      await held;
      await route.continue();
    },
    { times: 1 },
  );
  await choose(page, { name: 'nagy.jpg', mimeType: 'image/jpeg', buffer: big });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await expect(addScreen(page).locator('canvas[data-preview]')).toBeVisible();
  await action(addScreen(page), 'save').click();
  await expect(addScreen(page).locator('.status[data-progress]')).toBeVisible();
  // The live region says the stage; the percentage is seen but not read out at every step.
  const spoken = addScreen(page).locator('[data-spoken]');
  await expect(spoken).toHaveAttribute('aria-live', 'polite');
  await expect(spoken).toHaveText(/^(Feltöltés…|A kép feldolgozása…)$/);
  await expect(spoken).not.toHaveText(/%/);
  await expect(addScreen(page).locator('.progress-words')).toHaveAttribute('aria-hidden', 'true');
  release();
  const doneCard = addScreen(page).locator('[data-done]');
  await expect(doneCard).toBeVisible({ timeout: 30_000 });
  // What went was the small JPEG the page made, not the 33 MB file.
  expect(bodies).toHaveLength(1);
  expect(bodies[0]).toBeGreaterThan(0);
  expect(bodies[0]).toBeLessThan(2 * 1024 * 1024);
  expect((await photosOf(member, YOUNGEST)).photos).toHaveLength(1);
});

test("an unfinished upload of another person's photo is not dropped without asking", async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(120_000);
  await signIn(site, page);
  await page.goto(`/person/${YOUNGEST}/photo`);
  await choose(page, {
    name: 'zalan.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'upright', 'image/jpeg', 300, 200),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  problems.allow(/ERR_INTERNET_DISCONNECTED/);
  await page.route('**/api/media/upload?*', (route) => route.abort('internetdisconnected'), {
    times: 1,
  });
  await action(addScreen(page), 'save').click();
  await expect(failure(page)).toHaveAttribute('data-failure', 'network');

  // Another person's screen: it says so, and offers the way back or to drop it.
  await inApp(page, `/person/${FATHER}/photo`);
  const held = addScreen(page).locator(`[data-held-elsewhere="${YOUNGEST}"]`);
  await expect(held).toBeVisible();
  await expect(held).toContainText('Kovács Zalán');
  await expect(action(addScreen(page), 'choose')).toHaveCount(0);
  await screenshot(page, testInfo, 'review-photo-held-elsewhere');
  await action(addScreen(page), 'held-back').click();
  await expect(page).toHaveURL(new RegExp(`/person/${YOUNGEST}/photo$`));
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'failed');
  await expect(action(addScreen(page), 'save')).toHaveText(hu('common.retry'));

  // Dropped on purpose: the other screen starts afresh, and so does the first one.
  await inApp(page, `/person/${FATHER}/photo`);
  await action(addScreen(page), 'held-drop').click();
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
  await expect(action(addScreen(page), 'choose')).toBeVisible();
  await inApp(page, `/person/${YOUNGEST}/photo`);
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
});

test('an upload whose answer was lost after the server attached it: the tree card gets the photo without a reload', async ({
  page,
  site,
  problems,
}) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  await page.goto(`/tree/${YOUNGEST}`);
  await ready(page);
  await expect(card(page, YOUNGEST).first().locator('image.photo')).toHaveCount(0);
  await inApp(page, `/person/${YOUNGEST}/photo`);
  await choose(page, {
    name: 'zalan.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'upright', 'image/jpeg', 300, 200),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await page.route('**/api/media/upload?*', loseAnswer(problems), { times: 1 });
  await action(addScreen(page), 'save').click();
  await expect(failure(page)).toHaveAttribute('data-failure', 'network', { timeout: 30_000 });
  expect((await photosOf(member, YOUNGEST)).photos).toHaveLength(1);
  await action(addScreen(page), 'save').click();
  await expect(addScreen(page).locator('[data-done]')).toBeVisible({ timeout: 30_000 });
  expect((await photosOf(member, YOUNGEST)).photos).toHaveLength(1);
  await inApp(page, `/tree/${YOUNGEST}`);
  await expect(card(page, YOUNGEST).first().locator('image.photo')).toHaveCount(1, {
    timeout: 15_000,
  });
});

test('the note that a chosen file was lost reaches the same account only', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  await page.goto('/');
  await ready(page);
  const keep = (note: unknown) =>
    page.evaluate((value) => window.sessionStorage.setItem('ft.photo.lost', value), note as string);
  // Left by another account in this tab (a shared computer): nothing is said, and it is gone.
  await keep(JSON.stringify({ account: 'a0000000000', person: YOUNGEST }));
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
  await expect(addScreen(page).locator('[data-lost]')).toHaveCount(0);
  expect(await page.evaluate(() => window.sessionStorage.getItem('ft.photo.lost'))).toBeNull();
  // The old form, a bare person id, names no account: nothing either.
  await keep(YOUNGEST);
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page).locator('[data-lost]')).toHaveCount(0);
  // Left by this account: said once.
  await keep(JSON.stringify({ account: member.me.account.id, person: YOUNGEST }));
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page).locator('[data-lost]')).toHaveText(hu('photo.add.lost'));
});

test('another open device sees the tree go read-only and come back, without a reload', async ({
  page,
  site,
}) => {
  test.setTimeout(180_000);
  const boss = await site.bootstrapAdmin('Kovács Géza');
  const editor = await site.member(boss, { name: 'Pintér Bori', role: 'editor' });
  await site.signIn(page.context(), editor);
  await page.goto('/');
  await ready(page);
  const banner = page.locator('[data-needs-admin="member"]');
  await expect(banner).toHaveCount(0);
  await page.evaluate(() => ((window as unknown as { __kept?: boolean }).__kept = true));

  // The file is broken by hand (nobody has the permanent id the site needs).
  writeFileSync(
    join(site.dataDir, 'tree.ged'),
    '0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n1 SEX F\n' +
      '0 @I2@ INDI\n1 NAME Ferenc /Kovács/\n1 SEX M\n0 TRLR\n',
  );
  await site.restart();
  // The tab is looked at again (as after a phone's screen lock).
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(banner).toHaveText(hu('tree.needsAdmin'), { timeout: 30_000 });

  // An administrator repairs it.
  await boss.client.ok('POST', '/api/admin/stepup', { password: ADMIN_PASSWORD });
  await boss.client.ok('POST', '/api/admin/repair', {});
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(banner).toHaveCount(0, { timeout: 30_000 });
  // Still the same page: it was never loaded again.
  expect(await page.evaluate(() => (window as unknown as { __kept?: boolean }).__kept)).toBe(true);
});

// --- administration ----------------------------------------------------------------------------

/** The first administrator, signed in on the page's browser, the admin window open. */
async function administrator(site: Site, page: Page): Promise<Member> {
  const boss = await site.bootstrapAdmin('Kovács Géza');
  await site.signIn(page.context(), boss);
  return boss;
}

interface AccountList {
  accounts: { id: string; name: string; role: string }[];
}

test('a new account whose answer was lost is not made twice', async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(120_000);
  const boss = await administrator(site, page);
  await page.goto('/admin/accounts/new');
  await page.locator('#account-name').fill('Kovács Erzsébet');
  let lost = false;
  const lose = loseAnswer(problems);
  await page.route('**/api/admin/accounts', async (route) => {
    if (route.request().method() !== 'POST' || lost) return route.continue();
    lost = true;
    await lose(route);
  });
  await action(page, 'save').click();
  // The page looked: the account was made, so its page opens and says what to do.
  await expect(page).toHaveURL(/\/admin\/accounts\/a[0-9a-f]+$/, { timeout: 30_000 });
  await expect(page.getByText(hu('admin.new.lost'))).toBeVisible();
  await expect(action(page, 'new-invite')).toBeVisible();
  await screenshot(page, testInfo, 'review-admin-new-lost');
  const list = await boss.client.ok<AccountList>('GET', '/api/admin/accounts');
  expect(list.accounts.filter((account) => account.name === 'Kovács Erzsébet')).toHaveLength(1);
});

const SMALL_FILE = [
  '0 HEAD',
  '1 SOUR TESZTPROGRAM',
  '1 GEDC',
  '2 VERS 5.5.1',
  '2 FORM LINEAGE-LINKED',
  '1 CHAR UTF-8',
  '0 @I1@ INDI',
  '1 NAME Tihamér /Bodnár/',
  '1 SEX M',
  '0 @I2@ INDI',
  '1 NAME Aranka /Kiss/',
  '1 SEX F',
  '0 TRLR',
  '',
].join('\r\n');

interface TreeModel {
  rev: number;
  persons: { id: string }[];
}

test('an import whose confirmation answer was lost is found, not loaded twice, and taken back to the original tree', async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(180_000);
  const boss = await administrator(site, page);
  const before = await boss.client.ok<TreeModel>('GET', '/api/tree');
  await page.goto('/admin/import');
  await page.locator('[data-input="import"]').setInputFiles({
    name: 'bodnar.ged',
    mimeType: 'application/octet-stream',
    buffer: Buffer.from(SMALL_FILE),
  });
  await action(page, 'analyse').click();
  await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
  await action(page, 'load').click();
  await page.route('**/api/admin/import/confirm', loseAnswer(problems), { times: 1 });
  await page.locator('[data-confirm]:not(dialog) [data-action="confirm"]').click();
  await expect(page.locator('[data-import-done]')).toHaveText(
    hu('admin.import.done', { people: 2, families: 0 }),
    { timeout: 60_000 },
  );
  await expect(page.locator('[data-found-later]')).toHaveText(hu('admin.import.done.lost'));
  await expect(action(page, 'load')).toHaveCount(0);
  await screenshot(page, testInfo, 'review-admin-import-lost');
  const history = await boss.client.ok<{ entries: { kind: string }[] }>(
    'GET',
    '/api/admin/history?limit=50',
  );
  expect(history.entries.filter((entry) => entry.kind === 'import')).toHaveLength(1);
  expect((await boss.client.ok<TreeModel>('GET', '/api/tree')).persons).toHaveLength(2);

  // Taken back: the family's own tree, not the imported one.
  await action(page, 'undo-import').click();
  await page.locator('[data-confirm]:not(dialog) [data-action="confirm"]').click();
  await expect(page.locator('[data-import-undone]')).toBeVisible({ timeout: 60_000 });
  const after = await boss.client.ok<TreeModel>('GET', '/api/tree');
  expect(after.persons).toHaveLength(before.persons.length);
});

test('making somebody an administrator, or giving up one’s own role, asks first', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(120_000);
  const boss = await administrator(site, page);
  const { account } = await site.createAccount(boss, { name: 'Kovács Erzsébet', role: 'editor' });
  await page.goto(`/admin/accounts/${account.id}/role`);
  await page.locator('[data-role-option="admin"]').click();
  await action(page, 'save').click();
  const question = page.locator('[data-confirm]:not(dialog)');
  await expect(question).toContainText(hu('admin.role.confirm.question'));
  await expect(question).toContainText(
    hu('admin.role.toAdmin.signOut', { name: 'Kovács Erzsébet' }),
  );
  await screenshot(page, testInfo, 'review-admin-role-confirm');
  // Mégse: nothing sent, the button that asked has the focus again.
  await question.getByRole('button', { name: hu('common.cancel'), exact: true }).click();
  await expect(question).toHaveCount(0);
  await expect(action(page, 'save')).toBeFocused();
  expect((await site.account(boss, account.id)).role).toBe('editor');
  // Asked again and confirmed: the new administrator's invite is shown.
  await action(page, 'save').click();
  await question.locator('[data-action="confirm"]').click();
  await expect(page).toHaveURL(new RegExp(`/admin/accounts/${account.id}/invite$`));
  expect((await site.account(boss, account.id)).role).toBe('admin');

  // One's own role: the question says what is given up.
  await page.goto(`/admin/accounts/${boss.me.account.id}/role`);
  await page.locator('[data-role-option="editor"]').click();
  await action(page, 'save').click();
  await expect(page.locator('[data-confirm]:not(dialog)')).toContainText(
    hu('admin.role.confirm.self'),
  );
  await page
    .locator('[data-confirm]:not(dialog)')
    .getByRole('button', { name: hu('common.cancel'), exact: true })
    .click();
  expect((await site.account(boss, boss.me.account.id)).role).toBe('admin');
});

test('the password prompt sends nothing while the wait after a wrong password runs', async ({
  page,
  site,
  problems,
}) => {
  test.setTimeout(120_000);
  // The closed window and the wrong passwords are answered 403: expected here.
  problems.allow(/status of 403 \(Forbidden\) \[https:\/\/[^/]+\/api\/admin\/(accounts|stepup)\]$/);
  problems.allow(/^403 (GET|POST) https:\/\/[^/]+\/api\/admin\/(accounts|stepup)$/);
  const boss = await administrator(site, page);
  await boss.client.ok('POST', '/api/admin/stepup/end');
  const sent: string[] = [];
  page.on('request', (request) => {
    if (new URL(request.url()).pathname === '/api/admin/stepup' && request.method() === 'POST') {
      sent.push(request.url());
    }
  });
  await page.goto('/admin/accounts');
  const prompt = page.locator('form[data-prompt]');
  await expect(prompt).toBeVisible();
  const field = page.locator('#admin-password');
  const enter = prompt.locator('[data-action="enter"]');
  // Three wrong ones in a row: the third wait is four seconds.
  for (const round of [1, 2, 3]) {
    await field.fill('ez nem a jó jelszó, nem bizony');
    await expect(enter).toBeEnabled({ timeout: 5_000 });
    await enter.click();
    await expect.poll(() => sent.length).toBe(round);
  }
  await expect(enter).toHaveText(/Várjon: \d\smásodperc/);
  await expect(enter).toBeDisabled();
  // Enter in the field during the wait: nothing goes to the server.
  await field.press('Enter');
  await page.waitForTimeout(300);
  expect(sent).toHaveLength(3);
  // Over: it says so, and the right password opens the window.
  await expect(enter).toBeEnabled({ timeout: 10_000 });
  await expect(prompt.getByRole('alert')).toHaveText(hu('admin.prompt.waited'));
  await field.fill(ADMIN_PASSWORD);
  await enter.click();
  await expect(prompt).toHaveCount(0);
  expect(sent).toHaveLength(4);
});

test("the printed invite is in the invited person's language", async ({ page, site }, testInfo) => {
  test.setTimeout(120_000);
  await administrator(site, page);
  await page.goto('/admin/accounts/new');
  await page.locator('#account-name').fill('Szabó Mária');
  await page.locator('[data-field="lang"] label', { hasText: 'English' }).click();
  await action(page, 'save').click();
  const sheet = page.locator('[data-share]');
  await expect(sheet).toBeVisible();
  // On the screen: the administrator's language.
  await expect(sheet).toContainText(hu('admin.invite.for', { name: 'Szabó Mária' }));
  await page.emulateMedia({ media: 'print' });
  const paper = await sheet.innerText();
  await screenshot(page, testInfo, 'review-admin-share-print');
  await page.emulateMedia({ media: 'screen' });
  const en = (key: Parameters<typeof hu>[0], values: Record<string, string> = {}) =>
    text('en', key, values);
  expect(paper).toContain(en('admin.share.print.title'));
  expect(paper).toContain(en('admin.invite.for', { name: 'Szabó Mária' }));
  expect(paper).toContain(en('admin.share.link'));
  expect(paper).toContain(en('admin.share.print.howto'));
  expect(paper).not.toContain(hu('admin.invite.for', { name: 'Szabó Mária' }));
  expect(paper).not.toContain(hu('admin.share.link'));
});
