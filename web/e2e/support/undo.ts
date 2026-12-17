// "Visszavonás" asks first (components/ConfirmUndo.svelte): a modal
// dialog "Biztosan visszavonja?" with "Nem, maradjon így" (first, focused)
// and "Igen, visszavonom". Every spec that takes a change back goes through
// these helpers, so that the question is answered the way a person does.
//
//   await pressUndo(page, button(savedBar(page), hu('action.undo')));     // yes, with the mouse
//   await pressUndo(page, page.locator('p.change [data-undo]'), { keyboard: true });
//   await pressUndo(page, trigger, { answer: 'no' });                     // nothing is sent
//   const dialog = await askUndo(page, trigger);                          // just open it
//
// "Igen, visszavonom" ignores a press for a moment after the dialog opens
// (the second half of a double click); the helpers wait for that moment to
// pass (`data-armed="true"`) before they press it.
import type { Locator, Page } from '@playwright/test';
import type { Lang } from '../../src/lib/i18n';
import { expect } from './app';
import { text } from './texts';

/** The open question. */
export const undoDialog = (page: Page) => page.locator('dialog[data-confirm="undo"][open]');

/** Its two answers. */
export const undoYes = (page: Page, lang: Lang = 'hu') =>
  undoDialog(page).getByRole('button', { name: text(lang, 'undo.confirm.yes'), exact: true });
export const undoNo = (page: Page, lang: Lang = 'hu') =>
  undoDialog(page).getByRole('button', { name: text(lang, 'undo.confirm.no'), exact: true });

export interface UndoOptions {
  lang?: Lang;
  /** 'yes' (the default) takes the change back; 'no' leaves it. */
  answer?: 'yes' | 'no';
  /** Focus and Enter instead of the mouse, also for the answer (Tab to "Igen"). */
  keyboard?: boolean;
}

/** Presses `trigger` (a "Visszavonás") and waits for the question, with the safe answer focused. */
export async function askUndo(
  page: Page,
  trigger: Locator,
  options: Pick<UndoOptions, 'lang' | 'keyboard'> = {},
): Promise<Locator> {
  const lang = options.lang ?? 'hu';
  if (options.keyboard) {
    await trigger.focus();
    await page.keyboard.press('Enter');
  } else {
    await trigger.click();
  }
  const dialog = undoDialog(page);
  await expect(dialog).toBeVisible();
  await expect(dialog).toHaveAccessibleName(text(lang, 'undo.confirm.title'));
  await expect(undoNo(page, lang)).toBeFocused();
  return dialog;
}

/** Answers the open question. */
export async function answerUndo(page: Page, options: UndoOptions = {}): Promise<void> {
  const lang = options.lang ?? 'hu';
  const dialog = undoDialog(page);
  if ((options.answer ?? 'yes') === 'no') {
    if (options.keyboard) await page.keyboard.press('Enter');
    else await undoNo(page, lang).click();
  } else {
    await expect(dialog).toHaveAttribute('data-armed', 'true');
    if (options.keyboard) {
      await page.keyboard.press('Tab');
      await expect(undoYes(page, lang)).toBeFocused();
      await page.keyboard.press('Enter');
    } else {
      await undoYes(page, lang).click();
    }
  }
  await expect(dialog).toHaveCount(0);
}

/** "Visszavonás" → the question → the answer (yes unless told otherwise). */
export async function pressUndo(
  page: Page,
  trigger: Locator,
  options: UndoOptions = {},
): Promise<void> {
  await askUndo(page, trigger, options);
  await answerUndo(page, options);
}
