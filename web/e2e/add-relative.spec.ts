// "Rokon hozzáadása" and the relationship flows, in a real browser
// against the real server (testdata/fixtures, the small tree of invented
// people), in both windows.
//
//   - a father through the dashed "+ Apa hozzáadása" card of the tree; the
//     tree is then centred on him, and Visszavonás takes him away again;
//   - a child of a man with three wives: "Ki a gyermek másik szülője?", and a
//     reload in the middle keeps the text and the answer;
//   - the name of somebody who is in the tree already: "Már szerepel a
//     családfán – ő az?", one card turned down, another one linked;
//   - a spouse for a single mother, with "Ő … szülője is?";
//   - a relationship removed on "Kapcsolatok módosítása" and brought back;
//   - a marriage date set there;
//   - the screens measured (support/measure.ts) in Hungarian at A and in
//     English at A+.
// After each, the tree and the panel (the peek bar on a phone) are checked,
// and the server's own answer. Every page is watched for CSP violations,
// console errors and failed requests (support/app.ts).
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, screenshot, test } from './support/app';
import { auditScreen } from './support/measure';
import { pattern, text } from './support/texts';
import { pressUndo } from './support/undo';
import { card, focused, ready, signIn } from './support/walk';

/** Kovács Dóra, 1990: her mother Kovács Ildikó (I27) raised her alone; no father recorded. */
const DORA = 'I30';
const ILDIKO = 'I27';
/** Gyurkó Lajos, 1908: three wives, a child with each. */
const LAJOS = 'I20';
const FEHER_ILONA = 'I23';
/** Gyurkó Piroska, 1931: never married. */
const PIROSKA = 'I22';
/** Szentgyörgyvölgyi-Nagy Maximilián Benedek, 1931: Kovács Erzsébet's husband. */
const MAXIMILIAN = 'I17';
/** Kovács Zoltán (the home person) and his son Kovács Máté. */
const ZOLTAN = 'I28';
const MATE = 'I37';
/** Kovács István, 1972, and Balogh Gábor: a couple with no marriage recorded (family F10). */
const ISTVAN = 'I29';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);
const hu = sayIn('hu');
/** A name as the page puts it into a sentence: set apart for the bidirectional algorithm. */
const iso = (name: string) => `⁨${name}⁩`;

const form = (page: Page) => page.locator('form.add');
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const link = (scope: Page | Locator, name: string) =>
  scope.getByRole('link', { name, exact: true });
const savedBar = (page: Page) => page.locator('.saved');
const box = (page: Page, field: string, label: string) =>
  form(page).locator(`[data-field="${field}"]`).getByLabel(label, { exact: true });

interface PersonAnswer {
  person: { famc: string[]; fams: string[]; given: string; surname: string };
  relatives: {
    parents: { id: string }[];
    spouses: { id: string; family: string }[];
    children: { id: string }[];
  };
  families: {
    id: string;
    partner: string | null;
    married: boolean;
    marriage: { y?: number; m?: number };
  }[];
}

/** The id of the person the tree is centred on, from the address. */
async function centredId(page: Page): Promise<string> {
  await expect(page).toHaveURL(/\/tree\/I\d+$/);
  return new URL(page.url()).pathname.split('/').pop() ?? '';
}

/** The person the side panel (the peek bar on a phone) is about, and their name in it. */
async function expectSelected(page: Page, phone: boolean, id: string, name: string): Promise<void> {
  const who = page.locator(phone ? 'a.peek' : 'aside.panel a.who');
  await expect(who).toHaveAttribute('data-person', id);
  // The panel's name may break at hyphenation points: compare the words.
  const words = (await who.innerText()).replace(/\u00ad/g, '');
  for (const word of name.split(' ')) expect(words).toContain(word);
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
  // browser (as in the view-only specs), and so is the side panel's
  // "Utolsó módosítás" request when the screen moves on before it is back.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
  problems.allow(/^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/people\/I\d+$/);
});

test('a father through the dashed card of the tree, and Visszavonás takes him away', async ({
  page,
  site,
}, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/tree/${DORA}`);
  await expect(focused(page)).toHaveAttribute('data-person', DORA);
  const ghost = page.locator('.tree[data-focus] .ghost[data-ghost="father"]');
  await expect(ghost).toHaveCount(1);
  await ghost.click();

  await expect(page).toHaveURL(new RegExp(`/person/${DORA}/add/father$`));
  await expect(page.getByRole('heading', { level: 1, name: hu('add.title') })).toBeVisible();
  await expect(form(page).locator('[data-lead]')).toHaveText(
    hu('add.lead.father', { name: iso('Kovács Dóra') }),
  );
  // Her surname is filled in, and the page says whose it is; he is a man.
  await expect(box(page, 'surname', hu('edit.surname'))).toHaveValue('Kovács');
  await expect(form(page)).toContainText(hu('add.prefill', { name: iso('Kovács Dóra') }));
  await expect(form(page).locator('[data-field="sex"] input[value="M"]')).toBeChecked();
  await box(page, 'given', hu('edit.given')).fill('Ferenc');
  await expect(form(page).locator('.preview-name')).toHaveText('Kovács Ferenc');
  await box(page, 'birth', hu('edit.year')).fill('1962');
  await expect(form(page).locator('.suggestions')).toHaveCount(0);
  await screenshot(page, testInfo, 'add-father-form');
  await button(page, hu('edit.save')).click();

  // The tree is centred on him, with his daughter below; the bar says so.
  const added = await centredId(page);
  expect(added).not.toBe(DORA);
  await expect(focused(page)).toHaveAttribute('data-person', added);
  await expect(focused(page)).toContainText('Ferenc');
  await expect(card(page, DORA).first()).toBeVisible();
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Kovács Ferenc' }));
  await expectSelected(page, phone, added, 'Kovács Ferenc');
  if (!phone) {
    await expect(page.locator(`aside.panel a.chip[data-person="${DORA}"]`)).toBeVisible();
  }
  const dora = await member.client.ok<PersonAnswer>('GET', `/api/people/${DORA}`);
  expect(dora.relatives.parents.map((parent) => parent.id).sort()).toEqual([ILDIKO, added].sort());
  await ready(page);
  await screenshot(page, testInfo, 'add-father-saved');

  // Visszavonás: he is gone, and the tree is back on Dóra with the dashed card.
  await pressUndo(page, button(savedBar(page), hu('action.undo')));
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  await expect(page).toHaveURL(new RegExp(`/tree/${DORA}$`));
  await expect(focused(page)).toHaveAttribute('data-person', DORA);
  await expect(ghost).toHaveCount(1);
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(404);
});

test('a child of a man with three wives: "Ki a másik szülő?", kept across a reload', async ({
  page,
  site,
}, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/person/${LAJOS}`);
  await link(page, hu('action.addRelative')).first().click();
  await expect(page).toHaveURL(new RegExp(`/person/${LAJOS}/add$`));
  await expect(page.getByText(hu('add.choose.question'))).toBeVisible();
  await expect(form(page).locator('[data-relation]')).toHaveCount(5);
  await link(page, hu('add.relation.child')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${LAJOS}/add/child$`));
  await expect(form(page).locator('[data-lead]')).toHaveText(
    hu('add.lead.child', { name: iso('Gyurkó Lajos') }),
  );

  // Three wives, "nem tudjuk" and "somebody else of the tree"; nothing chosen yet.
  const other = form(page).locator('[data-field="other"]');
  await expect(other.locator('legend')).toHaveText(hu('add.other.legend'));
  await expect(other.locator('input[type="radio"]')).toHaveCount(5);
  await expect(other.locator('input:checked')).toHaveCount(0);
  await expect(box(page, 'surname', hu('edit.surname'))).toHaveValue('Gyurkó');
  await box(page, 'given', hu('edit.given')).fill('Tivadar');
  await box(page, 'birth', hu('edit.year')).fill('1945');

  // Mentés without an answer: the question says what is missing, in words.
  await button(page, hu('edit.save')).click();
  await expect(other.locator('.field-error')).toHaveText(hu('add.other.need'));
  await expect(form(page).locator('.summary')).toHaveText(hu('edit.errors'));
  await other.locator('label', { hasText: 'Fehér Ilona' }).click();
  await expect(other.locator('.field-error')).toHaveCount(0);

  // A reload in the middle: the text and the answer are back.
  await expect
    .poll(() =>
      page.evaluate(() => Object.keys(localStorage).some((key) => key.endsWith('.add-child.I20'))),
    )
    .toBe(true);
  await page.reload();
  await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Tivadar');
  await expect(box(page, 'birth', hu('edit.year'))).toHaveValue('1945');
  await expect(other.locator(`input[value="F6"]`)).toBeChecked();
  await expect(form(page).locator('[data-draft="restored"]')).toContainText(
    hu('edit.draft.restored'),
  );
  await screenshot(page, testInfo, 'add-child-other-parent');
  await button(page, hu('edit.save')).click();

  const added = await centredId(page);
  await expect(focused(page)).toContainText('Tivadar');
  await expect(savedBar(page)).toContainText(hu('saved.added', { name: 'Gyurkó Tivadar' }));
  await expectSelected(page, phone, added, 'Gyurkó Tivadar');
  if (!phone) {
    const parents = page.locator('aside.panel [data-group="person.parents"]');
    await expect(parents.locator(`a.chip[data-person="${LAJOS}"]`)).toBeVisible();
    await expect(parents.locator(`a.chip[data-person="${FEHER_ILONA}"]`)).toBeVisible();
  }
  await expect(card(page, LAJOS).first()).toBeVisible();
  const tivadar = await member.client.ok<PersonAnswer>('GET', `/api/people/${added}`);
  expect(tivadar.person.famc).toEqual(['F6']);
  expect(tivadar.person).toMatchObject({ given: 'Tivadar', surname: 'Gyurkó' });
  // The draft is gone with the save.
  expect(
    await page.evaluate(() => Object.keys(localStorage).some((key) => key.includes('.add-'))),
  ).toBe(false);
});

test('somebody already in the tree: one card turned down, another linked instead', async ({
  page,
  site,
}, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/person/${PIROSKA}`);
  await link(page, hu('action.addRelative')).first().click();
  await link(page, hu('add.relation.spouse')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${PIROSKA}/add/spouse$`));
  // Nothing is filled in for a spouse.
  await expect(box(page, 'surname', hu('edit.surname'))).toHaveValue('');

  // Three Kovács Istváns, told apart by years and parents.
  await box(page, 'surname', hu('edit.surname')).fill('kovacs');
  await box(page, 'given', hu('edit.given')).fill('istvan');
  const cards = form(page).locator('.suggestions li');
  await expect(form(page).locator('.suggestions h2')).toHaveText(hu('add.dup.title'));
  await expect(cards).toHaveCount(3);
  await expect(cards.nth(2)).toContainText('1972');
  await expect(cards.nth(2)).toContainText(
    hu('search.parents', { a: iso('Kovács János'), b: iso('Gyurkó Mária') }),
  );
  await screenshot(page, testInfo, 'add-suggestions');
  // A birth year moves the one born then to the top.
  await box(page, 'birth', hu('edit.year')).fill('1972');
  await expect(cards.first()).toHaveAttribute('data-suggestion', ISTVAN);
  await button(cards.first(), hu('add.dup.no')).click();
  await expect(form(page).locator(`[data-suggestion="${ISTVAN}"]`)).toHaveCount(0);

  // Without accents, the given name first: still found.
  await box(page, 'birth', hu('edit.year')).fill('');
  await box(page, 'surname', hu('edit.surname')).fill('maximilian');
  await box(page, 'given', hu('edit.given')).fill('szentgyorgyvolgyi');
  const him = form(page).locator(`[data-suggestion="${MAXIMILIAN}"]`);
  await expect(him).toContainText('Szentgyörgyvölgyi-Nagy Maximilián Benedek');
  await expect(him).toContainText('1931');
  await expect(him).toContainText(hu('search.spouse', { name: iso('Kovács Erzsébet') }));
  await button(him, hu('add.dup.yes')).click();

  // A sentence says what will happen, before anything is saved.
  const question = form(page).locator('.link .question');
  await expect(question).toHaveText(
    hu('add.link.spouse', {
      existing: iso('Szentgyörgyvölgyi-Nagy Maximilián Benedek'),
      name: iso('Gyurkó Piroska'),
    }),
  );
  await expect(question).toBeFocused();
  await expect(form(page)).toContainText(hu('add.link.lead'));
  await screenshot(page, testInfo, 'add-link-confirm');
  await button(page, hu('add.link.save')).click();

  await expect(page).toHaveURL(new RegExp(`/tree/${MAXIMILIAN}$`));
  await expect(focused(page)).toHaveAttribute('data-person', MAXIMILIAN);
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.linked'));
  await expectSelected(page, phone, MAXIMILIAN, 'Szentgyörgyvölgyi-Nagy Maximilián Benedek');
  if (!phone) {
    await expect(page.locator(`aside.panel a.chip[data-person="${PIROSKA}"]`)).toBeVisible();
  }
  const piroska = await member.client.ok<PersonAnswer>('GET', `/api/people/${PIROSKA}`);
  expect(piroska.relatives.spouses.map((spouse) => spouse.id)).toEqual([MAXIMILIAN]);
  // Nobody new: the tree has as many people as before.
  const tree = await member.client.ok<{ persons: unknown[] }>('GET', '/api/tree');
  expect(tree.persons).toHaveLength(41);
});

test('a spouse for a single mother: "Ő … szülője is?"', async ({ page, site }, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/person/${ILDIKO}/add/spouse`);
  const joins = form(page).locator('[data-field="joins"]');
  await expect(joins.locator('legend')).toHaveText(
    hu('add.joins.legend', { children: iso('Kovács Dóra') }),
  );
  await box(page, 'surname', hu('edit.surname')).fill('Tóth');
  await box(page, 'given', hu('edit.given')).fill('Ernő');
  await form(page)
    .locator('[data-field="sex"] label', { hasText: hu('edit.sex.male') })
    .click();
  // Unanswered, the question says so.
  await button(page, hu('edit.save')).click();
  await expect(joins.locator('.field-error')).toHaveText(hu('add.joins.need'));
  await joins.locator('label', { hasText: hu('add.joins.yes') }).click();
  await screenshot(page, testInfo, 'add-spouse-joins');
  await button(page, hu('edit.save')).click();

  const added = await centredId(page);
  await expect(focused(page)).toContainText('Ernő');
  await expectSelected(page, phone, added, 'Tóth Ernő');
  if (!phone) {
    const children = page.locator('aside.panel [data-group="person.children"]');
    await expect(children.locator(`a.chip[data-person="${DORA}"]`)).toBeVisible();
  }
  const dora = await member.client.ok<PersonAnswer>('GET', `/api/people/${DORA}`);
  expect(dora.relatives.parents.map((parent) => parent.id).sort()).toEqual([ILDIKO, added].sort());
  // Dóra's dashed "+ Apa hozzáadása" is gone: she has a father now.
  await page.goto(`/tree/${DORA}`);
  await expect(focused(page)).toHaveAttribute('data-person', DORA);
  await expect(card(page, added).first()).toBeVisible();
  await expect(page.locator('.tree[data-focus] .ghost')).toHaveCount(0);
});

test('a relationship removed on "Kapcsolatok módosítása", and brought back', async ({
  page,
  site,
}, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/person/${ZOLTAN}`);
  await link(page, hu('action.relations')).first().click();
  await expect(page).toHaveURL(new RegExp(`/person/${ZOLTAN}/relations$`));
  const screen = page.locator('[data-relations]');
  await expect(page.getByRole('heading', { level: 1, name: hu('rel.title') })).toBeVisible();
  const row = screen.locator(`[data-row="child:F12:${MATE}"]`);
  await expect(row).toContainText('Kovács Máté');
  await button(row, hu('rel.remove')).click();
  const confirm = row.locator('[data-confirm="remove"]');
  await expect(confirm).toContainText(
    hu('rel.remove.parents', {
      name: iso('Kovács Máté'),
      parents: `${iso('Kovács Zoltán')} ${hu('add.list.and')} ${iso('Hegedűs Ágnes')}`,
    }),
  );
  await expect(confirm).toContainText(hu('rel.remove.nobody'));
  await expect(confirm.locator('.question')).toBeFocused();
  await screenshot(page, testInfo, 'relations-remove-confirm');
  await button(confirm, hu('rel.remove.confirm')).click();

  await expect(row).toHaveCount(0);
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.relations'));
  const removed = await member.client.ok<PersonAnswer>('GET', `/api/people/${MATE}`);
  expect(removed.person.famc).toEqual([]);

  // Visszavonás brings him back as a child, here and in the tree.
  await pressUndo(page, button(savedBar(page), hu('action.undo')));
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  await expect(row).toContainText('Kovács Máté');
  const back = await member.client.ok<PersonAnswer>('GET', `/api/people/${MATE}`);
  expect(back.person.famc).toEqual(['F12']);
  await page.goto(`/tree/${ZOLTAN}`);
  await expect(card(page, MATE).first()).toBeAttached();
  if (!phone) {
    await expect(page.locator(`aside.panel a.chip[data-person="${MATE}"]`)).toBeAttached();
  }
});

test('a marriage date set on "Kapcsolatok módosítása"', async ({ page, site }, testInfo) => {
  const phone = testInfo.project.name === 'phone';
  const { member } = await signIn(site, page);
  await page.goto(`/person/${ISTVAN}/relations`);
  const row = page.locator('[data-relations] [data-row^="spouse:F10:"]');
  await expect(row.locator('[data-marriage]')).toHaveText(hu('rel.marriage.none'));
  await button(row, hu('rel.marriage.edit')).click();
  const editing = row.locator('[data-editing="marriage"]');
  await editing.locator('label', { hasText: hu('rel.marriage.yes') }).click();
  await editing.getByLabel(hu('edit.year'), { exact: true }).fill('2015');
  await editing.getByLabel(hu('edit.month'), { exact: true }).selectOption('6');
  await expect(editing).toContainText(hu('edit.date.shown', { date: '2015. június' }));
  await screenshot(page, testInfo, 'relations-marriage');
  await button(editing, hu('edit.save')).click();

  await expect(row.locator('[data-marriage]')).toHaveText(
    hu('rel.marriage.on', { date: '2015. június' }),
  );
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.relations'));
  const istvan = await member.client.ok<PersonAnswer>('GET', `/api/people/${ISTVAN}`);
  expect(istvan.families.find((family) => family.id === 'F10')).toMatchObject({
    married: true,
    marriage: { y: 2015, m: 6 },
  });
  // The person page says it under the spouse's chip.
  await page.goto(`/person/${ISTVAN}`);
  await expect(page.locator('a.chip[data-person="I31"]')).toContainText(
    hu('person.marriage', { date: '2015. június' }),
  );
  if (!phone) {
    await page.goto(`/tree/${ISTVAN}`);
    await expect(page.locator('aside.panel a.chip[data-person="I31"]')).toBeVisible();
  }
});

for (const [lang, size] of [
  ['hu', 'normal'],
  ['en', 'large'],
] as const satisfies readonly (readonly [Lang, TextSize])[]) {
  test(`the screens keep the comfort numbers (${lang}, ${size})`, async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(420_000);
    await signIn(site, page, lang, size);
    const say = sayIn(lang);
    const results: Record<string, unknown> = {};
    const audit = async (name: string, walk = true) => {
      await ready(page);
      await screenshot(page, testInfo, `${name}-${lang}-${size}`);
      const result = await auditScreen(page, `${name} ${lang} ${size}`, { maxStops: 80, walk });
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

    // The first step, for somebody whose parents are both recorded.
    await page.goto(`/person/${ZOLTAN}/add`);
    await expect(form(page).locator('[data-relation]')).toHaveCount(3);
    await expect(form(page).locator('[data-unavailable]')).toHaveCount(1);
    await audit('add-choose');

    // The form with three suggestions.
    await page.goto(`/person/${PIROSKA}/add/spouse`);
    await box(page, 'surname', say('edit.surname')).fill('Kovács');
    await box(page, 'given', say('edit.given')).fill('István');
    await expect(form(page).locator('.suggestions li')).toHaveCount(3);
    await audit('add-form');

    // The other parent of a child, with Mentés pressed too early.
    await page.goto(`/person/${LAJOS}/add/child`);
    await box(page, 'given', say('edit.given')).fill('Tivadar');
    await button(page, say('edit.save')).click();
    await expect(form(page).locator('[data-field="other"] .field-error')).toBeVisible();
    await audit('add-other-parent', false);

    // "Kapcsolatok módosítása" with a removal being asked about.
    await page.goto(`/person/${ZOLTAN}/relations`);
    await button(page.locator(`[data-row="child:F12:${MATE}"]`), say('rel.remove')).click();
    await audit('relations');

    save(testInfo, `add-relative-${lang}-${size}`, { window: page.viewportSize(), ...results });
  });
}
