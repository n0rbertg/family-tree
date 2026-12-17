// Every editing screen and state proved in a real
// browser against the real server (the small sample tree of invented
// people, and the 2,000-person tree where size matters), at 1280x800 and
// 390x844 (the two projects), at A and A+, in Hungarian and English; the
// editing walk-through; the forgiving behaviour (nothing typed is ever lost
// unasked).
//
// "Measured" is support/measure.ts (text of 18 px or more, contrast 7:1
// against what is really behind it, targets of 56 x 56 px with an accessible
// name and 8 px apart, a word beside every icon, nothing sticking out, a full
// Tab walk whose every stop is seen and shows its focus) and support/forms.ts
// (a visible label above every field that is also its name, every message
// tied to its field and announced, nothing scrolling sideways; with the
// phone's keyboard open, every field is seen whole and Tab ends on Mentés). Every
// page is watched for CSP violations, console errors and failed requests
// (support/app.ts): a test fails on any it did not provoke on purpose.
//
// Results: $E2E_OUT/measurements/edit-*.json, every measured screen in
// $E2E_OUT/screenshots/edit-*.
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Locator, Page, Request, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { OUT, expect, test, type Member, type Problems, type Site } from './support/app';
import { auditFields, walkWithKeyboardOpen } from './support/forms';
import { auditScreen } from './support/measure';
import { ORIGIN } from './support/settings';
import { pattern, text } from './support/texts';
import { pressUndo } from './support/undo';
import { HOME, card, focused, ready, signIn } from './support/walk';

// People of testdata/fixtures/small.ged (the same ids in the big tree).
/** Kovács János, 1939–†2010: the home person's father. */
const FATHER = 'I6';
/** Gyenes Margit: no dates at all. */
const NO_DATES = 'I15';
/** Gyurkó Lajos, 1908: three wives, a child with each. */
const LAJOS = 'I20';
/** Gyurkó Piroska, 1931: never married. */
const PIROSKA = 'I22';
/** Kovács Ildikó, 1965: raised her daughter Dóra alone. */
const ILDIKO = 'I27';
/** Kovács István, 1972. */
const ISTVAN = 'I29';
/** Kovács Dóra, 1990: no father recorded. */
const DORA = 'I30';
/** Kovács Máté, 2000: a son of the home person (Kovács Zoltán). */
const MATE = 'I37';
/** Szűcs Csenge, 1994: no parents recorded. */
const CSENGE = 'I38';
/** Kovács Zalán, 2023. */
const ZALAN = 'I41';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);
const hu = sayIn('hu');

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
const editForm = (page: Page) => page.locator('form.edit');
const addForm = (page: Page) => page.locator('form.add');
const anyForm = (page: Page) => page.locator('form.edit, form.add');
/** A box of a form by its label, inside the part named by data-field (the two dates share "Év"). */
const box = (page: Page, field: string, label: string) =>
  anyForm(page).locator(`[data-field="${field}"]`).getByLabel(label, { exact: true });
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const link = (scope: Page | Locator, name: string) =>
  scope.getByRole('link', { name, exact: true });
const savedBar = (page: Page) => page.locator('.saved');
const saveButton = (page: Page) => page.locator('[data-action="save"]');
const joinButton = (page: Page) => page.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ });

function save(folder: string, name: string, data: unknown): void {
  const file = join(OUT, folder, name);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}

/** A refusal the test causes on purpose: the browser notes its status in the console. */
function expectRefusal(problems: Problems, status: number, method: string, path: RegExp): void {
  const where = path.source;
  problems.allow(new RegExp(`^${status} ${method} https:\\/\\/[^/]+${where}$`));
  problems.allow(new RegExp(`status of ${status} \\([^)]*\\) \\[https:\\/\\/[^/]+${where}\\]$`));
}

async function openEdit(page: Page, id: string): Promise<void> {
  await page.goto(`/person/${id}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
}

async function openAdd(page: Page, id: string, relation: string | null): Promise<void> {
  await page.goto(`/person/${id}/add${relation === null ? '' : `/${relation}`}`);
  await expect(addForm(page)).toHaveAttribute('data-add', relation ?? 'choose');
}

/** The draft of this browser has been written (it is written as the typing goes). */
async function draftKept(page: Page, ending: string): Promise<void> {
  await expect
    .poll(() =>
      page.evaluate((end) => Object.keys(localStorage).some((key) => key.includes(end)), ending),
    )
    .toBe(true);
}

/** Forgets what earlier steps typed (it would come back as a draft). */
async function clearDrafts(page: Page): Promise<void> {
  if (!page.url().startsWith(ORIGIN)) return;
  await page.evaluate(() => {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith('ft.draft.')) localStorage.removeItem(key);
    }
  });
}

/** The tree's revision now, for changes made beside the browser. */
async function rev(member: Member): Promise<number> {
  return (await member.client.ok<{ rev: number }>('GET', '/api/tree')).rev;
}

/** Somebody else changes a person meanwhile (through the API, as another device would). */
async function changeElsewhere(member: Member, id: string, facts: Record<string, unknown>) {
  await member.client.ok('POST', `/api/people/${id}`, { rev: await rev(member), facts });
}

/**
 * The answers to "who is signed in" say the tree needs an administrator
 * (read-only): the server's own answer for this session, with that one
 * field changed (the browser's request is answered from it).
 */
async function treeNeedsAdmin(page: Page, member: Member): Promise<void> {
  await page.route('**/api/me', async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const me = await member.client.ok<{ tree: { state: string } }>('GET', '/api/me');
    me.tree.state = 'needs-admin';
    await route.fulfill({ status: 200, json: me, headers: { 'cache-control': 'no-store' } });
  });
}

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the
  // browser (as in the other specs; the side panel's person request is
  // allowed for every spec in support/app.ts).
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

// --- 1. every editing screen and state, measured -------------------------------------

interface Context {
  page: Page;
  site: Site;
  problems: Problems;
  member: Member;
  say: Say;
  lang: Lang;
  /** A child the editor added: theirs to delete. */
  own: string;
}

interface Screen {
  name: string;
  open: (c: Context) => Promise<void>;
  maxStops?: number;
  /** Goes on from the screen before (its draft, its saved change); others start without drafts. */
  follows?: boolean;
}

const SCREENS: Screen[] = [
  {
    // Somebody with nothing but a name: the empty form.
    name: 'edit-empty',
    open: ({ page }) => openEdit(page, NO_DATES),
  },
  {
    // A deceased man, every box filled in (the death's boxes are open).
    name: 'edit-filled',
    open: async ({ page, say }) => {
      await openEdit(page, FATHER);
      await box(page, 'marriedName', say('edit.marriedName')).fill('Kovács János István');
      await box(page, 'birth', say('edit.month')).selectOption('3');
      await box(page, 'birth', say('edit.day')).fill('14');
      await box(page, 'birthPlace', say('edit.birthPlace')).fill('Hódmezővásárhely');
      await box(page, 'death', say('edit.month')).selectOption('11');
      await box(page, 'deathPlace', say('edit.deathPlace')).fill('Szeged');
      await box(page, 'note', say('edit.note')).fill(
        'Asztalos volt Kecskeméten, három testvére közül a legidősebb.',
      );
      await expect(editForm(page).locator('[data-field="death"]')).toBeVisible();
    },
  },
  {
    // A living boy marked "Elhunyt": the death's part opens.
    name: 'edit-deceased-open',
    open: async ({ page, say }) => {
      await openEdit(page, ZALAN);
      await expect(editForm(page).locator('[data-field="death"]')).toHaveCount(0);
      await editForm(page)
        .locator('[data-field="living"] label', { hasText: say('edit.living.no') })
        .click();
      await expect(editForm(page).locator('[data-field="death"]')).toBeVisible();
    },
  },
  {
    // Mentés with an impossible year: the words beside the field and next to Mentés.
    name: 'edit-error',
    open: async ({ page, say }) => {
      await openEdit(page, FATHER);
      await box(page, 'birth', say('edit.year')).fill('19x9');
      await saveButton(page).click();
      await expect(editForm(page).locator('[data-field="birth"] .field-error')).toContainText(
        say('edit.error.badYear'),
      );
      await expect(box(page, 'birth', say('edit.year'))).toBeFocused();
    },
  },
  {
    name: 'add-choose',
    open: async ({ page }) => {
      await openAdd(page, HOME, null);
      await expect(addForm(page).locator('[data-relation]')).toHaveCount(3);
    },
  },
  { name: 'add-father', open: ({ page }) => openAdd(page, DORA, 'father') },
  { name: 'add-mother', open: ({ page }) => openAdd(page, CSENGE, 'mother') },
  { name: 'add-spouse', open: ({ page }) => openAdd(page, PIROSKA, 'spouse') },
  {
    // One family: "A másik szülő: Hegedűs Ágnes" with Módosítás.
    name: 'add-child',
    open: async ({ page }) => {
      await openAdd(page, HOME, 'child');
      await expect(addForm(page).locator('.other-line')).toBeVisible();
    },
  },
  {
    name: 'add-sibling',
    open: async ({ page }) => {
      await openAdd(page, HOME, 'sibling');
      await expect(addForm(page).locator('[data-note="sibling"]')).toBeVisible();
    },
  },
  {
    name: 'add-duplicates',
    open: async ({ page, say }) => {
      await openAdd(page, PIROSKA, 'spouse');
      await box(page, 'surname', say('edit.surname')).fill('Kovács');
      await box(page, 'given', say('edit.given')).fill('István');
      await expect(addForm(page).locator('.suggestions li')).toHaveCount(3);
    },
  },
  {
    // Three wives: "Ki a gyermek másik szülője?", Mentés pressed before the answer.
    name: 'add-other-parent',
    open: async ({ page, say }) => {
      await openAdd(page, LAJOS, 'child');
      await box(page, 'given', say('edit.given')).fill('Tivadar');
      await saveButton(page).click();
      await expect(addForm(page).locator('[data-field="other"] .field-error')).toHaveText(
        say('add.other.need'),
      );
    },
  },
  {
    // A spouse for a single mother: "Ő Kovács Dóra szülője is?"
    name: 'add-joins',
    open: async ({ page }) => {
      await openAdd(page, ILDIKO, 'spouse');
      await expect(addForm(page).locator('[data-field="joins"]')).toBeVisible();
    },
  },
  {
    name: 'delete-confirm',
    open: async ({ page, say, own }) => {
      await openEdit(page, own);
      await button(page, say('delete.button')).click();
      await expect(page.locator('[data-confirm="delete"]')).toBeVisible();
      await expect(page.locator('[data-confirm="delete"] .question')).toBeFocused();
    },
  },
  {
    name: 'remove-confirm',
    open: async ({ page, say }) => {
      await page.goto(`/person/${HOME}/relations`);
      const row = page.locator(`[data-relations] [data-row="child:F12:${MATE}"]`);
      await button(row, say('rel.remove')).click();
      await expect(row.locator('[data-confirm="remove"] .question')).toBeFocused();
    },
  },
  {
    // Somebody else saved the same person meanwhile: the 409 notice.
    name: 'stale-notice',
    open: async ({ page, say, member, problems }) => {
      expectRefusal(problems, 409, 'POST', /\/api\/people\/I6/);
      await openEdit(page, FATHER);
      await box(page, 'given', say('edit.given')).fill('Jenő');
      await changeElsewhere(member, FATHER, { birthPlace: 'Szentes' });
      await saveButton(page).click();
      await expect(editForm(page).locator('.stale')).toContainText(say('edit.stale'));
      await expect(box(page, 'birthPlace', say('edit.birthPlace'))).toHaveValue('Szentes');
    },
  },
  {
    // The connection fails: "Nem sikerült menteni. Semmi sem veszett el." and "Próbálja újra".
    name: 'failed-save',
    open: async ({ page, say, problems }) => {
      problems.allow(/^net::ERR_FAILED POST https:\/\/[^/]+\/api\/people\/I29$/);
      problems.allow(/Failed to load resource: net::ERR_FAILED/);
      await openEdit(page, ISTVAN);
      await box(page, 'birthPlace', say('edit.birthPlace')).fill('Kiskunfélegyháza');
      await page.route(`**/api/people/${ISTVAN}`, (route) =>
        route.request().method() === 'POST' ? route.abort('failed') : route.fallback(),
      );
      await saveButton(page).click();
      await expect(editForm(page).locator('[data-failure="network"]')).toHaveText(
        say('change.error.network'),
      );
      await expect(saveButton(page)).toHaveText(say('common.retry'));
      await expect(box(page, 'birthPlace', say('edit.birthPlace'))).toHaveValue('Kiskunfélegyháza');
      await page.unroute(`**/api/people/${ISTVAN}`);
    },
  },
  {
    // The same form after a reload: the text is offered back.
    name: 'draft-restored',
    follows: true,
    open: async ({ page, say }) => {
      await draftKept(page, `.edit.${ISTVAN}`);
      await page.reload();
      await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
      await expect(editForm(page).locator('[data-draft="restored"]')).toContainText(
        say('edit.draft.restored'),
      );
      await expect(box(page, 'birthPlace', say('edit.birthPlace'))).toHaveValue('Kiskunfélegyháza');
    },
  },
  {
    // Saved: the person page with "Mentve. · Visszavonás" and the last-change line.
    name: 'saved-person',
    follows: true,
    open: async ({ page, say, lang }) => {
      await saveButton(page).click();
      await expect(page).toHaveURL(new RegExp(`/person/${ISTVAN}$`));
      await expect(savedBar(page)).toContainText(
        say('saved.edited', { name: lang === 'hu' ? 'Kovács István' : 'István Kovács' }),
      );
      await expect(page.locator('p.change')).toContainText(
        say('person.lastChange', { who: say('person.lastChange.you'), when: '' }).trim(),
      );
      await expect(button(page.locator('p.change'), say('action.undo'))).toBeVisible();
    },
  },
  {
    // The tree, the bar still there; the panel's own last-change line on a wide screen.
    name: 'saved-tree',
    follows: true,
    open: async ({ page, say, lang }) => {
      await link(page, say('person.showTree')).first().click();
      await expect(focused(page)).toHaveAttribute('data-person', ISTVAN);
      await expect(savedBar(page)).toContainText(
        say('saved.edited', { name: lang === 'hu' ? 'Kovács István' : 'István Kovács' }),
      );
    },
    maxStops: 80,
  },
  {
    // The tree needs an administrator: the buttons give way to a sentence.
    name: 'read-only',
    open: async ({ page, say, member }) => {
      await treeNeedsAdmin(page, member);
      await page.goto(`/person/${HOME}`);
      await expect(page.locator('[data-read-only]').first()).toHaveText(say('edit.readOnly'));
      await expect(page.locator('[data-action="edit"]')).toHaveCount(0);
    },
  },
  {
    name: 'read-only-form',
    follows: true,
    open: async ({ page, say }) => {
      await page.goto(`/person/${HOME}/edit`);
      await expect(editForm(page).locator('[data-read-only]')).toContainText(say('edit.readOnly'));
      await expect(saveButton(page)).toHaveCount(0);
      await page.unroute('**/api/me');
    },
  },
];

const COMBINATIONS: [Lang, TextSize][] = [
  ['hu', 'normal'],
  ['hu', 'large'],
  ['en', 'normal'],
  ['en', 'large'],
];

test.describe('every editing screen and state, measured', () => {
  test.use({ tree: 'small' });
  for (const [lang, size] of COMBINATIONS) {
    const tag = `${lang}-${size === 'normal' ? 'a' : 'aplus'}`;
    test(tag, async ({ page, site, problems }, testInfo) => {
      test.setTimeout(1_500_000);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      const { member } = await signIn(site, page, lang, size);
      const say = sayIn(lang);
      // A child the editor adds: the delete button is theirs for a day.
      const added = await member.client.ok<{ person: string }>(
        'POST',
        `/api/people/${MATE}/relatives`,
        { rev: await rev(member), relation: 'child', new: { given: 'Boróka', surname: 'Kovács' } },
      );
      const context: Context = { page, site, problems, member, say, lang, own: added.person };
      const results: Record<string, unknown>[] = [];
      for (const screen of SCREENS) {
        await test.step(screen.name, async () => {
          if (!screen.follows) await clearDrafts(page);
          await screen.open(context);
          await expect(page.locator('html')).toHaveAttribute('lang', lang);
          await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
          await ready(page);
          await page.screenshot({
            path: join(
              OUT,
              'screenshots',
              `edit-${screen.name}-${tag}.${testInfo.project.name}.png`,
            ),
            scale: 'css',
            animations: 'disabled',
          });
          const fields = await page.evaluate(auditFields);
          const audit = await auditScreen(page, screen.name, { maxStops: screen.maxStops ?? 90 });
          const problemsFound = [...audit.problems, ...fields.problems];
          results.push({
            screen: screen.name,
            smallestTextPx: audit.inspection.smallestTextPx,
            smallestTarget: audit.inspection.smallestTarget,
            lowestContrast: audit.page.lowestContrast,
            smallestGap: audit.page.smallestGap,
            texts: audit.page.texts,
            targets: audit.page.targets,
            fields: fields.fields,
            messages: fields.messages,
            tabStops: audit.walk.stops,
            tabWalkCapped: audit.walk.capped,
            problems: problemsFound,
          });
          expect.soft(problemsFound, `${screen.name} ${tag}`).toEqual([]);
          expect.soft(audit.walk.stops, `${screen.name}: the Tab walk`).toBeGreaterThan(2);
        });
      }
      save('measurements', `edit-${tag}.${testInfo.project.name}.json`, {
        lang,
        size,
        window: page.viewportSize(),
        screens: results,
      });
    });
  }
});

// --- the phone's keyboard open: a 390 x 420 window -------------------------------------

test.describe('with the phone keyboard open (390 x 420)', () => {
  test.use({ tree: 'small' });
  for (const size of ['normal', 'large'] as const) {
    test(`every field is seen whole and Tab ends on Mentés (${size})`, async ({
      page,
      site,
    }, testInfo) => {
      test.skip(!isPhone(testInfo), 'a phone');
      test.setTimeout(300_000);
      await signIn(site, page, 'hu', size);
      await page.setViewportSize({ width: 390, height: 420 });
      const results: Record<string, unknown> = {};
      for (const [name, open] of [
        ['edit', () => openEdit(page, FATHER)],
        ['add-father', () => openAdd(page, DORA, 'father')],
        ['add-child', () => openAdd(page, LAJOS, 'child')],
      ] as const) {
        await open();
        await ready(page);
        const walk = await walkWithKeyboardOpen(page, 80);
        results[name] = walk;
        expect.soft(walk.problems, `${name} (${size})`).toEqual([]);
        expect.soft(walk.stops, `${name}: Tab reached Mentés`).toBeGreaterThan(5);
        const atSave = await page.evaluate(
          () => document.activeElement?.getAttribute('data-action') === 'save',
        );
        expect.soft(atSave, `${name}: the walk ended on Mentés`).toBe(true);
        await page.screenshot({
          path: join(OUT, 'screenshots', `edit-keyboard-${name}-${size}.phone.png`),
          scale: 'css',
        });
      }
      save('measurements', `edit-keyboard-${size}.phone.json`, results);
    });
  }
});

// --- 2. the editing walk-through ----------------------------------------------------------

test.describe('the editing walk-through', () => {
  test.use({ tree: 'small' });
  for (const lang of ['hu', 'en'] as const) {
    test(`invite, add a parent, fix a typo, undo, switch language, reload (${lang})`, async ({
      page,
      site,
    }, testInfo) => {
      test.setTimeout(300_000);
      const phone = isPhone(testInfo);
      const say = sayIn(lang);
      const other: Lang = lang === 'hu' ? 'en' : 'hu';
      const later = sayIn(other);
      const admin = await site.bootstrapAdmin();
      const { account, invite } = await site.createAccount(admin, {
        name: 'Kovács Dóra',
        person: DORA,
        lang,
        textSize: 'normal',
      });

      // Open the invite: one big bilingual button, then the tree on herself.
      await page.goto(invite.link);
      await joinButton(page).click();
      await expect(page).toHaveURL(`${ORIGIN}/`);
      await expect(focused(page)).toHaveAttribute('data-person', DORA);
      await expect(page.locator('html')).toHaveAttribute('lang', lang);

      // Add a parent through the dashed card: her father.
      await page.locator('.tree[data-focus] .ghost[data-ghost="father"]').click();
      await expect(page).toHaveURL(new RegExp(`/person/${DORA}/add/father$`));
      await expect(box(page, 'surname', say('edit.surname'))).toHaveValue('Kovács');
      // Typed without the accent: three Kovács Istváns of the tree are offered.
      await box(page, 'given', say('edit.given')).pressSequentially('Istvan');
      const cards = addForm(page).locator('.suggestions li');
      await expect(addForm(page).locator('.suggestions h2')).toHaveText(say('add.dup.title'));
      await expect(cards).toHaveCount(3);
      // None of them is he.
      for (let left = 3; left > 0; left -= 1) {
        await button(cards.first(), say('add.dup.no')).click();
        await expect(cards).toHaveCount(left - 1);
      }
      await box(page, 'birth', say('edit.year')).fill('1963');
      await saveButton(page).click();
      await expect(page).toHaveURL(/\/tree\/I\d+$/);
      const father = new URL(page.url()).pathname.split('/').pop() ?? '';
      const typo = lang === 'hu' ? 'Kovács Istvan' : 'Istvan Kovács';
      const right = lang === 'hu' ? 'Kovács István' : 'István Kovács';
      await expect(focused(page)).toHaveAttribute('data-person', father);
      await expect(savedBar(page)).toContainText(say('saved.added', { name: typo }));
      await expect(card(page, DORA).first()).toBeVisible();

      // The typo: "Istvan" becomes "István" on the form of the person.
      if (phone) {
        await page.locator('a.peek').click();
        await expect(page.getByRole('heading', { level: 1, name: typo })).toBeVisible();
      }
      await page.locator('[data-action="edit"]').first().click();
      await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
      await box(page, 'given', say('edit.given')).fill('István');
      await expect(editForm(page).locator('.preview-name')).toHaveText(right);
      await saveButton(page).click();
      await expect(editForm(page)).toHaveCount(0);
      await expect(savedBar(page)).toContainText(pattern(lang, 'saved.edited'));
      if (phone) await expect(page.getByRole('heading', { level: 1, name: right })).toBeVisible();
      else await expect(focused(page)).toContainText('István');

      // Visszavonás: the name is as it was.
      await pressUndo(page, button(savedBar(page), say('action.undo')), { lang });
      await expect(savedBar(page)).toContainText(say('saved.undone'));
      if (phone) {
        await expect(page.getByRole('heading', { level: 1, name: typo })).toBeVisible();
        await link(page, say('person.close')).click();
      }
      await expect(focused(page)).toHaveAttribute('data-person', father);
      await expect(focused(page)).toContainText('Istvan');

      // The other language, then a reload.
      await page.getByRole('button', { name: other === 'en' ? 'English' : 'Magyar' }).click();
      await expect(page.locator('html')).toHaveAttribute('lang', other);
      await expect.poll(async () => (await site.account(admin, account.id)).lang).toBe(other);
      await page.reload();
      await expect(page.locator('html')).toHaveAttribute('lang', other);
      await expect(page).toHaveURL(new RegExp(`/tree/${father}$`));
      await expect(focused(page)).toHaveAttribute('data-person', father);
      await expect(focused(page)).toContainText('Istvan');
      await expect(card(page, DORA).first()).toBeVisible();
      // The last change: hers, today; an undo cannot itself be undone.
      const line = phone
        ? (await page.locator('a.peek').click(), page.locator('main p.change'))
        : page.locator('aside.panel p.change');
      const today = later('person.lastChange', { who: later('person.lastChange.you'), when: '' });
      await expect(line).toContainText(today.trim());
      await expect(line).toContainText(/\d{1,2}:\d\d/);
      await expect(button(line, later('action.undo'))).toHaveCount(0);
      await ready(page);
      await page.screenshot({
        path: join(OUT, 'screenshots', `edit-walkthrough-${lang}.${testInfo.project.name}.png`),
        scale: 'css',
        animations: 'disabled',
      });
      // The server agrees.
      const him = await admin.client.ok<{ person: { given: string; surname: string } }>(
        'GET',
        `/api/people/${father}`,
      );
      expect(him.person).toMatchObject({ given: 'Istvan', surname: 'Kovács' });
    });
  }
});

// --- 3. behaviour ---------------------------------------------------------------------------

test.describe('nothing typed is lost unasked', () => {
  test.use({ tree: 'small' });

  test("the browser's Back from a half-filled form keeps the text and offers it again", async ({
    page,
    site,
  }) => {
    await signIn(site, page);
    await page.goto(`/person/${DORA}`);
    await link(page, hu('action.addRelative')).first().click();
    await link(page, hu('add.relation.father')).click();
    await expect(page).toHaveURL(new RegExp(`/person/${DORA}/add/father$`));
    await box(page, 'given', hu('edit.given')).fill('Ferenc');
    await box(page, 'birth', hu('edit.year')).fill('1962');
    await draftKept(page, `.add-father.${DORA}`);

    // Back: the page the form was opened from, without a question in the way.
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
    await expect(addForm(page)).toHaveCount(0);
    // Forward: the form with everything in it.
    await page.goForward();
    await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Ferenc');
    await expect(box(page, 'birth', hu('edit.year'))).toHaveValue('1962');
    await expect(addForm(page).locator('[data-draft="restored"]')).toBeVisible();
    // And again from the button, as somebody would come back to it.
    await page.goBack();
    await link(page, hu('action.addRelative')).first().click();
    await link(page, hu('add.relation.father')).click();
    await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Ferenc');

    // The edit form the same way.
    await page.goto(`/person/${FATHER}`);
    await page.locator('[data-action="edit"]').first().click();
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await box(page, 'note', hu('edit.note')).fill('Asztalos volt.');
    await draftKept(page, `.edit.${FATHER}`);
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await page.locator('[data-action="edit"]').first().click();
    await expect(box(page, 'note', hu('edit.note'))).toHaveValue('Asztalos volt.');
    await expect(editForm(page).locator('[data-draft="restored"]')).toBeVisible();
  });

  test('a double press on Mentés makes one change', async ({ page, site }) => {
    const { member } = await signIn(site, page);
    const posts: string[] = [];
    page.on('request', (request: Request) => {
      if (request.method() === 'POST' && /\/api\/(people|families|undo)/.test(request.url())) {
        posts.push(new URL(request.url()).pathname);
      }
    });

    // The edit form: a double click, as an unsteady hand does.
    await openEdit(page, FATHER);
    await box(page, 'given', hu('edit.given')).fill('Jenő');
    await saveButton(page).dblclick();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await page.waitForLoadState('networkidle');
    expect(posts).toEqual([`/api/people/${FATHER}`]);

    // A slow answer, and three presses while it is on its way.
    await page.route('**/api/people/*/relatives', async (route) => {
      await new Promise((done) => setTimeout(done, 1500));
      await route.fallback();
    });
    const before = (await member.client.ok<{ persons: unknown[] }>('GET', '/api/tree')).persons
      .length;
    await openAdd(page, DORA, 'father');
    await box(page, 'given', hu('edit.given')).fill('Ferenc');
    posts.length = 0;
    await saveButton(page).click();
    await expect(saveButton(page)).toHaveText(hu('edit.saving'));
    await saveButton(page).click({ force: true });
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    await page.waitForLoadState('networkidle');
    expect(posts).toEqual([`/api/people/${DORA}/relatives`]);
    const after = (await member.client.ok<{ persons: unknown[] }>('GET', '/api/tree')).persons
      .length;
    expect(after).toBe(before + 1);
  });

  test('two tabs on the same person: the second save is told, keeps its text, and goes through', async ({
    page,
    site,
    problems,
  }) => {
    expectRefusal(problems, 409, 'POST', /\/api\/people\/I6/);
    const { member } = await signIn(site, page);
    const second = await page.context().newPage();
    await openEdit(page, FATHER);
    await openEdit(second, FATHER);

    await box(page, 'given', hu('edit.given')).fill('Jenő');
    await draftKept(page, `.edit.${FATHER}`);
    await box(second, 'birthPlace', hu('edit.birthPlace')).fill('Szeged');
    await saveButton(second).click();
    await expect(second).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await expect(savedBar(second)).toContainText(pattern('hu', 'saved.edited'));

    // The first tab is reloaded before it saves: its text is still there.
    await page.reload();
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    const offer = editForm(page).locator('[data-draft="older"]');
    if ((await offer.count()) > 0) await button(offer, hu('edit.draft.useMine')).click();
    await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Jenő');
    await expect(box(page, 'birthPlace', hu('edit.birthPlace'))).toHaveValue('Szeged');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));

    // Both open again, the first saves, the second is told what changed.
    await openEdit(page, FATHER);
    await openEdit(second, FATHER);
    await box(page, 'note', hu('edit.note')).fill('Asztalos volt.');
    await box(second, 'deathPlace', hu('edit.deathPlace')).fill('Szentes');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await saveButton(second).click();
    const notice = editForm(second).locator('.stale');
    await expect(notice).toContainText(hu('edit.stale'));
    await expect(notice).toContainText(hu('edit.stale.parts.one', { parts: hu('edit.part.note') }));
    await expect(box(second, 'deathPlace', hu('edit.deathPlace'))).toHaveValue('Szentes');
    await expect(box(second, 'note', hu('edit.note'))).toHaveValue('Asztalos volt.');
    await saveButton(second).click();
    await expect(second).toHaveURL(new RegExp(`/person/${FATHER}$`));
    const now = await member.client.ok<{
      person: { given: string; birthPlace: string; deathPlace: string; note: string };
    }>('GET', `/api/people/${FATHER}`);
    expect(now.person).toMatchObject({
      given: 'Jenő',
      birthPlace: 'Szeged',
      deathPlace: 'Szentes',
      note: 'Asztalos volt.',
    });
  });

  test('a session that ends in the middle of a form: a new invite brings the form back with the text', async ({
    page,
    site,
    problems,
  }) => {
    problems.allow(/\b401\b.*\/api\//);
    problems.allow(/status of 401/);
    const { admin, member } = await signIn(site, page);
    await openEdit(page, FATHER);
    await box(page, 'given', hu('edit.given')).fill('Jenő');
    await box(page, 'note', hu('edit.note')).fill('Asztalos volt Kecskeméten.');
    await draftKept(page, `.edit.${FATHER}`);
    // The device is signed out elsewhere (the same session, ended there).
    await member.client.ok('POST', '/api/signout');
    await saveButton(page).click();
    await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();

    const invite = await site.newInvite(admin, member.account.id);
    await page.goto(invite.link);
    await joinButton(page).click();
    await expect(page).toHaveURL(`${ORIGIN}/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Jenő');
    await expect(box(page, 'note', hu('edit.note'))).toHaveValue('Asztalos volt Kecskeméten.');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${FATHER}$`));
    await expect(
      page.getByRole('heading', { level: 1, name: 'Kovács Jenő', exact: true }),
    ).toBeVisible();
  });

  test('a failed save keeps everything, and the tree read-only says so', async ({
    page,
    site,
    problems,
  }) => {
    expectRefusal(problems, 503, 'POST', /\/api\/people\/I6/);
    await signIn(site, page);
    await openEdit(page, FATHER);
    await box(page, 'given', hu('edit.given')).fill('Jenő');
    // The server says the tree needs an administrator (as it would after a bad file).
    await page.route(`**/api/people/${FATHER}`, (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({ status: 503, json: { error: { code: 'needs-admin' } } })
        : route.fallback(),
    );
    await saveButton(page).click();
    await expect(editForm(page).locator('[data-failure="needs-admin"]')).toHaveText(
      hu('change.error.needsAdmin'),
    );
    await expect(box(page, 'given', hu('edit.given'))).toHaveValue('Jenő');
    await expect(saveButton(page)).toHaveCount(0);
    await expect(editForm(page).locator('[data-read-only]')).toBeVisible();
  });
});

test.describe('names and notes of every kind', () => {
  test.use({ tree: 'small' });

  test('long Hungarian names, a 2,000-character note, and <, &, quotes', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    const { member } = await signIn(site, page, 'hu', 'large');
    const sentence = 'Nagyapám a Hódmezővásárhelyi Református Ótemplom harangozója volt. ';
    const note = sentence.repeat(Math.ceil(2000 / sentence.length)).slice(0, 2000);
    expect(note).toHaveLength(2000);

    await openEdit(page, ZALAN);
    await box(page, 'surname', hu('edit.surname')).fill('Szentgyörgyvölgyi-Nagy-Kisbaconi');
    await box(page, 'given', hu('edit.given')).fill('Zalán Bendegúz Maximilián Kristóf');
    await box(page, 'marriedName', hu('edit.marriedName')).fill(
      'Hódmezővásárhelyi-Kiskunfélegyházi Bendegúzné',
    );
    await box(page, 'note', hu('edit.note')).fill(note);
    await ready(page);
    const fields = await page.evaluate(auditFields);
    const audit = await auditScreen(page, 'long-names', { maxStops: 80 });
    expect.soft([...audit.problems, ...fields.problems], 'long names on the form').toEqual([]);
    await page.screenshot({
      path: join(OUT, 'screenshots', `edit-long-names.${testInfo.project.name}.png`),
      scale: 'css',
    });
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${ZALAN}$`));
    const name = 'Szentgyörgyvölgyi-Nagy-Kisbaconi Zalán Bendegúz Maximilián Kristóf';
    await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible();
    await expect(page.locator('.note-text')).toHaveText(note.trim());
    await ready(page);
    const pageAudit = await auditScreen(page, 'long-names-person', { maxStops: 80 });
    expect.soft(pageAudit.problems, 'long names on the person page').toEqual([]);
    const stored = await member.client.ok<{ person: { note: string; given: string } }>(
      'GET',
      `/api/people/${ZALAN}`,
    );
    expect(stored.person.note).toBe(note.trim());

    // Signs that mean something in a page: shown as they are, nothing made of them.
    // (A slash is no letter of a GEDCOM name: the server writes a space for it.)
    const odd = `Béla "Öcsi" <b>&amp;<b> 'Tóth' & <script>`;
    await openEdit(page, ZALAN);
    await box(page, 'given', hu('edit.given')).fill(odd);
    await box(page, 'note', hu('edit.note')).fill('<img src=x onerror=alert(1)> & "idézet"');
    await saveButton(page).click();
    await expect(page).toHaveURL(new RegExp(`/person/${ZALAN}$`));
    await expect(page.locator('main h1')).toContainText(odd, { useInnerText: false });
    await expect(page.locator('main h1 b, main h1 script, main img[src="x"]')).toHaveCount(0);
    await expect(page.locator('.note-text')).toHaveText('<img src=x onerror=alert(1)> & "idézet"');
    // In the tree, and offered among the duplicates of a new relative.
    await link(page, hu('person.showTree')).first().click();
    await expect(card(page, ZALAN).first()).toContainText('Öcsi');
    await openAdd(page, PIROSKA, 'spouse');
    await box(page, 'surname', hu('edit.surname')).fill('Szentgyörgyvölgyi');
    await box(page, 'given', hu('edit.given')).fill('Béla "Öcsi');
    await expect(addForm(page).locator(`[data-suggestion="${ZALAN}"]`)).toContainText('<b>');
    // A new relative with such a name.
    await box(page, 'given', hu('edit.given')).fill('Ödön & <i>Társa<i>');
    await saveButton(page).click();
    await expect(page).toHaveURL(/\/tree\/I\d+$/);
    await expect(savedBar(page)).toContainText('Ödön & <i>Társa<i>');
    await expect(page.locator('.saved i')).toHaveCount(0);
  });
});

test.describe('the 2,000-person tree', () => {
  test.use({ tree: 'big' });

  test('duplicate cards appear within 200 ms of typing at 4x CPU throttle', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(300_000);
    await signIn(site, page);
    await openAdd(page, PIROSKA, 'spouse');
    await box(page, 'surname', hu('edit.surname')).fill('Kovács');
    await ready(page);
    const given = box(page, 'given', hu('edit.given'));
    await given.focus();
    // Every key: from the key press to the first frame that shows its cards.
    await page.evaluate(() => {
      const state = window as unknown as { __typed: number[]; __down: number | null };
      state.__typed = [];
      state.__down = null;
      const input = document.activeElement as HTMLInputElement;
      input.addEventListener('keydown', () => (state.__down = performance.now()), true);
      input.addEventListener('input', () => {
        const down = state.__down;
        if (down === null) return;
        // The cards are in the page once the frame after the input is drawn.
        requestAnimationFrame(() => {
          state.__typed.push(performance.now() - down);
          state.__down = null;
        });
      });
    });
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 });
    const rounds: number[][] = [];
    for (let round = 0; round < 3; round += 1) {
      await given.fill('');
      await page.evaluate(() => {
        (window as unknown as { __typed: number[] }).__typed = [];
      });
      await given.pressSequentially('István', { delay: 250 });
      await expect(addForm(page).locator('.suggestions li').first()).toBeVisible();
      rounds.push(await page.evaluate(() => (window as unknown as { __typed: number[] }).__typed));
    }
    await cdp.send('Emulation.setCPUThrottlingRate', { rate: 1 });
    const cards = await addForm(page).locator('.suggestions li').count();
    // From the second letter on, the cards are being worked out.
    const timed = rounds.flatMap((times) => times.slice(1));
    const worst = Math.max(...timed);
    save('measurements', `edit-duplicates-big.${testInfo.project.name}.json`, {
      throttle: 4,
      rounds,
      worstMs: Math.round(worst),
      medianMs: Math.round([...timed].sort((a, b) => a - b)[Math.floor(timed.length / 2)] ?? 0),
      cards,
    });
    console.log(
      `duplicate cards, 2,000 people, 4x throttle: worst ${Math.round(worst)} ms`,
      rounds,
    );
    expect(cards).toBe(3);
    expect(worst, 'from a key press to its cards on the screen').toBeLessThan(200);
  });
});
