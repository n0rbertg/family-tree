// Editing one person, undo and drafts, in a real browser against
// the real server (testdata/fixtures, invented people), in both windows.
//
//   - an editor changes a name and a death date, sees them on the person
//     page and in the tree, and takes the change back with "Visszavonás";
//   - a reload in the middle of typing, and the browser's Back, find the
//     text again; Mégse asks before it drops it;
//   - somebody else saves the same person meanwhile (a second browser): the
//     form says so and what changed, keeps what was typed, and the next
//     Mentés goes through with both changes;
//   - an administrator deletes a person (the confirmation names them) and
//     brings them back with "Visszavonás"; an editor gets no such button for
//     somebody they did not add;
//   - a viewer sees no editing controls at all;
//   - the form measured (support/measure.ts) in Hungarian at A and in
//     English at A+.
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts): a test fails on any it does not expect.
import type { Locator, Page, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, screenshot, test, type Problems } from './support/app';
import { auditScreen } from './support/measure';
import { pattern, text } from './support/texts';
import { pressUndo } from './support/undo';
import { card, ready, signIn } from './support/walk';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

/** Kovács János, 1939–†2010: the home person's father, on the tree's first screen. */
const FATHER = 'I6';
/** Kovács Zalán, 2023: a grandchild with nobody below him. */
const YOUNGEST = 'I41';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);
const hu = sayIn('hu');

const form = (page: Page) => page.locator('form.edit');
/** A box of the form by its label, inside the part named by data-field (the two dates share "Év"). */
const box = (page: Page, field: string, label: string) =>
  form(page).locator(`[data-field="${field}"]`).getByLabel(label, { exact: true });
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const savedBar = (page: Page) => page.locator('.saved');
const editLink = (page: Page, say: Say = hu) =>
  page.getByRole('link', { name: say('action.edit'), exact: true });

/** A refusal the test causes on purpose: the browser notes its status in the console. */
function expectRefusal(problems: Problems, status: number, path: string): void {
  const escaped = path.replace(/\//g, '\\/');
  problems.allow(new RegExp(`^${status} POST https:\\/\\/[^/]+${escaped}$`));
  problems.allow(new RegExp(`status of ${status} \\([^)]*\\) \\[https:\\/\\/[^/]+${escaped}\\]$`));
}

/** Opens the form the way the family does: Szerkesztés on the person page. */
async function openForm(page: Page, id: string, say: Say = hu): Promise<void> {
  await page.goto(`/person/${id}`);
  await editLink(page, say).first().click();
  await expect(page).toHaveURL(new RegExp(`/person/${id}/edit$`));
  await expect(form(page)).toHaveAttribute('data-stage', 'ready');
}

/** The draft of this browser has been written (it is written as the typing goes). */
async function draftKept(page: Page, id: string): Promise<void> {
  await expect
    .poll(() =>
      page.evaluate(
        (person) => Object.keys(localStorage).some((key) => key.endsWith(`.edit.${person}`)),
        id,
      ),
    )
    .toBe(true);
}

function save(testInfo: TestInfo, name: string, data: unknown): void {
  const folder = join(OUT, 'measurements');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, `${name}.${testInfo.project.name}.json`),
    `${JSON.stringify(data, null, 2)}\n`,
  );
}

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the
  // browser: no fault (as in the view-only specs).
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test('an editor changes a name and a death date, sees them, and takes them back', async ({
  page,
  site,
}, testInfo) => {
  const { member } = await signIn(site, page);
  await openForm(page, FATHER);
  await expect(page.getByRole('heading', { level: 1, name: hu('edit.title') })).toBeVisible();
  await expect(form(page)).toContainText(hu('edit.of', { name: 'Kovács János' }));
  // He was not added by this editor: no delete button.
  await expect(button(page, hu('delete.button'))).toHaveCount(0);

  // The name in the order of the language, with how it will be shown.
  const given = box(page, 'given', hu('edit.given'));
  await expect(given).toHaveValue('János');
  await given.fill('Jenő');
  await expect(form(page).locator('.preview-name')).toHaveText('Kovács Jenő');
  // He is deceased: the boxes of the death are open, with the year of the tree.
  const deathYear = box(page, 'death', hu('edit.year'));
  await expect(deathYear).toHaveValue('2010');
  await deathYear.fill('2012');
  await expect(form(page).locator('[data-field="death"]')).toContainText(
    hu('edit.date.shown', { date: '†2012' }),
  );
  await screenshot(page, testInfo, 'edit-form-typed');
  await button(page, hu('edit.save')).click();

  // Back on the person page with the new name and date, and the saved bar.
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
  await expect(
    page.getByRole('heading', { level: 1, name: 'Kovács Jenő', exact: true }),
  ).toBeVisible();
  await expect(page.locator('[data-fact="died"]')).toContainText('2012');
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.edited'));
  // "Utolsó módosítás: Ön, ma 10:42" with its own Visszavonás.
  const line = page.locator('p.change');
  await expect(line).toContainText(
    hu('person.lastChange', { who: hu('person.lastChange.you'), when: 'ma' }),
  );
  await expect(line).toContainText(/ma \d{1,2}:\d\d/);
  await expect(button(line, hu('action.undo'))).toBeVisible();
  // The server has it.
  const saved = await member.client.ok<{ person: { given: string; death: { y?: number } } }>(
    'GET',
    `/api/people/${FATHER}`,
  );
  expect(saved.person.given).toBe('Jenő');
  expect(saved.person.death.y).toBe(2012);

  // In the tree too, and the bar stays until the next save.
  await page
    .getByRole('link', { name: hu('person.showTree') })
    .first()
    .click();
  await expect(card(page, FATHER).first()).toContainText('Jenő');
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.edited'));
  await ready(page);
  await screenshot(page, testInfo, 'edit-saved-tree');

  // Visszavonás: the old name is back; the bar says so and offers nothing more.
  await pressUndo(page, button(savedBar(page), hu('action.undo')));
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  await expect(button(savedBar(page), hu('action.undo'))).toHaveCount(0);
  await expect(card(page, FATHER).first()).toContainText('János');
  await expect(card(page, FATHER).first()).not.toContainText('Jenő');
  const undone = await member.client.ok<{ person: { given: string; death: { y?: number } } }>(
    'GET',
    `/api/people/${FATHER}`,
  );
  expect(undone.person.given).toBe('János');
  expect(undone.person.death.y).toBe(2010);
});

test('typed text survives a reload and the browser Back, and Mégse asks before dropping it', async ({
  page,
  site,
}) => {
  await signIn(site, page);
  await openForm(page, FATHER);
  const note = box(page, 'note', hu('edit.note'));
  await note.fill('Asztalos volt Kecskeméten, három testvére közül a legidősebb.');
  await draftKept(page, FATHER);

  // A reload in the middle of typing: everything is back, and the page says so.
  await page.reload();
  await expect(form(page)).toHaveAttribute('data-stage', 'ready');
  await expect(note).toHaveValue('Asztalos volt Kecskeméten, három testvére közül a legidősebb.');
  await expect(form(page).locator('[data-draft="restored"]')).toContainText(
    hu('edit.draft.restored'),
  );

  // The browser's Back leaves the form and keeps the text for next time.
  await box(page, 'given', hu('edit.given')).fill('Jenő');
  await draftKept(page, FATHER);
  await page.goto(`/person/${FATHER}`);
  await editLink(page).first().click();
  await expect(form(page)).toHaveAttribute('data-stage', 'ready');
  await page.goBack();
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
  await page.goForward();
  await expect(form(page)).toHaveAttribute('data-stage', 'ready');
  await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Jenő');
  await expect(note).toHaveValue('Asztalos volt Kecskeméten, három testvére közül a legidősebb.');

  // Mégse asks; "Nem, folytatom" keeps everything.
  await button(page, hu('edit.cancel')).click();
  await expect(page.getByText(hu('edit.discard.question'))).toBeVisible();
  await expect(page.getByText(hu('edit.discard.question'))).toBeFocused();
  await button(page, hu('edit.discard.no')).click();
  await expect(note).toHaveValue('Asztalos volt Kecskeméten, három testvére közül a legidősebb.');
  await expect(button(page, hu('edit.cancel'))).toBeFocused();
  // "Igen, elvetem" leaves and forgets it.
  await button(page, hu('edit.cancel')).click();
  await button(page, hu('edit.discard.yes')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
  await editLink(page).first().click();
  await expect(form(page)).toHaveAttribute('data-stage', 'ready');
  await expect(note).toHaveValue('');
  await expect(box(page, 'given', hu('edit.given'))).toHaveValue('János');
  await expect(form(page).locator('[data-draft]')).toHaveCount(0);
  // Unchanged, Mégse simply leaves.
  await button(page, hu('edit.cancel')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
});

test('a save after somebody else changed the person says so, keeps the text, and goes through', async ({
  page,
  site,
  problems,
}) => {
  const { admin, member } = await signIn(site, page);
  await openForm(page, FATHER);
  await box(page, 'given', hu('edit.given')).fill('Jenő');

  // Meanwhile a cousin, in another browser, writes his birthplace.
  const cousin = await site.member(admin, { name: 'Gyurkó Dezső', person: 'I26' });
  const other = await site.newDevice();
  await site.signIn(other.context(), cousin);
  await openForm(other, FATHER);
  await box(other, 'birthPlace', hu('edit.birthPlace')).fill('Szeged');
  await button(other, hu('edit.save')).click();
  await expect(other).toHaveURL(new RegExp(`/person/${FATHER}$`));
  await expect(savedBar(other)).toContainText(pattern('hu', 'saved.edited'));

  // The first save is refused (409): the words, what changed, the text kept.
  expectRefusal(problems, 409, `/api/people/${FATHER}`);
  await button(page, hu('edit.save')).click();
  const notice = form(page).locator('.stale');
  await expect(notice).toContainText(hu('edit.stale'));
  await expect(notice).toContainText(
    hu('edit.stale.parts.one', { parts: hu('edit.part.birthPlace') }),
  );
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}/edit$`));
  await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Jenő');
  // The other change is taken into the part this editor did not touch.
  await expect(box(page, 'birthPlace', hu('edit.birthPlace'))).toHaveValue('Szeged');

  // Pressed again, it goes through with both changes.
  await button(page, hu('edit.save')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
  await expect(
    page.getByRole('heading', { level: 1, name: 'Kovács Jenő', exact: true }),
  ).toBeVisible();
  const now = await member.client.ok<{ person: { given: string; birthPlace: string } }>(
    'GET',
    `/api/people/${FATHER}`,
  );
  expect(now.person).toMatchObject({ given: 'Jenő', birthPlace: 'Szeged' });
});

test('an administrator deletes a person and brings them back', async ({ page, site }, testInfo) => {
  const admin = await site.bootstrapAdmin('Kovács Géza');
  await site.signIn(page.context(), admin);
  await openForm(page, YOUNGEST);
  await button(page, hu('delete.button')).click();
  const question = page.getByText(hu('delete.question', { name: 'Kovács Zalán' }));
  await expect(question).toBeVisible();
  await expect(question).toBeFocused();
  await expect(form(page).locator('[data-confirm="delete"]')).toContainText(hu('delete.lead'));
  await ready(page);
  const audit = await auditScreen(page, 'delete-confirm', { walk: false });
  expect.soft(audit.problems, 'the confirmation of a deletion').toEqual([]);
  await screenshot(page, testInfo, 'edit-delete-confirm');

  // "Nem, megtartom" closes the question; asked again, "Igen, törlöm" deletes.
  await button(page, hu('delete.keep')).click();
  await expect(question).toHaveCount(0);
  await button(page, hu('delete.button')).click();
  await button(page, hu('delete.confirm')).click();
  await expect(page).toHaveURL(/\/$/);
  await expect(savedBar(page)).toContainText(hu('saved.deleted', { name: 'Kovács Zalán' }));
  expect((await admin.client.get(`/api/people/${YOUNGEST}`)).status).toBe(404);

  await pressUndo(page, button(savedBar(page), hu('action.undo')));
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  expect((await admin.client.get(`/api/people/${YOUNGEST}`)).status).toBe(200);
});

test('a viewer sees no editing controls', async ({ page, site }) => {
  const admin = await site.bootstrapAdmin();
  const viewer = await site.member(admin, {
    name: 'Kovács Ildikó',
    person: 'I27',
    role: 'viewer',
  });
  await site.signIn(page.context(), viewer);
  for (const path of [`/person/${FATHER}`, `/tree/${FATHER}`, '/']) {
    await page.goto(path);
    await ready(page);
    await expect(page.locator('main h1, .tree[data-focus]').first()).toBeVisible();
    await expect(editLink(page)).toHaveCount(0);
    await expect(page.locator('[data-action="edit"], button.undo, [data-read-only]')).toHaveCount(
      0,
    );
  }
  // The form's address says in words that this account cannot change anything.
  await page.goto(`/person/${FATHER}/edit`);
  await expect(page.locator('[data-refused="viewer"]')).toHaveText(hu('edit.viewer'));
  await expect(form(page)).toHaveCount(0);
});

// The server keeps a "/" in a name as a space (GEDCOM
// marks the surname with slashes). The forms say so while it is typed.
for (const lang of ['hu', 'en'] as const) {
  test(`a "/" typed in a name is told to be kept as a space (${lang})`, async ({
    page,
    site,
  }, testInfo) => {
    const { member } = await signIn(site, page, lang);
    const say = sayIn(lang);
    await openForm(page, FATHER, say);
    const names = form(page).locator('[data-field="name"] [data-hint="slash"]');
    const surname = box(page, 'surname', say('edit.surname'));
    const given = box(page, 'given', say('edit.given'));
    await expect(names).toHaveCount(0);
    await surname.fill('Kovács/Szabó');
    await expect(names).toHaveText(say('edit.name.slash'));
    await expect(surname).toHaveAttribute('aria-describedby', /-name-slash\b/);
    await expect(form(page).locator('.preview-name')).toHaveText(
      lang === 'hu' ? 'Kovács Szabó János' : 'János Kovács Szabó',
    );
    await surname.fill('Kovács');
    await expect(names).toHaveCount(0);
    await given.fill('János/Jenő');
    await expect(names).toHaveText(say('edit.name.slash'));
    await given.fill('János');
    await expect(names).toHaveCount(0);
    // The married name has the same sentence under its own box.
    const married = form(page).locator('[data-field="marriedName"] input');
    await married.fill('Kovács/Jánosné');
    await expect(form(page).locator('[data-field="marriedName"] [data-hint="slash"]')).toHaveText(
      say('edit.name.slash'),
    );
    await married.fill('');
    await expect(form(page).locator('[data-hint="slash"]')).toHaveCount(0);
    // Saved, the "/" is a space, as the sentence said.
    await surname.fill('Kovács/Szabó');
    await expect(names).toBeVisible();
    await screenshot(page, testInfo, `edit-slash-${lang}`);
    await button(page, say('edit.save')).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    const saved = await member.client.ok<{ person: { surname: string } }>(
      'GET',
      `/api/people/${FATHER}`,
    );
    expect(saved.person.surname).toBe('Kovács Szabó');

    // The add form says it too.
    await page.goto(`/person/${FATHER}/add/spouse`);
    const add = page.locator('form.add');
    await add
      .locator('[data-field="given"]')
      .getByLabel(say('edit.given'), { exact: true })
      .fill('Ilona/Ica');
    await expect(add.locator('[data-field="name"] [data-hint="slash"]')).toHaveText(
      say('edit.name.slash'),
    );
  });
}

for (const [lang, size] of [
  ['hu', 'normal'],
  ['en', 'large'],
] as const satisfies readonly (readonly [Lang, TextSize])[]) {
  test(`the form keeps the comfort numbers (${lang}, ${size})`, async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    await signIn(site, page, lang, size);
    const say = sayIn(lang);
    await openForm(page, FATHER, say);
    await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
    // Mentés pressed with an impossible date: the messages are on the screen too.
    await box(page, 'birth', say('edit.year')).fill('19x9');
    await button(page, say('edit.save')).click();
    await expect(form(page).locator('[data-field="birth"] .field-error')).toContainText(
      say('edit.error.badYear'),
    );
    await expect(box(page, 'birth', say('edit.year'))).toBeFocused();
    await ready(page);
    await screenshot(page, testInfo, `edit-form-${lang}-${size}`);
    const audit = await auditScreen(page, `edit ${lang} ${size}`, { maxStops: 80 });
    save(testInfo, `edit-form-${lang}-${size}`, {
      window: page.viewportSize(),
      smallestTextPx: audit.inspection.smallestTextPx,
      smallestTarget: audit.inspection.smallestTarget,
      lowestContrast: audit.page.lowestContrast,
      smallestGap: audit.page.smallestGap,
      tabStops: audit.walk.stops,
      problems: audit.problems,
    });
    expect(audit.problems, `the form (${lang}, ${size})`).toEqual([]);
    expect(audit.walk.stops).toBeGreaterThan(10);
  });
}
