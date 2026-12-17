// "A change is never made twice", the harder cases (1 … 5 below). Against
// the real server behind the nginx
// stand-in, on the small sample tree; what the server holds is read back
// through the API.
//
//   (1)  a kept press whose body is not one the form sends (an older
//         version of the app, a record changed by hand) is dropped: the
//         form opens free instead of crashing;
//   (2)  a kept press without its draft still shows what it sends, locked,
//         and "Próbálja újra" sends it; "Elvetem, és újrakezdem" is not
//         offered while it is open;
//   (3)  "Próbálja újra" after a reload sends the kept body as it was, even
//         when the form would build another one from the tree now (a spouse
//         who joined a single parent's family): one spouse, the "Mentve"
//         bar, no "sent before" message;
//   (4)  the edit form after a save that was made but whose answer was
//         lost: a value the server tidied (a trailing blank) is not taken
//         for somebody else's change; dropping restored text frees the form;
//   (5)  Enter held down on "Mégis felveszem" adds nobody.
import type { Page, Route } from '@playwright/test';
import { expect, test, type Member, type Problems } from './support/app';
import { hu } from './support/texts';
import { HOME, signIn } from './support/walk';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

const addForm = (page: Page) => page.locator('form.add');
const editForm = (page: Page) => page.locator('form.edit');
const saveButton = (page: Page) => page.locator('[data-action="save"]');
const savedBar = (page: Page) => page.locator('.saved');
const given = (page: Page) => addForm(page).locator('[data-field="given"] input');
const twin = (page: Page) => addForm(page).locator('[data-twin]');

interface Tree {
  persons: { id: string; names: { given?: string; surname?: string }[] }[];
  families: { id: string; partners: (string | null)[]; children: string[] }[];
}

async function called(member: Member, name: string): Promise<string[]> {
  const tree = await member.client.ok<Tree>('GET', '/api/tree');
  return tree.persons.filter((p) => p.names[0]?.given === name).map((p) => p.id);
}

/** The requests the test cuts on purpose: the browser notes them in the console. */
function expectFailure(problems: Problems): void {
  problems.allow(/^net::ERR_FAILED POST https:\/\/[^/]+\/api\/people\/I\d+(\/relatives)?$/);
  problems.allow(/Failed to load resource: net::ERR_FAILED/);
}

/** Every body the page sends to change somebody. */
function watchSending(page: Page): Record<string, unknown>[] {
  const bodies: Record<string, unknown>[] = [];
  page.on('request', (request) => {
    if (request.method() === 'POST' && /\/api\/people\//.test(new URL(request.url()).pathname)) {
      bodies.push(request.postDataJSON() as Record<string, unknown>);
    }
  });
  return bodies;
}

/** The first POST matching `path` reaches the server or not; its answer never comes back. */
async function loseFirstAnswer(
  page: Page,
  member: Member,
  path: RegExp,
  reach: 'reaches' | 'never',
): Promise<{ statuses: number[] }> {
  const seen = { statuses: [] as number[] };
  let first = true;
  await page.route(
    (url) => path.test(url.pathname),
    async (route: Route) => {
      if (route.request().method() !== 'POST' || !first) return route.fallback();
      first = false;
      if (reach === 'reaches') {
        const where = new URL(route.request().url()).pathname;
        seen.statuses.push(
          (await member.client.post(where, route.request().postDataJSON())).status,
        );
      }
      return route.abort('failed');
    },
  );
  return seen;
}

const draftKeys = (page: Page) =>
  page.evaluate(() => Object.keys(localStorage).filter((key) => key.startsWith('ft.draft.')));

// --- (1) -----------------------------------------------------------------------------------

for (const body of [
  'x',
  'null',
  '"str"',
  '[1]',
  '{"relation":"child"}',
  '{"relation":"child","new":{}}',
]) {
  test(`a kept press whose body is ${body} is dropped, and the form opens free`, async ({
    page,
    site,
  }) => {
    const errors: string[] = [];
    page.on('pageerror', (error) => errors.push(error.message));
    const { member } = await signIn(site, page);
    await page.goto(`/person/${HOME}`);
    await expect(page.locator('main')).toBeVisible();
    await page.evaluate(
      ([account, kept]) => {
        const tab = sessionStorage.getItem('ft.tab');
        localStorage.setItem(
          `ft.draft.${account}.${tab}.sent-add-child.I28`,
          JSON.stringify({
            sent: { rev: 1, request: 'abcdef', body: kept, kind: 'added', name: 'X' },
            saved: Date.now(),
          }),
        );
      },
      [member.me.account.id, body] as const,
    );
    await page.goto(`/person/${HOME}/add/child`);
    await expect(addForm(page)).toHaveAttribute('data-add', 'child');
    await expect(given(page)).toBeEnabled();
    await expect(given(page)).toHaveValue('');
    await expect(saveButton(page)).toHaveText(hu('edit.save'));
    await expect(addForm(page).locator('[data-locked]')).toHaveCount(0);
    expect(await draftKeys(page)).toEqual([]);
    // And so after a reload too.
    await page.reload();
    await expect(given(page)).toBeEnabled();
    expect(errors).toEqual([]);
  });
}

// --- (2) -----------------------------------------------------------------------------------

test('a kept press without its draft shows what it sends, and "Próbálja újra" sends it once', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(page, member, /^\/api\/people\/I28\/relatives$/, 'never');
  await page.goto(`/person/${HOME}/add/child`);
  await given(page).fill('Bendegúz');
  await addForm(page).locator('[data-field="birth"] input').first().fill('2001');
  await saveButton(page).click();
  await expect(addForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
  expect(lost.statuses).toEqual([]);

  // The draft is gone (a write that failed, another tab that dropped it); the press is kept.
  await page.evaluate(() => {
    for (const key of Object.keys(localStorage)) {
      if (key.endsWith('.add-child.I28')) localStorage.removeItem(key);
    }
  });
  await page.reload();
  await expect(given(page)).toHaveValue('Bendegúz');
  await expect(addForm(page).locator('[data-field="birth"] input').first()).toHaveValue('2001');
  await expect(given(page)).toBeDisabled();
  await expect(saveButton(page)).toHaveText(hu('common.retry'));
  await expect(addForm(page).locator('[data-failure="pending"]')).toHaveText(hu('change.pending'));
  await expect(addForm(page).locator('[data-draft="restored"]')).toHaveCount(0);
  await expect(
    addForm(page).getByRole('button', { name: hu('add.draft.drop'), exact: true }),
  ).toHaveCount(0);

  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Bendegúz' }));
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual(sent[0]);
  expect(await called(member, 'Bendegúz')).toHaveLength(1);
  expect(await draftKeys(page)).toEqual([]);
});

// --- (3) -----------------------------------------------------------------------------------

test('a spouse who joined a single parent: after a reload the kept body goes as it was, once', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems);
  const { member } = await signIn(site, page);
  const tree = await member.client.ok<Tree>('GET', '/api/tree');
  const family = tree.families.find(
    (f) => f.partners.filter((p) => p !== null).length === 1 && f.children.length > 0,
  );
  expect(family, 'the small tree has a single parent with children').toBeDefined();
  if (family === undefined) return;
  const parent = family.partners.find((p) => p !== null) ?? '';
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(
    page,
    member,
    new RegExp(`^/api/people/${parent}/relatives$`),
    'reaches',
  );
  await page.goto(`/person/${parent}/add/spouse`);
  await addForm(page).locator('[data-field="surname"] input').fill('Próba');
  await given(page).fill('Ödön');
  await addForm(page).locator(`[data-field="joins"] input[value="${family.id}"]`).check();
  await saveButton(page).click();
  await expect(addForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
  expect(lost.statuses).toEqual([200]);
  expect(await called(member, 'Ödön')).toHaveLength(1);

  await page.reload();
  await expect(given(page)).toHaveValue('Ödön');
  await expect(given(page)).toBeDisabled();
  await expect(saveButton(page)).toHaveText(hu('common.retry'));
  // He is in the tree the page loaded: the form asks first.
  await expect(twin(page)).toBeVisible();
  await twin(page).locator('[data-action="twin-add"]').click();
  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Próba Ödön' }));
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual(sent[0]);
  expect(sent[0]).toMatchObject({ family: family.id });
  expect(await called(member, 'Ödön')).toHaveLength(1);
});

// --- (4) -----------------------------------------------------------------------------------

test('edit: a save made but not answered, with a blank the server trimmed, is not "somebody else"', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems);
  const { member } = await signIn(site, page);
  const lost = await loseFirstAnswer(page, member, /^\/api\/people\/I28$/, 'reaches');
  await page.goto(`/person/${HOME}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  const box = editForm(page).locator('[data-field="given"] input');
  await box.fill('Zoltánka ');
  await saveButton(page).click();
  await expect(editForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
  expect(lost.statuses).toEqual([200]);

  await page.reload();
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  await expect(box).toHaveValue('Zoltánka');
  await expect(box).toBeEnabled();
  await expect(editForm(page).locator('.notice')).toHaveCount(0);
  await expect(editForm(page).locator('[data-locked]')).toHaveCount(0);
  await expect(saveButton(page)).toHaveText(hu('edit.save'));
  expect(await draftKeys(page)).toEqual([]);
});

test('edit: dropping the restored text after a lost answer frees the form and sends nothing', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  await loseFirstAnswer(page, member, /^\/api\/people\/I28$/, 'never');
  await page.goto(`/person/${HOME}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  const box = editForm(page).locator('[data-field="given"] input');
  const before = await box.inputValue();
  await box.fill('Zoltánka');
  await saveButton(page).click();
  await expect(editForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));

  await page.reload();
  await expect(editForm(page).locator('[data-draft="restored"]')).toBeVisible();
  await editForm(page)
    .getByRole('button', { name: hu('edit.draft.drop'), exact: true })
    .click();
  await expect(box).toHaveValue(before);
  await expect(box).toBeEnabled();
  await expect(editForm(page).locator('[data-locked]')).toHaveCount(0);
  await expect(saveButton(page)).toHaveText(hu('edit.save'));
  expect(await draftKeys(page)).toEqual([]);
  expect(sent).toHaveLength(1);
});

// --- (5) -----------------------------------------------------------------------------------

test('Enter held down on "Mégis felveszem" adds nobody', async ({ page, site }) => {
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  expect(await called(member, 'Máté')).toHaveLength(1);
  await page.goto(`/person/${HOME}/add/child`);
  await given(page).fill('Máté');
  await expect(twin(page)).toBeVisible();
  await twin(page).locator('[data-action="twin-add"]').focus();
  await page.keyboard.down('Enter');
  for (let i = 0; i < 12; i++) {
    await page.waitForTimeout(40);
    await page.keyboard.down('Enter');
  }
  await page.keyboard.up('Enter');
  await expect(twin(page)).toHaveCount(0);
  await expect(saveButton(page)).toBeFocused();
  await page.waitForTimeout(1000);
  expect(sent).toHaveLength(0);
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}/add/child$`));
  expect(await called(member, 'Máté')).toHaveLength(1);
  // A fresh press of Enter on Mentés sends it, once.
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  expect(sent).toHaveLength(1);
  expect(await called(member, 'Máté')).toHaveLength(2);
});
