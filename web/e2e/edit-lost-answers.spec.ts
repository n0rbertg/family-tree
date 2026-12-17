// A change is never made twice after a
// lost answer, also across a reload, a new sign-in or a restart of the
// server. Against the real server behind the nginx stand-in, on the small
// sample tree; what the server holds is read back through the API, never
// from the page.
//
//   (a) the answer is lost after the server made the change, the page is
//       loaded again: the form comes back locked with "Próbálja újra", which
//       sends the same request again; one new child;
//   (b) the same with the session ended in between (the retry meets 401)
//       and a new invite link for the same account;
//   (c) the same with the server restarted in between (the request ids are
//       in its journal), and with the request id unknown to the server (as
//       after the server forgot it): then the form says that the person
//       already has a child of that name and asks; "Nem veszem fel még
//       egyszer" shows that child and drops the text;
//   (d) the answer is lost before the server saw the change: after a reload
//       the same press makes it, once;
//   (e) a real second child of the same name can still be added, after
//       "Mégis felveszem: ő egy másik személy";
//   (f) the comfort numbers for the new words and buttons at A and A+, in
//       Hungarian and English.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, Request, Route, TestInfo } from '@playwright/test';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, screenshot, test, type Member, type Problems } from './support/app';
import { auditScreen } from './support/measure';
import { ORIGIN } from './support/settings';
import { hu, text } from './support/texts';
import { HOME, ready, signIn } from './support/walk';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

const RELATIVES = /\/api\/people\/I28\/relatives/;
const addForm = (page: Page) => page.locator('form.add');
const saveButton = (page: Page) => page.locator('[data-action="save"]');
const savedBar = (page: Page) => page.locator('.saved');
const given = (page: Page) => addForm(page).locator('[data-field="given"] input');
const twin = (page: Page) => addForm(page).locator('[data-twin]');
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const joinButton = (page: Page) => page.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ });
/** The words of the page without the marks that keep an inserted name apart (U+2066–2069). */
const plain = (words: string) => words.replace(/[⁦-⁩]/g, '').replace(/\s+/g, ' ');

interface Tree {
  persons: { id: string; names: { given?: string; surname?: string }[]; famc: string[] }[];
  families: { id: string; partners: (string | null)[]; children: string[] }[];
}

/** The children of the home person called `name` (given name), as the server has them. */
async function childrenCalled(member: Member, name: string): Promise<string[]> {
  const tree = await member.client.ok<Tree>('GET', '/api/tree');
  const ofHome = new Set(
    tree.families
      .filter((family) => family.partners.includes(HOME))
      .flatMap((family) => family.children),
  );
  return tree.persons
    .filter((p) => ofHome.has(p.id) && p.names[0]?.given === name)
    .map((p) => p.id);
}

/** A request the test refuses or cuts on purpose: the browser notes it in the console. */
function expectFailure(problems: Problems, path: RegExp): void {
  const where = path.source;
  problems.allow(new RegExp(`^net::ERR_FAILED POST https:\\/\\/[^/]+${where}$`));
  problems.allow(/Failed to load resource: net::ERR_FAILED/);
  for (const status of [401, 502]) {
    problems.allow(new RegExp(`^${status} (POST|GET) https:\\/\\/[^/]+${where}$`));
    problems.allow(new RegExp(`status of ${status} \\([^)]*\\) \\[https:\\/\\/[^/]+${where}\\]$`));
  }
}

/** Every body the page sends to add a relative of the home person. */
function watchSending(page: Page): { rev: number; request: string }[] {
  const bodies: { rev: number; request: string }[] = [];
  page.on('request', (request: Request) => {
    if (request.method() === 'POST' && RELATIVES.test(new URL(request.url()).pathname)) {
      bodies.push(request.postDataJSON() as { rev: number; request: string });
    }
  });
  return bodies;
}

/**
 * The first POST to add a relative reaches the server or not (`reach`), sent
 * by the member's own session as the browser would have sent it (with
 * another request id: `id`), and its answer never comes back to the page.
 * Later POSTs go through as they are.
 */
async function loseFirstAnswer(
  page: Page,
  member: Member,
  reach: 'reaches' | 'never' | 'other-id',
): Promise<{ statuses: number[] }> {
  const seen = { statuses: [] as number[] };
  let first = true;
  await page.route('**/api/people/*/relatives', async (route: Route) => {
    if (route.request().method() !== 'POST' || !first) return route.fallback();
    first = false;
    if (reach !== 'never') {
      const path = new URL(route.request().url()).pathname;
      const body = route.request().postDataJSON() as Record<string, unknown>;
      const sent = reach === 'other-id' ? { ...body, request: 'not-the-pages-id' } : body;
      seen.statuses.push((await member.client.post(path, sent)).status);
    }
    return route.abort('failed');
  });
  return seen;
}

/** Opens "Gyermek hozzáadása" for the home person, types Bendegúz and presses Mentés: no answer. */
async function pressWithoutAnswer(page: Page): Promise<void> {
  await page.goto(`/person/${HOME}/add/child`);
  await expect(addForm(page)).toHaveAttribute('data-add', 'child');
  await given(page).fill('Bendegúz');
  await saveButton(page).click();
  await expect(addForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
  await expect(addForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
}

/** The form as it comes back: what was sent, locked, "Próbálja újra" with the words of a lost answer. */
async function expectComesBackLocked(page: Page): Promise<void> {
  await expect(addForm(page)).toHaveAttribute('data-add', 'child');
  // The form shows what the press sends; "Elvetem, és újrakezdem" is not
  // offered while it is open (Mégse drops both).
  await expect(given(page)).toHaveValue('Bendegúz');
  await expect(addForm(page).locator('[data-draft="restored"]')).toHaveCount(0);
  await expect(given(page)).toBeDisabled();
  await expect(saveButton(page)).toHaveText(hu('common.retry'));
  await expect(addForm(page).locator('[data-failure="pending"]')).toHaveText(hu('change.pending'));
  await expect(addForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
}

/** "Kovács Zoltán gyermekei között már szerepel Kovács Bendegúz." and the second sentence. */
async function expectTwinAsked(page: Page, second: MessageKey): Promise<void> {
  await expect(twin(page)).toBeVisible();
  await expect
    .poll(async () => plain(await twin(page).innerText()))
    .toContain(
      `${hu('add.twin.child', { name: 'Kovács Zoltán', existing: 'Kovács Bendegúz' })} ${hu(second)}`,
    );
}

// --- (a) a reload --------------------------------------------------------------------------

test('(a) an answer lost after the change was made, a reload, the same press: one child', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, RELATIVES);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(page, member, 'reaches');
  await pressWithoutAnswer(page);
  expect(lost.statuses).toEqual([200]);
  expect(await childrenCalled(member, 'Bendegúz')).toHaveLength(1);

  await page.reload();
  await expectComesBackLocked(page);
  // The tree the page loaded shows him: the form says so, and the press
  // does not go until the family has said which he is.
  await expectTwinAsked(page, 'add.twin.maybe');
  await saveButton(page).click();
  await expect(page.locator('[data-twin] .question')).toBeFocused();
  expect(sent).toHaveLength(1);
  await button(twin(page), hu('add.twin.add')).click();
  await expect(twin(page)).toHaveCount(0);
  await expect(saveButton(page)).toBeFocused();

  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Bendegúz' }));
  // The same request again, answered from the first sending.
  expect(sent).toHaveLength(2);
  expect(sent[1]?.request).toBe(sent[0]?.request);
  expect(sent[1]?.rev).toBe(sent[0]?.rev);
  expect(await childrenCalled(member, 'Bendegúz')).toHaveLength(1);
  // Nothing is kept any more: the form opens empty.
  await page.goto(`/person/${HOME}/add/child`);
  await expect(given(page)).toBeEnabled();
  await expect(given(page)).toHaveValue('');
  await expect(saveButton(page)).toHaveText(hu('edit.save'));
});

// --- (b) the session ended, a new invite ------------------------------------------------

test('(b) the session ends before the same press, a new invite brings the locked form back: one child', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, RELATIVES);
  problems.allow(/\b401\b.*\/api\//);
  problems.allow(/status of 401/);
  const { admin, member } = await signIn(site, page);
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(page, member, 'reaches');
  await pressWithoutAnswer(page);
  expect(lost.statuses).toEqual([200]);

  // The device is signed out elsewhere; "Próbálja újra" meets the ended session.
  await member.client.ok('POST', '/api/signout');
  await saveButton(page).click();
  await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
  expect(sent).toHaveLength(2);
  expect(sent[1]?.request).toBe(sent[0]?.request);

  const invite = await site.newInvite(admin, member.account.id);
  await page.goto(invite.link);
  await joinButton(page).click();
  await expect(page).toHaveURL(`${ORIGIN}/person/${HOME}/add/child`);
  await expectComesBackLocked(page);
  await expectTwinAsked(page, 'add.twin.maybe');
  await button(twin(page), hu('add.twin.add')).click();
  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  expect(sent).toHaveLength(3);
  expect(sent[2]?.request).toBe(sent[0]?.request);
  expect(await childrenCalled(admin, 'Bendegúz')).toHaveLength(1);
});

// --- (c) a restart of the server, and an id the server does not know -----------------------

test('(c) the server restarts in between: it still knows the request, one child', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, RELATIVES);
  // While the server is away the stand-in answers 502, as nginx does.
  problems.allow(/^502 (GET|POST) /);
  problems.allow(/status of 502/);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(page, member, 'reaches');
  await pressWithoutAnswer(page);
  expect(lost.statuses).toEqual([200]);

  await site.restart();
  await page.reload();
  await expectComesBackLocked(page);
  await button(twin(page), hu('add.twin.add')).click();
  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  expect(sent).toHaveLength(2);
  expect(sent[1]?.request).toBe(sent[0]?.request);
  expect(await childrenCalled(member, 'Bendegúz')).toHaveLength(1);
});

test('(c) an id the server does not know: the form asks first, and "Nem veszem fel még egyszer" adds nobody', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, RELATIVES);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  // The change was made under another id: sent again, the page's id would add him once more.
  const lost = await loseFirstAnswer(page, member, 'other-id');
  await pressWithoutAnswer(page);
  expect(lost.statuses).toEqual([200]);
  const [made] = await childrenCalled(member, 'Bendegúz');
  expect(made).toBeDefined();

  await page.reload();
  await expectComesBackLocked(page);
  await expectTwinAsked(page, 'add.twin.maybe');
  await saveButton(page).click();
  await expect(page.locator('[data-twin] .question')).toBeFocused();
  await button(twin(page), hu('add.twin.keep')).click();
  // The tree shows the child who is there; nothing more was sent.
  await expect(page).toHaveURL(`${ORIGIN}/tree/${made}`);
  expect(sent).toHaveLength(1);
  expect(await childrenCalled(member, 'Bendegúz')).toEqual([made]);
  // The text and the press are gone: the form opens empty and free.
  await page.goto(`/person/${HOME}/add/child`);
  await expect(given(page)).toBeEnabled();
  await expect(given(page)).toHaveValue('');
  await expect(addForm(page).locator('[data-locked]')).toHaveCount(0);
  const kept = await page.evaluate(() =>
    Object.keys(window.localStorage).filter((key) => key.startsWith('ft.draft.')),
  );
  expect(kept).toEqual([]);
});

// --- (d) the change never reached the server -----------------------------------------------

test('(d) an answer lost before the server saw the change, a reload, the same press: one child', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, RELATIVES);
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  const lost = await loseFirstAnswer(page, member, 'never');
  await pressWithoutAnswer(page);
  expect(lost.statuses).toEqual([]);
  expect(await childrenCalled(member, 'Bendegúz')).toEqual([]);

  await page.reload();
  await expectComesBackLocked(page);
  // Nobody of that name yet: nothing to ask.
  await expect(twin(page)).toHaveCount(0);
  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Bendegúz' }));
  expect(sent).toHaveLength(2);
  expect(sent[1]?.request).toBe(sent[0]?.request);
  expect(await childrenCalled(member, 'Bendegúz')).toHaveLength(1);
});

// --- linking somebody who is in the tree ---------------------------------------------------

test('linking an existing person: after a reload the form still links them, and once', async ({
  page,
  site,
  problems,
}) => {
  /** Kovács Dóra, 1990, no partner; Szűcs Áron, 1997, nobody's partner. */
  const [DORA, ARON] = ['I30', 'I39'];
  expectFailure(problems, /\/api\/people\/I30\/relatives/);
  const { member } = await signIn(site, page);
  const spouses = async () =>
    (
      await member.client.ok<{ relatives: { spouses: { id: string }[] } }>(
        'GET',
        `/api/people/${DORA}`,
      )
    ).relatives.spouses.map((spouse) => spouse.id);
  const lost = await loseFirstAnswer(page, member, 'reaches');
  await page.goto(`/person/${DORA}/add/spouse`);
  await addForm(page).locator('[data-field="surname"] input').fill('Szűcs');
  await given(page).fill('Áron');
  await button(addForm(page).locator(`[data-suggestion="${ARON}"]`), hu('add.dup.yes')).click();
  await expect(addForm(page)).toHaveAttribute('data-linking', ARON);
  await saveButton(page).click();
  await expect(addForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
  expect(lost.statuses).toEqual([200]);
  expect(await spouses()).toEqual([ARON]);

  await page.reload();
  // The same press as before: linking Áron, locked, nothing to ask.
  await expect(addForm(page)).toHaveAttribute('data-linking', ARON);
  await expect(addForm(page).locator(`[data-link="${ARON}"]`)).toBeVisible();
  await expect(saveButton(page)).toHaveText(hu('common.retry'));
  await expect(twin(page)).toHaveCount(0);
  await saveButton(page).click();
  await expect(page).toHaveURL(new RegExp(`/tree/${ARON}$`));
  expect(await spouses()).toEqual([ARON]);
});

// --- (e) a real second child of the same name ----------------------------------------------

test('(e) a second child of the same name can be added after "Mégis felveszem"', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  const sent = watchSending(page);
  expect(await childrenCalled(member, 'Máté')).toHaveLength(1);
  await page.goto(`/person/${HOME}/add/child`);
  await given(page).fill('máte');
  await expect
    .poll(async () => plain(await twin(page).innerText()))
    .toContain(
      `${hu('add.twin.child', { name: 'Kovács Zoltán', existing: 'Kovács Máté' })} ${hu('add.twin.same')}`,
    );
  await saveButton(page).click();
  await expect(page.locator('[data-twin] .question')).toBeFocused();
  expect(sent).toHaveLength(0);
  await button(twin(page), hu('add.twin.add')).click();
  await given(page).fill('Máté');
  await expect(twin(page)).toHaveCount(0);
  await saveButton(page).click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  expect(sent).toHaveLength(1);
  expect(await childrenCalled(member, 'Máté')).toHaveLength(2);
});

// --- (f) the comfort numbers ------------------------------------------------------------

function save(testInfo: TestInfo, name: string, data: unknown): void {
  const folder = join(OUT, 'measurements');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, `${name}.${testInfo.project.name}.json`),
    `${JSON.stringify(data, null, 2)}\n`,
  );
}

for (const [lang, size] of [
  ['hu', 'normal'],
  ['hu', 'large'],
  ['en', 'normal'],
  ['en', 'large'],
] as const) {
  test(`(f) the question about a relative of the same name keeps the comfort numbers (${lang}, ${size})`, async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.setTimeout(240_000);
    expectFailure(problems, RELATIVES);
    const { member } = await signIn(site, page, lang as Lang, size);
    const say = (key: MessageKey) => text(lang, key);
    const results: Record<string, unknown> = {};
    const audit = async (name: string) => {
      await ready(page);
      await twin(page).scrollIntoViewIfNeeded();
      await screenshot(page, testInfo, `persist-${name}-${lang}-${size}`);
      const result = await auditScreen(page, `${name} ${lang} ${size}`, { maxStops: 80 });
      results[name] = {
        smallestTextPx: result.inspection.smallestTextPx,
        smallestTarget: result.inspection.smallestTarget,
        lowestContrast: result.page.lowestContrast,
        smallestGap: result.page.smallestGap,
        tabStops: result.walk.stops,
        problems: result.problems,
      };
      expect.soft(result.problems, `${name} (${lang}, ${size})`).toEqual([]);
    };

    // Typing the name of a child who is there already.
    await page.goto(`/person/${HOME}/add/child`);
    await given(page).fill('Máté');
    await expect(button(twin(page), say('add.twin.keep'))).toBeVisible();
    await expect(button(twin(page), say('add.twin.add'))).toBeVisible();
    await audit('twin');

    // After a reload with a press whose answer was lost: locked, and asked.
    const lost = await loseFirstAnswer(page, member, 'other-id');
    await given(page).fill('Bendegúz');
    await saveButton(page).click();
    await expect(addForm(page).locator('[data-locked]')).toHaveText(say('change.locked'));
    expect(lost.statuses).toEqual([200]);
    await page.reload();
    await expect(given(page)).toBeDisabled();
    await expect(twin(page)).toContainText(say('add.twin.maybe'));
    await audit('twin-after-reload');

    save(testInfo, `persist-${lang}-${size}`, { window: page.viewportSize(), ...results });
  });
}
