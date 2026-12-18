// "Életben van?" on the add form, in a real browser against the real server
// (testdata/fixtures, the small tree of invented people), in both windows.
//
// Old generations are usually entered without a birth date, so the server's
// "born more than 110 years ago" rule cannot see them. The form therefore
// starts at "Elhunyt" when the years already in the tree say that the new
// relative cannot be alive, and says so in a sentence under the question:
//
//   - a father for somebody born in the 1850s starts at "Elhunyt" with the
//     sentence (Hungarian and English), the accessibility helper finds no
//     problem with it, and the person saved is deceased, date unknown;
//   - a child of a young man starts at "Igen, él" without a sentence; a
//     birth year typed decides while the answer is the form's own, also
//     after a reload; once "Igen, él" is pressed nothing changes it, and a
//     reload keeps that too;
//   - a death date typed is an answer too, a year is read only when it has
//     four digits (not key by key), and a birth "after" a year decides nothing.
import type { Locator, Page } from '@playwright/test';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { a11yFacts } from './support/a11y';
import { expect, test } from './support/app';
import { text } from './support/texts';
import { focused, ready, signIn } from './support/walk';

/** Kovács István, born 1912, with no parents recorded. */
const ISTVAN = 'I1';
/** Szentgyörgyvölgyi-Nagy Zsombor Levente, born 1988, no partner, no children. */
const ZSOMBOR = 'I19';

const form = (page: Page) => page.locator('form.add');
const living = (page: Page) => form(page).locator('[data-field="living"]');
const hint = (page: Page) => living(page).locator('[data-hint="living"]');
const answer = (page: Page, lang: Lang, key: MessageKey): Locator =>
  living(page).getByRole('radio', { name: text(lang, key), exact: true });
const box = (page: Page, field: string, label: string) =>
  form(page).locator(`[data-field="${field}"]`).getByLabel(label, { exact: true });

interface PersonAnswer {
  person: { deceased: boolean; death?: { y?: number }; given: string };
}

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

/** The form says "Elhunyt" by itself, with the sentence tied to the question. */
async function expectGuessed(page: Page, lang: Lang, key: MessageKey): Promise<void> {
  await expect(answer(page, lang, 'edit.living.no')).toBeChecked();
  await expect(hint(page)).toHaveText(text(lang, key));
  const id = await hint(page).getAttribute('id');
  expect(id).not.toBeNull();
  await expect(living(page)).toHaveAttribute('aria-describedby', id ?? '');
  // Read with the question, not announced on its own.
  await expect(hint(page)).not.toHaveAttribute('role', /.+/);
  await expect(hint(page)).not.toHaveAttribute('aria-live', /.+/);
}

async function expectAlive(page: Page, lang: Lang): Promise<void> {
  await expect(answer(page, lang, 'edit.living.yes')).toBeChecked();
  await expect(hint(page)).toHaveCount(0);
  await expect(living(page)).not.toHaveAttribute('aria-describedby', /.+/);
}

/** The draft of the form is written to this browser. */
async function draftKept(page: Page, ending: string): Promise<void> {
  await expect
    .poll(() =>
      page.evaluate((end) => Object.keys(localStorage).some((key) => key.endsWith(end)), ending),
    )
    .toBe(true);
}

for (const lang of ['hu', 'en'] as const) {
  test(`a father for somebody born in the 1850s starts at "deceased" and is saved so (${lang})`, async ({
    page,
    site,
  }) => {
    const say = (key: MessageKey) => text(lang, key);
    const { member } = await signIn(site, page, lang);
    // István's father, born 1855, entered through the site's own API.
    const { rev } = await member.client.ok<{ rev: number }>('GET', '/api/tree');
    const made = await member.client.ok<{ person: string }>(
      'POST',
      `/api/people/${ISTVAN}/relatives`,
      {
        rev,
        relation: 'father',
        new: { given: 'Ferenc', surname: 'Kovács', sex: 'M', birth: { y: 1855 } },
      },
    );
    const ferenc = made.person;

    await page.goto(`/person/${ferenc}/add/father`);
    await expect(page.getByRole('heading', { level: 1, name: say('add.title') })).toBeVisible();
    await expectGuessed(page, lang, 'add.living.guess');
    // "Elhunyt" opens the death date, as when it is pressed.
    await expect(form(page).locator('[data-field="death"]')).toBeVisible();
    await ready(page);
    const found = await a11yFacts(page, lang);
    expect(found.problems).toEqual([]);

    await box(page, 'given', say('edit.given')).fill('Mihály');
    await form(page)
      .getByRole('button', { name: say('edit.save'), exact: true })
      .click();
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    const added = new URL(page.url()).pathname.split('/').pop() ?? '';
    expect(added).not.toBe(ferenc);
    await expect(focused(page)).toHaveAttribute('data-person', added);

    // Exactly as if "Elhunyt" had been pressed: deceased, date unknown.
    const mihaly = await member.client.ok<PersonAnswer>('GET', `/api/people/${added}`);
    expect(mihaly.person.given).toBe('Mihály');
    expect(mihaly.person.deceased).toBe(true);
    expect(mihaly.person.death?.y).toBeUndefined();
    const tree = await member.client.ok<{ persons: { id: string; deceased: boolean }[] }>(
      'GET',
      '/api/tree',
    );
    expect(tree.persons.find((person) => person.id === added)?.deceased).toBe(true);
  });
}

test('a child of a young man: a birth year decides until an answer is pressed, across reloads', async ({
  page,
  site,
}) => {
  const lang: Lang = 'en';
  const say = (key: MessageKey) => text(lang, key);
  await signIn(site, page, lang);
  await page.goto(`/person/${ZSOMBOR}/add/child`);
  await expect(page.getByRole('heading', { level: 1, name: say('add.title') })).toBeVisible();
  await expectAlive(page, lang);
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'false');

  const year = box(page, 'birth', say('edit.year'));
  await box(page, 'given', say('edit.given')).fill('Kende');
  await year.fill('1890');
  await expectGuessed(page, lang, 'add.living.guessBorn');

  // A reload: the draft comes back as it was, the answer still the form's own.
  await draftKept(page, `.add-child.${ZSOMBOR}`);
  await page.reload();
  await expect(year).toHaveValue('1890');
  await expect(form(page).locator('[data-draft="restored"]')).toBeVisible();
  await expectGuessed(page, lang, 'add.living.guessBorn');
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'false');

  // A recent year turns it back; an old one again.
  await year.fill('2015');
  await expectAlive(page, lang);
  await year.fill('1890');
  await expectGuessed(page, lang, 'add.living.guessBorn');

  // "Yes, alive" pressed: the answer is the family's own from now on.
  await answer(page, lang, 'edit.living.yes').check();
  await expectAlive(page, lang);
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'true');
  await year.fill('1880');
  await expectAlive(page, lang);

  // And so after a reload.
  await page.reload();
  await expect(year).toHaveValue('1880');
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'true');
  await expectAlive(page, lang);
  await year.fill('1870');
  await expectAlive(page, lang);
});

test('a draft kept by an earlier version keeps its answer as the family’s own', async ({
  page,
  site,
}) => {
  const lang: Lang = 'hu';
  const say = (key: MessageKey) => text(lang, key);
  const { member } = await signIn(site, page, lang);
  const { rev } = await member.client.ok<{ rev: number }>('GET', '/api/tree');
  const made = await member.client.ok<{ person: string }>(
    'POST',
    `/api/people/${ISTVAN}/relatives`,
    { rev, relation: 'father', new: { given: 'Ferenc', surname: 'Kovács', birth: { y: 1855 } } },
  );
  const ferenc = made.person;
  // The form once, to learn this tab's draft key; then a draft without the new flag in its place.
  await page.goto(`/person/${ferenc}/add/father`);
  await expectGuessed(page, lang, 'add.living.guess');
  await box(page, 'given', say('edit.given')).fill('Mihály');
  await draftKept(page, `.add-father.${ferenc}`);
  await page.evaluate((end) => {
    const key = Object.keys(localStorage).find((k) => k.endsWith(end)) ?? '';
    const record = JSON.parse(localStorage.getItem(key) ?? '{}') as {
      fields: { fields: { deceased: boolean }; livingChosen?: boolean };
    };
    delete record.fields.livingChosen;
    record.fields.fields.deceased = false;
    localStorage.setItem(key, JSON.stringify(record));
  }, `.add-father.${ferenc}`);
  await page.reload();
  await expect(box(page, 'given', say('edit.given'))).toHaveValue('Mihály');
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'true');
  await expectAlive(page, lang);
});

test('a death date typed keeps "deceased"; a year typed key by key or "after" does not switch it', async ({
  page,
  site,
}) => {
  const lang: Lang = 'en';
  const say = (key: MessageKey) => text(lang, key);
  const { member } = await signIn(site, page, lang);
  await page.goto(`/person/${ZSOMBOR}/add/child`);
  await expect(page.getByRole('heading', { level: 1, name: say('add.title') })).toBeVisible();
  await expectAlive(page, lang);
  const year = box(page, 'birth', say('edit.year'));
  const deathFields = form(page).locator('[data-field="death"]');

  // Typed one key at a time: "198" on the way to "1985" is not a year yet.
  await year.click();
  for (const key of '1985') {
    await page.keyboard.type(key);
    await expectAlive(page, lang);
    await expect(deathFields).toHaveCount(0);
  }

  // "After 1890" gives only the earliest year: no reason to say "deceased".
  await year.fill('1890');
  await expectGuessed(page, lang, 'add.living.guessBorn');
  const birth = form(page).locator('[data-field="birth"]');
  await birth.getByRole('radio', { name: say('edit.qualifier.after'), exact: true }).check();
  await expectAlive(page, lang);
  await birth.getByRole('radio', { name: say('edit.qualifier.exact'), exact: true }).check();
  await expectGuessed(page, lang, 'add.living.guessBorn');

  // A death year typed is the family's answer: a corrected birth year leaves it.
  await box(page, 'given', say('edit.given')).fill('Kende');
  await box(page, 'death', say('edit.year')).fill('1960');
  await expect(living(page)).toHaveAttribute('data-living-chosen', 'true');
  await expect(hint(page)).toHaveCount(0);
  await year.fill('1930');
  await expect(answer(page, lang, 'edit.living.no')).toBeChecked();
  await expect(box(page, 'death', say('edit.year'))).toHaveValue('1960');

  await form(page)
    .getByRole('button', { name: say('edit.save'), exact: true })
    .click();
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  const added = new URL(page.url()).pathname.split('/').pop() ?? '';
  expect(added).not.toBe(ZSOMBOR);
  const kende = await member.client.ok<PersonAnswer>('GET', `/api/people/${added}`);
  expect(kende.person.given).toBe('Kende');
  expect(kende.person.deceased).toBe(true);
  expect(kende.person.death?.y).toBe(1960);
});
