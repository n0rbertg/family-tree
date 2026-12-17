// Editing, the harder paths: lost answers, refused undos, leaving a form,
// short windows; against the real server behind the nginx stand-in
// (support/app.ts), on the small sample tree.
//
//   - a change whose answer is lost after the server made it (the connection
//     drops, nginx answers 502) is not made a second time when it is sent
//     again: adding a child, editing a person, removing a relationship;
//     the server's state is checked after every press;
//   - an undo the server refuses leaves the "Mentve" bar with the reason in
//     words; an undo from the "Utolsó módosítás" line says "Visszavonva." and
//     the keyboard focus goes to it, as after an undo on the bar;
//   - the bar names whose change it is, and Előző asks before it leaves a
//     form with typed text; Escape asks on a wide screen too;
//   - Mentés at once on the father's form does not add a bare surname;
//   - the other parent of a new child can be somebody of the tree who is not
//     a partner yet;
//   - a person deleted while their form is open: the form says so;
//   - a short window with an error showing: the box being typed in is never
//     hidden under the row of Mentés, also right after the press, with the
//     words of what is wrong in view;
//   - after a lost answer the form keeps what it sent until it is sent
//     again, so that a correction typed in between is never dropped without
//     a word; the add form at 640 x 400 with the "Már szerepel a
//     családfán" cards showing.
import type { Page, Route } from '@playwright/test';
import { expect, test, type Member, type Problems } from './support/app';
import { auditFields, walkWithKeyboardOpen } from './support/forms';
import { auditScreen, lookAtFocus } from './support/measure';
import { hu, pattern, text } from './support/texts';
import { pressUndo } from './support/undo';
import { HOME, ready, signIn } from './support/walk';

/** Kovács János, 1939–†2010: the home person's father. */
const FATHER = 'I6';
/** Kovács Ildikó, 1965: raised her daughter Dóra alone (one family, no partner). */
const ILDIKO = 'I27';
/** Kovács István, 1972. */
const ISTVAN = 'I29';
/** Kovács Dóra, 1990: no father recorded. */
const DORA = 'I30';
/** Kovács Máté, 2000: a son of the home person. */
const MATE = 'I37';
/** Szűcs Áron, 1997: nobody's partner. */
const ARON = 'I39';
/** Kovács Zalán, 2023. */
const ZALAN = 'I41';

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

interface PersonAnswer {
  rev: number;
  person: { given: string; birthPlace: string; note: string; famc: string[] };
  relatives: { children: { id: string }[] };
}

const isPhone = (name: string) => name === 'phone';
const editForm = (page: Page) => page.locator('form.edit');
const addForm = (page: Page) => page.locator('form.add');
const saveButton = (page: Page) => page.locator('[data-action="save"]');
const savedBar = (page: Page) => page.locator('.saved');
const button = (scope: Page | ReturnType<Page['locator']>, name: string) =>
  scope.getByRole('button', { name, exact: true });

/** Two frames and a little more: the form's own scrolling after a press is done. */
async function settled(page: Page): Promise<void> {
  await page.evaluate(
    () =>
      new Promise((done) =>
        requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(done, 50))),
      ),
  );
}

async function rev(member: Member): Promise<number> {
  return (await member.client.ok<{ rev: number }>('GET', '/api/tree')).rev;
}

async function person(member: Member, id: string): Promise<PersonAnswer> {
  return member.client.ok<PersonAnswer>('GET', `/api/people/${id}`);
}

/** A request the test refuses or cuts on purpose: the browser notes it in the console. */
function expectFailure(problems: Problems, path: RegExp): void {
  const where = path.source;
  problems.allow(new RegExp(`^net::ERR_FAILED POST https:\\/\\/[^/]+${where}$`));
  problems.allow(/Failed to load resource: net::ERR_FAILED/);
  for (const status of [403, 404, 409, 502]) {
    problems.allow(new RegExp(`^${status} (POST|GET) https:\\/\\/[^/]+${where}$`));
    problems.allow(new RegExp(`status of ${status} \\([^)]*\\) \\[https:\\/\\/[^/]+${where}\\]$`));
  }
}

/**
 * The first POST to `glob` reaches the server (sent by the member's own
 * session, as the browser would have sent it) but its answer never comes
 * back to the page: the connection is cut, or nginx answers 502. Later
 * POSTs go through as they are.
 */
async function loseFirstAnswer(
  page: Page,
  member: Member,
  glob: string,
  mode: 'abort' | 'html502',
): Promise<{ statuses: number[] }> {
  const seen = { statuses: [] as number[] };
  let first = true;
  await page.route(glob, async (route: Route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    if (!first) return route.fallback();
    first = false;
    const path = new URL(route.request().url()).pathname;
    const answer = await member.client.post(path, route.request().postDataJSON());
    seen.statuses.push(answer.status);
    if (mode === 'abort') return route.abort('failed');
    return route.fulfill({ status: 502, contentType: 'text/html', body: '<html>502</html>' });
  });
  return seen;
}

// --- a lost answer, and the same press again ------------------------------------------

test.describe('a change whose answer was lost is made once', () => {
  for (const mode of ['abort', 'html502'] as const) {
    test(`adding a child (${mode})`, async ({ page, site, problems }) => {
      expectFailure(problems, /\/api\/people\/I28\/relatives/);
      const { member } = await signIn(site, page);
      const before = (await person(member, HOME)).relatives.children.length;
      await page.goto(`/person/${HOME}/add/child`);
      await expect(addForm(page)).toHaveAttribute('data-add', 'child');
      await addForm(page).locator('[data-field="given"] input').fill('Bendegúz');
      await addForm(page).locator('[data-field="birth"] input').first().fill('2005');
      const lost = await loseFirstAnswer(page, member, '**/api/people/*/relatives', mode);

      await saveButton(page).click();
      // It was made, but the page cannot know: the words do not claim either.
      await expect(addForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
      await expect(saveButton(page)).toHaveText(hu('common.retry'));
      expect(lost.statuses).toEqual([200]);
      expect((await person(member, HOME)).relatives.children).toHaveLength(before + 1);

      // The same press again: answered from the first one, nothing added twice.
      await saveButton(page).click();
      await expect(page).toHaveURL(/\/tree\/I\d+$/);
      await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Bendegúz' }));
      expect((await person(member, HOME)).relatives.children).toHaveLength(before + 1);
      const tree = await member.client.ok<{ persons: { names: { given?: string }[] }[] }>(
        'GET',
        '/api/tree',
      );
      expect(tree.persons.filter((p) => p.names[0]?.given === 'Bendegúz')).toHaveLength(1);
    });
  }

  test('editing a person', async ({ page, site, problems }) => {
    expectFailure(problems, /\/api\/people\/I6/);
    const { member } = await signIn(site, page);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await editForm(page).locator('[data-field="birthPlace"] input').fill('Szeged');
    const lost = await loseFirstAnswer(page, member, `**/api/people/${FATHER}`, 'abort');
    const revBefore = await rev(member);

    await saveButton(page).click();
    await expect(editForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
    expect(lost.statuses).toEqual([200]);

    // Not "somebody else changed it": the form closes with the bar and its undo.
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await expect(savedBar(page)).toContainText(hu('saved.edited', { name: 'Kovács János' }));
    await expect(button(savedBar(page), hu('action.undo'))).toBeVisible();
    expect(await rev(member)).toBe(revBefore + 1);
    expect((await person(member, FATHER)).person.birthPlace).toBe('Szeged');
  });

  test('removing a relationship', async ({ page, site, problems }) => {
    expectFailure(problems, /\/api\/families\/F12\/remove/);
    const { member } = await signIn(site, page);
    await page.goto(`/person/${HOME}/relations`);
    const row = page.locator(`[data-relations] [data-row="child:F12:${MATE}"]`);
    await expect(row).toBeVisible();
    const lost = await loseFirstAnswer(page, member, '**/api/families/*/remove', 'html502');
    const revBefore = await rev(member);

    await button(row, hu('rel.remove')).click();
    await button(row.locator('[data-confirm="remove"]'), hu('rel.remove.confirm')).click();
    await expect(row).toContainText(hu('change.error.network'));
    expect(lost.statuses).toEqual([200]);

    await button(row, hu('rel.remove')).click();
    await button(row.locator('[data-confirm="remove"]'), hu('rel.remove.confirm')).click();
    await expect(row).toHaveCount(0);
    await expect(savedBar(page)).toContainText(pattern('hu', 'saved.relations'));
    expect(await rev(member)).toBe(revBefore + 1);
    expect((await person(member, MATE)).person.famc).toEqual([]);
  });
});

// --- what is sent again is what the form shows -------------------------------------------

test.describe('after a lost answer the form keeps what it sent', () => {
  test('editing: the boxes are kept until "Próbálja újra", which saves what they show', async ({
    page,
    site,
    problems,
  }) => {
    expectFailure(problems, /\/api\/people\/I6/);
    const { member } = await signIn(site, page);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    const place = editForm(page).locator('[data-field="birthPlace"] input');
    const note = editForm(page).locator('[data-field="note"] textarea');
    await place.fill('Szeged');
    // Enter in the box sends the form: the focus goes to Mentés, not lost.
    const lost = await loseFirstAnswer(page, member, `**/api/people/${FATHER}`, 'abort');
    await place.press('Enter');
    await expect(editForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
    await expect(editForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
    await expect(saveButton(page)).toBeFocused();
    expect(lost.statuses).toEqual([200]);
    // Nothing can be typed over what was sent: what "Próbálja újra" sends is what is seen.
    await expect(place).toBeDisabled();
    await expect(note).toBeDisabled();
    await expect(place).toHaveValue('Szeged');
    await expect(saveButton(page)).toHaveText(hu('common.retry'));

    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await expect(savedBar(page)).toContainText(hu('saved.edited', { name: 'Kovács János' }));
    expect((await person(member, FATHER)).person.birthPlace).toBe('Szeged');

    // Afterwards it can be corrected as any other time.
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await expect(place).toBeEnabled();
    await place.fill('Pécs');
    await note.fill('Második próba.');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    const after = (await person(member, FATHER)).person;
    expect([after.birthPlace, after.note]).toEqual(['Pécs', 'Második próba.']);
  });

  test('adding: the name stays as sent, and the relative added is the one shown', async ({
    page,
    site,
    problems,
  }) => {
    expectFailure(problems, /\/api\/people\/I28\/relatives/);
    const { member } = await signIn(site, page);
    const before = (await person(member, HOME)).relatives.children.length;
    await page.goto(`/person/${HOME}/add/child`);
    await expect(addForm(page)).toHaveAttribute('data-add', 'child');
    const given = addForm(page).locator('[data-field="given"] input');
    await given.fill('Bendegúz');
    const lost = await loseFirstAnswer(page, member, '**/api/people/*/relatives', 'html502');
    await saveButton(page).click();
    await expect(addForm(page).locator('[data-failure]')).toHaveText(hu('change.error.network'));
    await expect(addForm(page).locator('[data-locked]')).toHaveText(hu('change.locked'));
    expect(lost.statuses).toEqual([200]);
    await expect(given).toBeDisabled();
    await expect(given).toHaveValue('Bendegúz');

    await saveButton(page).click();
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Bendegúz' }));
    expect((await person(member, HOME)).relatives.children).toHaveLength(before + 1);
    const tree = await member.client.ok<{ persons: { names: { given?: string }[] }[] }>(
      'GET',
      '/api/tree',
    );
    expect(tree.persons.filter((p) => p.names[0]?.given === 'Bendegúz')).toHaveLength(1);
  });

  test('Mégse drops it: the form opens again free, as the tree has it', async ({
    page,
    site,
    problems,
  }) => {
    expectFailure(problems, /\/api\/people\/I6/);
    const { member } = await signIn(site, page);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    const place = editForm(page).locator('[data-field="birthPlace"] input');
    await place.fill('Szeged');
    await page.route(`**/api/people/${FATHER}`, (route) =>
      route.request().method() === 'POST' ? route.abort('failed') : route.fallback(),
    );
    await saveButton(page).click();
    await expect(editForm(page).locator('[data-locked]')).toBeVisible();
    await page.unroute(`**/api/people/${FATHER}`);

    await button(page, hu('edit.cancel')).click();
    await button(page, hu('edit.discard.yes')).click();
    await expect(page).not.toHaveURL(/\/edit$/);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await expect(place).toBeEnabled();
    await expect(place).toHaveValue((await person(member, FATHER)).person.birthPlace);
    await expect(editForm(page).locator('[data-locked]')).toHaveCount(0);
    await expect(saveButton(page)).toHaveText(hu('edit.save'));
  });
});

// --- undo -----------------------------------------------------------------------------

async function saveNote(page: Page, id: string, note: string): Promise<void> {
  await page.goto(`/person/${id}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  await editForm(page).locator('[data-field="note"] textarea').fill(note);
  await saveButton(page).click();
  await expect(page).toHaveURL(new RegExp(`/person/${id}$`));
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.edited'));
}

test.describe('undo', () => {
  test('refused by the server: the bar stays and says why', async ({ page, site, problems }) => {
    expectFailure(problems, /\/api\/undo/);
    const { member } = await signIn(site, page);
    await saveNote(page, DORA, 'Első próba.');
    // The same account changes somebody else on another device.
    await member.client.ok('POST', '/api/people/I22', {
      rev: await rev(member),
      facts: { note: 'Másik eszközről.' },
    });

    await pressUndo(page, button(savedBar(page), hu('action.undo')));
    const reason = savedBar(page).locator('[data-undo-failure]');
    await expect(reason).toHaveText(hu('undo.error.nothing'));
    await expect(reason).toBeFocused();
    await expect(savedBar(page)).toHaveCount(1);
    await expect(button(savedBar(page), hu('action.undo'))).toHaveCount(0);
    // The page shows the tree as it is now: no undo offered for the old change.
    await expect(page.locator('p.change [data-undo]')).toHaveCount(0);
    expect((await person(member, DORA)).person.note).toBe('Első próba.');
  });

  test('on the bar: "Visszavonva." has the keyboard focus', async ({ page, site }) => {
    const { member } = await signIn(site, page);
    await saveNote(page, DORA, 'Második próba.');
    await pressUndo(page, button(savedBar(page), hu('action.undo')), { keyboard: true });
    const words = savedBar(page).locator('.d-message-text').first();
    await expect(words).toHaveText(hu('saved.undone'));
    await expect(words).toBeFocused();
    expect((await person(member, DORA)).person.note).toBe('');
  });

  test('from the "Utolsó módosítás" line after a reload: it says so', async ({ page, site }) => {
    const { member } = await signIn(site, page);
    await saveNote(page, DORA, 'Harmadik próba.');
    await page.goto(`/person/${DORA}`);
    await expect(savedBar(page)).toHaveCount(0);
    await pressUndo(page, page.locator('p.change [data-undo]'), { keyboard: true });
    const words = savedBar(page).locator('.d-message-text').first();
    await expect(words).toHaveText(hu('saved.undone'));
    await expect(words).toBeFocused();
    expect((await person(member, DORA)).person.note).toBe('');
  });
});

// --- leaving a form -------------------------------------------------------------------

test.describe('leaving a form', () => {
  test('the bar names whose change it is, and Előző asks before typed text goes', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo.project.name), 'Előző is on the bar of a wide screen');
    await signIn(site, page);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await editForm(page).locator('[data-field="birthPlace"] input').fill('Hódmezővásárhely');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    const said = hu('saved.edited', { name: 'Kovács János' });
    await expect(savedBar(page)).toContainText(said);

    // On to his son's page and form, inside the app.
    await page.locator(`main a.chip[data-person="${ISTVAN}"]`).first().click();
    await expect(page).toHaveURL(new RegExp(`/person/${ISTVAN}$`));
    await page.locator('[data-action="edit"]').first().click();
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await editForm(page).locator('[data-field="birthPlace"] input').fill('Szentes');
    await expect(savedBar(page)).toContainText(said);

    await button(page, hu('bar.back')).click();
    await expect(page).toHaveURL(new RegExp(`/person/${ISTVAN}/edit$`));
    const ask = editForm(page).locator('[data-confirm="discard"] .question');
    await expect(ask).toHaveText(hu('edit.discard.question'));
    await expect(ask).toBeFocused();
    await button(page, hu('edit.discard.yes')).click();
    await expect(page).toHaveURL(new RegExp(`/person/${ISTVAN}$`));
  });

  test('Escape asks too', async ({ page, site }) => {
    await signIn(site, page);
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    const place = editForm(page).locator('[data-field="birthPlace"] input');
    await place.fill('Szentes');
    await place.press('Escape');
    await expect(editForm(page).locator('[data-confirm="discard"] .question')).toBeFocused();
    await button(page, hu('edit.discard.no')).click();
    await expect(place).toHaveValue('Szentes');
    // Unchanged, Escape simply leaves.
    await page.goto(`/person/${ISTVAN}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await editForm(page).locator('[data-field="given"] input').press('Escape');
    await expect(page).toHaveURL(new RegExp(`/person/${ISTVAN}$`));
  });
});

// --- adding ---------------------------------------------------------------------------

test.describe('adding a relative', () => {
  test('a surname the form filled in is not saved alone', async ({ page, site }) => {
    const { member } = await signIn(site, page);
    const people = (await member.client.ok<{ persons: unknown[] }>('GET', '/api/tree')).persons
      .length;
    await page.goto(`/person/${DORA}/add/father`);
    await expect(addForm(page).locator('[data-field="surname"] input')).toHaveValue('Kovács');
    await saveButton(page).click();
    const given = addForm(page).locator('[data-field="given"]');
    await expect(given.locator('.field-error')).toHaveText(hu('add.error.needGiven'));
    await expect(given.locator('input')).toBeFocused();
    await expect(page).toHaveURL(new RegExp(`/person/${DORA}/add/father$`));
    expect(
      (await member.client.ok<{ persons: unknown[] }>('GET', '/api/tree')).persons,
    ).toHaveLength(people);
  });

  test('the other parent of a child can be somebody of the tree', async ({ page, site }) => {
    const { member } = await signIn(site, page);
    await page.goto(`/person/${ILDIKO}/add/child`);
    const other = addForm(page).locator('[data-field="other"]');
    await expect(other).toContainText(hu('add.other.isUnknown'));
    await button(other, hu('add.other.change')).click();
    await other.getByLabel(hu('add.other.tree'), { exact: true }).check();
    const find = other.getByLabel(hu('add.other.find'), { exact: true });
    await expect(find).toBeFocused();
    await find.fill('Szűcs Áron');
    const candidate = other.locator(`[data-other-candidate="${ARON}"]`);
    await button(candidate, hu('add.other.found')).click();
    await expect(other.locator(`[data-other-picked="${ARON}"]`)).toContainText('Szűcs Áron');
    // The child takes the surname of the father chosen.
    await expect(addForm(page).locator('[data-field="surname"] input')).toHaveValue('Szűcs');
    await addForm(page).locator('[data-field="given"] input').fill('Kende');
    await saveButton(page).click();
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    const added = new URL(page.url()).pathname.split('/').pop() ?? '';
    const child = await person(member, added);
    const family = child.person.famc[0] ?? '';
    const tree = await member.client.ok<{
      families: { id: string; partners: (string | null)[] }[];
    }>('GET', '/api/tree');
    expect(tree.families.find((f) => f.id === family)?.partners.sort()).toEqual(
      [ARON, ILDIKO].sort(),
    );
  });
});

// --- the person is deleted while the form is open -------------------------------------

test('a person deleted while their form is open: the form says so', async ({
  page,
  site,
  problems,
}) => {
  expectFailure(problems, /\/api\/people\/I41/);
  const { admin, member } = await signIn(site, page);
  await page.goto(`/person/${ZALAN}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  await editForm(page).locator('[data-field="note"] textarea').fill('Óvodába jár.');
  await expect
    .poll(() =>
      page.evaluate(() => Object.keys(localStorage).some((key) => key.endsWith('.edit.I41'))),
    )
    .toBe(true);
  await admin.client.ok('POST', `/api/people/${ZALAN}/delete`, { rev: await rev(member) });

  await saveButton(page).click();
  await expect(editForm(page)).toHaveAttribute('data-stage', 'gone');
  await expect(editForm(page)).toContainText(hu('change.error.notFound'));
  await expect(page).toHaveURL(new RegExp(`/person/${ZALAN}/edit$`));
  expect(
    await page.evaluate(() => Object.keys(localStorage).some((key) => key.endsWith('.edit.I41'))),
  ).toBe(false);
});

// --- short windows with a message showing ---------------------------------------------

test.describe('a short window with an error showing', () => {
  for (const [width, height, size] of [
    [390, 420, 'normal'],
    [390, 420, 'large'],
    [640, 400, 'normal'],
    [640, 400, 'large'],
    [320, 256, 'normal'],
    [320, 256, 'large'],
  ] as const) {
    for (const [kind, lang] of [
      ['edit', 'hu'],
      ['edit', 'en'],
      ['add', 'hu'],
    ] as const) {
      test(`${kind} (${lang}), ${width} x ${height} at ${size === 'large' ? 'A+' : 'A'}`, async ({
        page,
        site,
      }, testInfo) => {
        test.skip(
          isPhone(testInfo.project.name) !== (width === 390),
          'the keyboard-open phone on the phone, 200 % and 400 % zoom on the desktop',
        );
        test.setTimeout(240_000);
        const say = (key: Parameters<typeof hu>[0]) => text(lang, key);
        await signIn(site, page, lang, size);
        await page.setViewportSize({ width, height });
        const form = kind === 'edit' ? editForm(page) : addForm(page);
        if (kind === 'edit') {
          await page.goto(`/person/${FATHER}/edit`);
          await expect(form).toHaveAttribute('data-stage', 'ready');
        } else {
          await page.goto(`/person/${HOME}/add/child`);
          await expect(form).toHaveAttribute('data-add', 'child');
          await form.locator('[data-field="given"] input').fill('Bence');
        }
        await ready(page);
        const year = form.locator('[data-field="birth"] input').first();
        await year.fill('19x9');
        await saveButton(page).click();
        await expect(form.locator('.summary')).toHaveText(say('edit.errors'));
        // Right after the press: the year box has the focus, and it and the
        // words of what is wrong with it are in view, nothing over them.
        await settled(page);
        await expect(year).toBeFocused();
        const focus = await page.evaluate(lookAtFocus);
        expect.soft(focus?.seen, 'the focused year box is seen whole').toBe(3);
        expect.soft(focus?.ringCut, 'its focus ring is whole').toEqual([]);
        const atPress = await page.evaluate(auditFields);
        expect.soft(atPress.problems).toEqual([]);
        const pressed = await auditScreen(page, `${kind}-error-short-pressed`, { walk: false });
        expect.soft(pressed.problems).toEqual([]);
        // Every stop of the Tab walk, Mentés included, can be seen whole.
        const walk = await walkWithKeyboardOpen(page, 80);
        expect.soft(walk.problems).toEqual([]);
        const fields = await page.evaluate(auditFields);
        expect.soft(fields.problems).toEqual([]);
        const audit = await auditScreen(page, `${kind}-error-short`, { maxStops: 90 });
        expect.soft(audit.problems).toEqual([]);
      });
    }
  }

  test('640 x 400 at A+ in English: the add form with "Already in the tree" cards', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo.project.name), '200 % zoom on the desktop');
    test.setTimeout(240_000);
    await signIn(site, page, 'en', 'large');
    await page.setViewportSize({ width: 640, height: 400 });
    await page.goto(`/person/${DORA}/add/father`);
    await expect(addForm(page)).toHaveAttribute('data-add', 'father');
    await ready(page);
    await addForm(page).locator('[data-field="given"] input').pressSequentially('Istvan');
    await expect(addForm(page).locator('.suggestions li')).toHaveCount(3);
    await settled(page);
    const fields = await page.evaluate(auditFields);
    expect.soft(fields.problems).toEqual([]);
    const audit = await auditScreen(page, 'add-dups-short', { maxStops: 90 });
    expect.soft(audit.problems).toEqual([]);
  });
});
