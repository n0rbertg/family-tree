// "Visszavonás" asks first (a press by mistake right after adding a parent
// would take the new person away at once, and an undo cannot itself be
// undone). In a real browser against the real server, in both
// windows:
//
//   - the bar after adding a father: the question names him; "Nem, maradjon
//     így" leaves him in the tree (read back from the server) and the bar in
//     place; asked again, "Igen, visszavonom" takes him off on the server;
//   - the "Utolsó módosítás" line after an edit: the same, with Escape too;
//   - Enter held down on "Visszavonás" and a double click on it do not undo,
//     and neither does a press of "Igen" at once after the dialog came up;
//   - where "Visszavonás" comes up after a save, against where Mentés was
//     (a second click at the same spot must not reach it);
//   - the dialog measured (support/measure.ts) at A and A+, in Hungarian and
//     English: text, contrast, targets, gaps, names, the Tab walk, and the
//     focus given back.
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts).
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang } from '../src/lib/i18n';
import { OUT, expect, screenshot, test, type Member } from './support/app';
import { auditScreen } from './support/measure';
import { pattern, text } from './support/texts';
import { answerUndo, askUndo, pressUndo, undoDialog, undoNo } from './support/undo';
import { focused, ready, signIn } from './support/walk';

/** Kovács Dóra, 1990: her mother Kovács Ildikó (I27) raised her alone; no father recorded. */
const DORA = 'I30';
/** Gyurkó Piroska, 1931: never married. */
const PIROSKA = 'I22';
/** Szentgyörgyvölgyi-Nagy Maximilián Benedek, 1931–1998. */
const MAXIMILIAN = 'I17';
/** Kovács Zoltán, his wife Hegedűs Ágnes (I34) and their son Kovács Máté (family F12). */
const ZOLTAN = 'I28';
const MATE = 'I37';
/** Hegedűs Ágnes, Zoltán's wife: no parents recorded. */
const AGNES = 'I34';

/** A name as the page puts it into a sentence: set apart for the bidirectional algorithm. */
const iso = (name: string) => `⁨${name}⁩`;

const savedBar = (page: Page) => page.locator('.saved');
const barUndo = (page: Page, lang: Lang = 'hu') =>
  savedBar(page).getByRole('button', { name: text(lang, 'action.undo'), exact: true });
const lineUndo = (page: Page) => page.locator('p.change [data-undo]');
const addForm = (page: Page) => page.locator('form.add');
const editForm = (page: Page) => page.locator('form.edit');
const saveButton = (page: Page) => page.locator('[data-action="save"]');

interface PersonAnswer {
  person: { note: string; famc: string[] };
  relatives: { parents: { id: string }[] };
}

const personOf = (member: Member, id: string) =>
  member.client.ok<PersonAnswer>('GET', `/api/people/${id}`);

function save(testInfo: TestInfo, name: string, data: unknown): void {
  const folder = join(OUT, 'measurements');
  mkdirSync(folder, { recursive: true });
  writeFileSync(
    join(folder, `${name}.${testInfo.project.name}.json`),
    `${JSON.stringify(data, null, 2)}\n`,
  );
}

/** Counts the undos the page sends. */
function countUndos(page: Page): { sent: number } {
  const seen = { sent: 0 };
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/undo') {
      seen.sent += 1;
    }
  });
  return seen;
}

/**
 * A father through the dashed card of the tree (Dóra's, unless told
 * otherwise; the surname comes pre-filled); his id.
 */
async function addFather(
  page: Page,
  lang: Lang = 'hu',
  child = DORA,
  name = { hu: 'Kovács Ferenc', en: 'Ferenc Kovács' },
): Promise<string> {
  await page.goto(`/tree/${child}`);
  await expect(focused(page)).toHaveAttribute('data-person', child);
  await page.locator('.tree[data-focus] .ghost[data-ghost="father"]').click();
  await expect(addForm(page)).toBeVisible();
  await addForm(page)
    .locator('[data-field="given"]')
    .getByLabel(text(lang, 'edit.given'), { exact: true })
    .fill('Ferenc');
  await saveButton(page).click();
  await expect(page).not.toHaveURL(/\/add\//);
  await expect(savedBar(page)).toContainText(text(lang, 'saved.added', { name: name[lang] }));
  return new URL(page.url()).pathname.split('/').pop() ?? '';
}

/** A note for Dóra on the edit form; the person page then shows the bar and the line. */
async function saveNote(page: Page, note: string, lang: Lang = 'hu'): Promise<void> {
  await page.goto(`/person/${DORA}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  await editForm(page).locator('[data-field="note"] textarea').fill(note);
  await saveButton(page).click();
  await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
  await expect(savedBar(page)).toContainText(pattern(lang, 'saved.edited'));
  await expect(barUndo(page, lang)).toBeVisible();
}

test.use({ tree: 'small' });

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the browser.
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/,
  );
});

test('the bar after adding a father: "Nem" keeps him, "Igen" takes him off', async ({
  page,
  site,
}, testInfo) => {
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  const added = await addFather(page);
  expect(added).not.toBe(DORA);

  // The question says who goes, and that there is no way back from it.
  const dialog = await askUndo(page, barUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('hu', 'undo.confirm.added', { name: iso('Kovács Ferenc') }),
  );
  await expect(dialog).toContainText(text('hu', 'undo.confirm.after'));
  await expect(dialog).toHaveAccessibleDescription(
    `${text('hu', 'undo.confirm.added', { name: iso('Kovács Ferenc') })} ${text('hu', 'undo.confirm.after')}`,
  );
  // The safe answer first, in reading order as on the screen.
  const answers = dialog.getByRole('button');
  await expect(answers).toHaveText([text('hu', 'undo.confirm.no'), text('hu', 'undo.confirm.yes')]);
  // The rest of the page is out of reach: a press on "Visszavonás" behind
  // reaches the dialog's backdrop, not the button.
  const behind = await page.evaluate(() => {
    const bar = document.querySelector('.saved button')!;
    const box = bar.getBoundingClientRect();
    return document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) === bar;
  });
  expect(behind).toBe(false);
  await ready(page);
  await screenshot(page, testInfo, 'undo-confirm-added');

  // "Nem, maradjon így": nothing sent, he is still there, the bar too.
  await undoNo(page).click();
  await expect(undoDialog(page)).toHaveCount(0);
  await expect(barUndo(page)).toBeFocused();
  await expect(savedBar(page)).toContainText(text('hu', 'saved.added', { name: 'Kovács Ferenc' }));
  expect(undos.sent).toBe(0);
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(200);
  expect((await personOf(member, DORA)).relatives.parents.map((p) => p.id)).toContain(added);

  // Asked again, "Igen, visszavonom": he is gone on the server too.
  await pressUndo(page, barUndo(page));
  await expect(savedBar(page)).toContainText(text('hu', 'saved.undone'));
  await expect(page).toHaveURL(new RegExp(`/tree/${DORA}$`));
  expect(undos.sent).toBe(1);
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(404);
});

test('the "Utolsó módosítás" line after an edit: Escape and "Nem" keep it, "Igen" takes it back', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  await saveNote(page, 'Próba megjegyzés.');
  // After a reload only the line is left: the sentence comes from the change's own kind.
  await page.reload();
  await expect(savedBar(page)).toHaveCount(0);
  await expect(lineUndo(page)).toBeVisible();

  const dialog = await askUndo(page, lineUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('hu', 'undo.confirm.edited', { name: iso('Kovács Dóra') }),
  );
  // Escape closes the question only (on a phone the sheet behind stays).
  await page.keyboard.press('Escape');
  await expect(undoDialog(page)).toHaveCount(0);
  await expect(lineUndo(page)).toBeFocused();
  await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));

  await askUndo(page, lineUndo(page), { keyboard: true });
  await answerUndo(page, { answer: 'no', keyboard: true });
  await expect(lineUndo(page)).toBeFocused();
  expect(undos.sent).toBe(0);
  expect((await personOf(member, DORA)).person.note).toBe('Próba megjegyzés.');

  await pressUndo(page, lineUndo(page));
  await expect(savedBar(page).locator('[data-saved-words]')).toHaveText(text('hu', 'saved.undone'));
  expect(undos.sent).toBe(1);
  expect((await personOf(member, DORA)).person.note).toBe('');
});

test('the line of the father just added says he goes, in English too', async ({ page, site }) => {
  const { member } = await signIn(site, page, 'en');
  const added = await addFather(page, 'en');
  // On his own page, after a reload: the server says the change added him.
  await page.goto(`/person/${added}`);
  await expect(savedBar(page)).toHaveCount(0);
  const dialog = await askUndo(page, lineUndo(page), { lang: 'en' });
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('en', 'undo.confirm.added', { name: iso('Ferenc Kovács') }),
  );
  await answerUndo(page, { lang: 'en', answer: 'no' });
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(200);
  // A spouse for Gyurkó Piroska (never married): her own record gets the new
  // family, so her line shows the change, which did not add her but him.
  const tree = await member.client.ok<{ rev: number }>('GET', '/api/tree');
  await member.client.ok('POST', `/api/people/${PIROSKA}/relatives`, {
    rev: tree.rev,
    relation: 'spouse',
    new: { given: 'Lajos', surname: 'Fekete', sex: 'M' },
  });
  await page.goto(`/person/${PIROSKA}`);
  await askUndo(page, lineUndo(page), { lang: 'en' });
  await expect(undoDialog(page).locator('[data-undo-what]')).toHaveText(
    text('en', 'undo.confirm.addedTo', { name: iso('Lajos Fekete'), other: iso('Piroska Gyurkó') }),
  );
  await answerUndo(page, { lang: 'en', answer: 'no' });
});

test('a new father, after a reload: the child’s line names him, and he goes', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  // Hegedűs Ágnes has no parents: her father comes in a new family, so her
  // own record changes and her page shows the change.
  const added = await addFather(page, 'hu', AGNES, { hu: 'Hegedűs Ferenc', en: '' });
  // Another device, or after a reload: no bar, only Ágnes's own line.
  await page.goto(`/person/${AGNES}`);
  await expect(savedBar(page)).toHaveCount(0);
  const dialog = await askUndo(page, lineUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('hu', 'undo.confirm.addedTo', {
      name: iso('Hegedűs Ferenc'),
      other: iso('Hegedűs Ágnes'),
    }),
  );
  await expect(dialog).toContainText(text('hu', 'undo.confirm.after'));
  await answerUndo(page, { answer: 'no' });
  expect(undos.sent).toBe(0);
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(200);
  // "Igen": he is gone, Ágnes stays.
  await pressUndo(page, lineUndo(page));
  await expect(savedBar(page)).toContainText(text('hu', 'saved.undone'));
  expect((await member.client.get(`/api/people/${added}`)).status).toBe(404);
  expect((await member.client.get(`/api/people/${AGNES}`)).status).toBe(200);
});

test('a person linked, not added: neither line says anybody goes', async ({ page, site }) => {
  const { member } = await signIn(site, page);
  const tree = await member.client.ok<{ rev: number }>('GET', '/api/tree');
  await member.client.ok('POST', `/api/people/${PIROSKA}/relatives`, {
    rev: tree.rev,
    relation: 'spouse',
    existing: MAXIMILIAN,
  });
  const maximilian = iso('Szentgyörgyvölgyi-Nagy Maximilián Benedek');
  await page.goto(`/person/${MAXIMILIAN}`);
  let dialog = await askUndo(page, lineUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('hu', 'undo.confirm.linked', { name: maximilian }),
  );
  await expect(dialog).toContainText(text('hu', 'undo.confirm.after.linked'));
  await answerUndo(page, { answer: 'no' });
  await page.goto(`/person/${PIROSKA}`);
  dialog = await askUndo(page, lineUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    text('hu', 'undo.confirm.linkedTo', { name: maximilian, other: iso('Gyurkó Piroska') }),
  );
  await answerUndo(page, { answer: 'no' });
});

test('a relationship removed: the bar and the line say who comes back to whom', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  await page.goto(`/person/${ZOLTAN}/relations`);
  const row = page.locator(`[data-relations] [data-row="child:F12:${MATE}"]`);
  await row.getByRole('button', { name: text('hu', 'rel.remove'), exact: true }).click();
  await row
    .locator('[data-confirm="remove"]')
    .getByRole('button', { name: text('hu', 'rel.remove.confirm'), exact: true })
    .click();
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.relations'));
  const back = text('hu', 'undo.confirm.childBack', {
    name: iso('Kovács Máté'),
    other: `${iso('Kovács Zoltán')} ${text('hu', 'add.list.and')} ${iso('Hegedűs Ágnes')}`,
  });
  let dialog = await askUndo(page, barUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(back);
  await expect(dialog).toContainText(text('hu', 'undo.confirm.after.removed'));
  await answerUndo(page, { answer: 'no' });
  // Máté's own line, after a reload: the same words, from the server.
  await page.goto(`/person/${MATE}`);
  dialog = await askUndo(page, lineUndo(page));
  await expect(dialog.locator('[data-undo-what]')).toHaveText(back);
  await answerUndo(page);
  await expect(savedBar(page)).toContainText(text('hu', 'saved.undone'));
  const mate = await personOf(member, MATE);
  expect(mate.person.famc).toContain('F12');
});

test('Enter held down on "Visszavonás" does not undo', async ({ page, site }) => {
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  await saveNote(page, 'Nyomva tartott Enter.');
  await barUndo(page).focus();
  await page.keyboard.down('Enter');
  for (let n = 0; n < 15; n += 1) {
    // The browser's own key repeat: keydown again and again, `repeat` set.
    await page.keyboard.down('Enter');
    await page.waitForTimeout(40);
  }
  await page.keyboard.up('Enter');
  await page.waitForTimeout(800);
  // The question is open with the safe answer focused, and nothing was sent.
  await expect(undoDialog(page)).toBeVisible();
  await expect(undoNo(page)).toBeFocused();
  expect(undos.sent).toBe(0);
  expect((await personOf(member, DORA)).person.note).toBe('Nyomva tartott Enter.');
  await page.keyboard.press('Escape');
  await expect(barUndo(page)).toBeFocused();
  await expect(barUndo(page)).toBeVisible();
});

test('a double click on "Visszavonás", or "Igen" pressed at once, does not undo', async ({
  page,
  site,
}) => {
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  await saveNote(page, 'Dupla kattintás.');

  // A double click (a double tap on a phone) where "Visszavonás" is. The
  // second click lands on whatever the dialog put there: on a phone it may
  // be "Nem, maradjon így" (the question closes again), never an undo.
  for (const trigger of [barUndo(page), lineUndo(page)]) {
    await trigger.scrollIntoViewIfNeeded();
    const box = (await trigger.boundingBox())!;
    await page.mouse.dblclick(box.x + box.width / 2, box.y + box.height / 2);
    await page.waitForTimeout(800);
    expect(undos.sent).toBe(0);
    if ((await undoDialog(page).count()) > 0) await page.keyboard.press('Escape');
    await expect(undoDialog(page)).toHaveCount(0);
    await expect(trigger).toBeFocused();
  }
  expect((await personOf(member, DORA)).person.note).toBe('Dupla kattintás.');

  // The worst case: the second press lands right on "Igen, visszavonom".
  const pressedAtOnce = await page.evaluate(async () => {
    const trigger = document.querySelector<HTMLButtonElement>('.saved button');
    trigger?.click();
    await new Promise((done) => requestAnimationFrame(done));
    const yes = document.querySelector<HTMLButtonElement>(
      'dialog[data-confirm="undo"][open] [data-answer="yes"]',
    );
    yes?.click();
    return yes !== null;
  });
  expect(pressedAtOnce).toBe(true);
  await page.waitForTimeout(800);
  await expect(undoDialog(page)).toBeVisible();
  expect(undos.sent).toBe(0);
  expect((await personOf(member, DORA)).person.note).toBe('Dupla kattintás.');
  await page.keyboard.press('Escape');
  await expect(savedBar(page)).not.toContainText(text('hu', 'saved.undone'));
});

// Where "Visszavonás" comes up after a save, against where the pointer was
// (on Mentés): a second click at the same spot must not reach it.
test('after a save, no "Visszavonás" lies where Mentés was', async ({ page, site }, testInfo) => {
  await signIn(site, page);
  const found: Record<string, unknown> = {};

  const look = async (name: string, mentes: { x: number; y: number }) => {
    // The bar at once, the panel's line once it has loaded.
    await page.waitForTimeout(900);
    const undoButtons = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>('.saved button, p.change [data-undo]')].map(
        (button) => {
          const box = button.getBoundingClientRect();
          return {
            what: button.closest('.saved') ? 'bar' : 'line',
            box: {
              x: Math.round(box.x),
              y: Math.round(box.y),
              w: Math.round(box.width),
              h: Math.round(box.height),
            },
          };
        },
      ),
    );
    const under = await page.evaluate(({ x, y }) => {
      const element = document.elementFromPoint(x, y);
      const target = element?.closest('button, a, input, textarea, label, svg') ?? element;
      return target
        ? `<${target.tagName.toLowerCase()} class="${target.getAttribute('class') ?? ''}"> ${(target.textContent ?? '').trim().slice(0, 40)}`
        : null;
    }, mentes);
    const hit = undoButtons.filter(
      ({ box: { x, y, w, h } }) =>
        mentes.x >= x - 8 && mentes.x <= x + w + 8 && mentes.y >= y - 8 && mentes.y <= y + h + 8,
    );
    found[name] = { mentes, under, undoButtons, hit };
    expect(hit, `${name}: a "Visszavonás" where Mentés was`).toEqual([]);
  };

  const centreOf = async (locator: Locator) => {
    const box = (await locator.boundingBox())!;
    return { x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2) };
  };

  // The add form (through the dashed card), then the tree.
  await page.goto(`/tree/${DORA}`);
  await page.locator('.tree[data-focus] .ghost[data-ghost="father"]').click();
  await addForm(page)
    .locator('[data-field="given"]')
    .getByLabel(text('hu', 'edit.given'), { exact: true })
    .fill('Ferenc');
  let at = await centreOf(saveButton(page));
  await saveButton(page).click();
  await expect(savedBar(page)).toBeVisible();
  await look('add-form-then-tree', at);

  // The edit form, then the person page.
  await page.goto(`/person/${DORA}/edit`);
  await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
  await editForm(page).locator('[data-field="note"] textarea').fill('Hely.');
  at = await centreOf(saveButton(page));
  await saveButton(page).click();
  await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
  await look('edit-form-then-person', at);

  // The edit form opened from the tree's panel (desktop), back to the tree.
  if (testInfo.project.name !== 'phone') {
    await page.goto(`/tree/${DORA}`);
    await page
      .locator('aside.panel')
      .getByRole('link', { name: text('hu', 'action.edit') })
      .click();
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await editForm(page).locator('[data-field="note"] textarea').fill('Hely a fán.');
    at = await centreOf(saveButton(page));
    await saveButton(page).click();
    await expect(editForm(page)).toHaveCount(0);
    await look('edit-from-tree-then-back', at);
  }
  save(testInfo, 'undo-confirm-where', found);
});

for (const [lang, size] of [
  ['hu', 'normal'],
  ['hu', 'large'],
  ['en', 'normal'],
  ['en', 'large'],
] as [Lang, TextSize][]) {
  test(`the question measured (${lang}, ${size === 'large' ? 'A+' : 'A'})`, async ({
    page,
    site,
  }, testInfo) => {
    await signIn(site, page, lang, size);
    await saveNote(page, 'Mérés.', lang);
    await ready(page);
    const dialog = await askUndo(page, barUndo(page, lang), { lang });
    await expect(dialog.locator('[data-undo-what]')).toHaveText(
      text(lang, 'undo.confirm.edited', {
        name: iso(lang === 'hu' ? 'Kovács Dóra' : 'Dóra Kovács'),
      }),
    );
    const name = `undo-confirm.${lang}.${size}`;
    await screenshot(page, testInfo, name);

    // The page's numbers with the question open; the Tab walk stays inside it.
    const audit = await auditScreen(page, name, { walk: false });
    const inDialog = await page.evaluate(() => {
      const dialog = document.querySelector('dialog[open]')!;
      const box = dialog.getBoundingClientRect();
      const buttons = [...dialog.querySelectorAll('button')].map((button) => {
        const b = button.getBoundingClientRect();
        return { text: button.textContent?.trim(), x: b.x, y: b.y, w: b.width, h: b.height };
      });
      const sizes = [...dialog.querySelectorAll('h2, p, button span, button')].map((element) =>
        parseFloat(getComputedStyle(element).fontSize),
      );
      return {
        box: [box.x, box.y, box.width, box.height],
        inWindow:
          box.x >= 0 &&
          box.y >= 0 &&
          box.right <= window.innerWidth &&
          box.bottom <= window.innerHeight,
        buttons,
        smallestText: Math.min(...sizes),
      };
    });
    expect(inDialog.inWindow).toBe(true);
    expect(inDialog.smallestText).toBeGreaterThanOrEqual(18);
    expect(inDialog.buttons).toHaveLength(2);
    const [no, yes] = inDialog.buttons;
    if (!no || !yes) throw new Error('the question has not its two answers');
    for (const button of inDialog.buttons) {
      expect(button.w).toBeGreaterThanOrEqual(56);
      expect(button.h).toBeGreaterThanOrEqual(56);
    }
    const gap = Math.max(
      yes.x - (no.x + no.w),
      no.x - (yes.x + yes.w),
      yes.y - (no.y + no.h),
      no.y - (yes.y + yes.h),
    );
    expect(gap).toBeGreaterThanOrEqual(8);

    // Tab: "Nem" → "Igen" → round to "Nem"; Shift+Tab back. Nothing behind is reached.
    await undoNo(page, lang).focus();
    const walk: string[] = [];
    for (let n = 0; n < 4; n += 1) {
      await page.keyboard.press('Tab');
      walk.push(
        await page.evaluate(() => {
          const active = document.activeElement;
          if (!active || active === document.body) return '(none)';
          return active.closest('dialog[open]')
            ? (active.getAttribute('data-answer') ?? active.tagName)
            : `outside: ${active.tagName}`;
        }),
      );
    }
    expect(walk.filter((stop) => stop.startsWith('outside'))).toEqual([]);
    expect(walk[0]).toBe('yes');

    save(testInfo, name, { audit, inDialog, walk });
    expect(audit.problems).toEqual([]);

    // Closing gives the focus back to "Visszavonás".
    await page.keyboard.press('Escape');
    await expect(undoDialog(page)).toHaveCount(0);
    await expect(barUndo(page, lang)).toBeFocused();
  });
}

// Narrow and short windows: the narrowest phone at A+ (the answers and the
// words stay inside the frame), and a phone held sideways or with its
// keyboard open, or a PC at 200 % (both answers are in view as the question
// opens, without scrolling inside it).
for (const [width, height, size, project] of [
  [320, 568, 'large', 'phone'],
  [390, 420, 'normal', 'phone'],
  [390, 420, 'large', 'phone'],
  [1280, 450, 'large', 'desktop'],
] as [number, number, TextSize, string][]) {
  test(`the question at ${width}x${height}, ${size === 'large' ? 'A+' : 'A'}: in the frame, both answers in view`, async ({
    page,
    site,
  }, testInfo) => {
    test.skip(testInfo.project.name !== project, `measured in the ${project} project`);
    await page.setViewportSize({ width, height });
    await signIn(site, page, 'hu', size);
    await saveNote(page, 'Keskeny ablak.');
    await barUndo(page).scrollIntoViewIfNeeded();
    const dialog = await askUndo(page, barUndo(page));
    await expect(dialog).toHaveAttribute('data-armed', 'true');
    const name = `undo-confirm.${width}x${height}.${size}`;
    await screenshot(page, testInfo, name);
    const box = await page.evaluate(() => {
      const element = document.querySelector('dialog[open]') as HTMLElement;
      const frame = element.getBoundingClientRect();
      const answers = [...element.querySelectorAll('button')].map((button) => {
        const b = button.getBoundingClientRect();
        // What a finger on the middle of the answer reaches.
        const hit = document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2);
        return {
          answer: button.getAttribute('data-answer'),
          x: b.x,
          y: b.y,
          right: b.right,
          bottom: b.bottom,
          h: b.height,
          reached: hit !== null && button.contains(hit),
        };
      });
      const sizes = [...element.querySelectorAll('h2, p, button span, button')].map((e) =>
        parseFloat(getComputedStyle(e).fontSize),
      );
      return {
        frame: { x: frame.x, y: frame.y, right: frame.right, bottom: frame.bottom },
        scrollWidth: element.scrollWidth,
        clientWidth: element.clientWidth,
        scrollHeight: element.scrollHeight,
        clientHeight: element.clientHeight,
        innerWidth: window.innerWidth,
        innerHeight: window.innerHeight,
        answers,
        smallestText: Math.min(...sizes),
      };
    });
    save(testInfo, name, box);
    expect(box.scrollWidth).toBeLessThanOrEqual(box.clientWidth);
    expect(box.frame.x).toBeGreaterThanOrEqual(0);
    expect(box.frame.right).toBeLessThanOrEqual(box.innerWidth);
    expect(box.smallestText).toBeGreaterThanOrEqual(18);
    expect(box.answers).toHaveLength(2);
    for (const answer of box.answers) {
      expect(answer.x, `${answer.answer} inside the frame`).toBeGreaterThanOrEqual(box.frame.x);
      expect(answer.right, `${answer.answer} inside the frame`).toBeLessThanOrEqual(
        box.frame.right,
      );
      expect(answer.y, `${answer.answer} in view`).toBeGreaterThanOrEqual(0);
      expect(answer.bottom, `${answer.answer} in view`).toBeLessThanOrEqual(
        Math.min(box.innerHeight, box.frame.bottom),
      );
      expect(answer.h).toBeGreaterThanOrEqual(56);
      expect(answer.reached, `${answer.answer} can be pressed where it is`).toBe(true);
    }
    // "Igen" works from where it stands, without scrolling.
    await answerUndo(page);
    await expect(savedBar(page)).toContainText(text('hu', 'saved.undone'));
  });
}
