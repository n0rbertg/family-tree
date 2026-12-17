// What a form must hold to on top of the numbers of every screen
// (support/measure.ts), measured on the page as it is:
//
//   - every field has a visible label above it, and that label is its
//     accessible name (no placeholder-only field, no aria-label that says
//     something else); a radio button or check box is named by the words of
//     its own box;
//   - every message beside a field is tied to it: the field points to it
//     with aria-describedby (a group of radio buttons: its fieldset), and a
//     box marked aria-invalid points to a message that can be seen;
//   - while a message is shown, something announces it (role="alert" or a
//     live region with words in it);
//   - nothing scrolls sideways, neither the page nor a part of it.
//
// And the phone with its keyboard open (a 390 x 420 window): Tab through the
// form, and at every stop the focused field can be seen whole; the walk ends
// on Mentés, which can then be pressed (it is in the window and nothing lies
// over it). In a window under 500 px tall the row of Mentés scrolls with the
// page (in so short a window a fixed row would cover the field being
// filled in), so it is not in view at every stop.
//
// `auditFields` and `saveInReach` are sent to the browser as they are
// (page.evaluate), so they use nothing from outside their own bodies.
import type { Page } from '@playwright/test';
import { lookAtFocus } from './measure';

export interface FieldAudit {
  problems: string[];
  /** Fields with a label of their own (radio buttons and check boxes not counted). */
  fields: number;
  /** Messages beside fields now shown. */
  messages: number;
}

export function auditFields(): FieldAudit {
  const problems: string[] = [];
  const shown = (element: Element): boolean => {
    const box = element.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) return false;
    if (element.closest('[hidden], .visually-hidden')) return false;
    const style = getComputedStyle(element);
    if (style.clipPath.startsWith('inset(50%')) return false;
    return style.visibility !== 'hidden' && style.display !== 'none';
  };
  const words = (element: Element | null): string =>
    (element?.textContent ?? '').replace(/­/g, '').replace(/\s+/g, ' ').trim();
  const describe = (element: Element): string => {
    const id = element.id ? `#${element.id}` : '';
    const field = element.closest('[data-field]')?.getAttribute('data-field');
    return `<${element.tagName.toLowerCase()}${id}>${field ? ` in [data-field=${field}]` : ''}`;
  };

  let fields = 0;
  const controls = [...document.querySelectorAll('input, select, textarea')].filter(
    (element) => !(element instanceof HTMLInputElement && element.type === 'hidden'),
  );
  for (const control of controls) {
    const choice =
      control instanceof HTMLInputElement && ['radio', 'checkbox'].includes(control.type);
    if (choice) {
      const box = control.closest('label');
      if (!box || !shown(box)) continue;
      if (control.hasAttribute('aria-label') || control.hasAttribute('aria-labelledby')) {
        problems.push(`${describe(control)}: named by an attribute, not by the words of its box`);
      }
      if (words(box) === '') problems.push(`${describe(control)}: a choice without words`);
      continue;
    }
    if (!shown(control)) continue;
    fields += 1;
    if (control.hasAttribute('aria-label') || control.hasAttribute('aria-labelledby')) {
      problems.push(`${describe(control)}: named by an attribute, not by its visible label`);
    }
    const labels = [
      ...((control as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement).labels ?? []),
    ];
    const seen = labels.filter((label) => shown(label) && words(label) !== '');
    if (seen.length === 0) {
      problems.push(`${describe(control)}: no visible label`);
      continue;
    }
    const label = seen[0] as HTMLLabelElement;
    const at = label.getBoundingClientRect();
    const box = control.getBoundingClientRect();
    if (at.bottom > box.top + 2) {
      problems.push(`${describe(control)}: its label "${words(label)}" is not above it`);
    }
    const placeholder = control.getAttribute('placeholder');
    if (placeholder !== null && placeholder.trim() !== '' && words(label) === '') {
      problems.push(`${describe(control)}: a placeholder in place of a label`);
    }
  }

  // Messages beside fields, and the fields that point to them.
  const pointers = [...document.querySelectorAll('[aria-describedby]')];
  const pointingTo = (id: string): Element[] =>
    pointers.filter((element) =>
      (element.getAttribute('aria-describedby') ?? '').split(/\s+/).includes(id),
    );
  const messages = [...document.querySelectorAll('.field-error')].filter(shown);
  for (const message of messages) {
    if (message.id === '') {
      problems.push(`a message without an id, so no field can point to it: "${words(message)}"`);
      continue;
    }
    const owners = pointingTo(message.id).filter(shown);
    if (owners.length === 0) {
      problems.push(`"${words(message).slice(0, 50)}": no field points to it`);
      continue;
    }
    for (const owner of owners) {
      if (
        (owner instanceof HTMLInputElement && !['radio', 'checkbox'].includes(owner.type)) ||
        owner instanceof HTMLSelectElement ||
        owner instanceof HTMLTextAreaElement
      ) {
        if (
          owner.getAttribute('aria-invalid') !== 'true' &&
          !(owner instanceof HTMLSelectElement)
        ) {
          problems.push(
            `${describe(owner)} points to "${words(message).slice(0, 40)}" but is not aria-invalid`,
          );
        }
      }
    }
    // A box of the same part that is marked wrong must say why itself.
    const part = message.closest('[data-field]');
    for (const box of part?.querySelectorAll('input, textarea') ?? []) {
      if (box.getAttribute('aria-invalid') !== 'true' || !shown(box)) continue;
      if (!pointingTo(message.id).includes(box)) {
        problems.push(
          `${describe(box)} is marked wrong but does not point to "${words(message).slice(0, 40)}"`,
        );
      }
    }
  }
  for (const box of document.querySelectorAll('[aria-invalid="true"]')) {
    if (!shown(box)) continue;
    const ids = (box.getAttribute('aria-describedby') ?? '').split(/\s+/).filter(Boolean);
    const said = ids
      .map((id) => document.getElementById(id))
      .filter((element): element is HTMLElement => element !== null && shown(element));
    if (!said.some((element) => element.classList.contains('field-error'))) {
      problems.push(`${describe(box)} is marked wrong without a message it points to`);
    }
  }
  // The box that has the focus because it is wrong: its message is in view with it.
  const focused = document.activeElement;
  const part = focused instanceof HTMLElement ? focused.closest('[data-field]') : null;
  const said = part?.querySelector('.field-error');
  if (said && shown(said)) {
    const at = said.getBoundingClientRect();
    const hit = document.elementFromPoint(
      at.left + Math.min(at.width / 2, 40),
      at.top + at.height / 2,
    );
    if (!hit || !(said === hit || said.contains(hit))) {
      problems.push(`the message of the focused box is not in view: "${words(said).slice(0, 40)}"`);
    }
  }

  // Boxes side by side are level: the same top and the same height.
  const boxes = controls.filter(
    (element) =>
      shown(element) &&
      !(element instanceof HTMLInputElement && ['radio', 'checkbox'].includes(element.type)),
  );
  for (let i = 0; i < boxes.length; i += 1) {
    for (let j = i + 1; j < boxes.length; j += 1) {
      const a = (boxes[i] as Element).getBoundingClientRect();
      const b = (boxes[j] as Element).getBoundingClientRect();
      const beside = a.right <= b.left || b.right <= a.left;
      const sameRow = a.top < b.bottom && b.top < a.bottom;
      if (!beside || !sameRow) continue;
      if (Math.abs(a.top - b.top) > 1 || Math.abs(a.height - b.height) > 1) {
        problems.push(
          `boxes side by side are not level: ${describe(boxes[i] as Element)} ${Math.round(a.top)}+${Math.round(a.height)} / ${describe(boxes[j] as Element)} ${Math.round(b.top)}+${Math.round(b.height)}`,
        );
      }
    }
  }

  if (messages.length > 0) {
    const announced = [...document.querySelectorAll('[role="alert"], [aria-live]')].some(
      (region) => shown(region) && words(region) !== '',
    );
    if (!announced) problems.push('messages beside fields, but nothing announces them');
  }

  // Nothing scrolls sideways.
  const root = document.documentElement;
  if (root.scrollWidth > root.clientWidth + 1) {
    problems.push(`the page is ${root.scrollWidth} px wide in a window of ${root.clientWidth} px`);
  }
  for (const element of document.querySelectorAll('body *')) {
    if (element.closest('.tree')) continue;
    const style = getComputedStyle(element);
    if (!['auto', 'scroll'].includes(style.overflowX)) continue;
    if (element.scrollWidth > element.clientWidth + 1 && shown(element)) {
      problems.push(
        `${describe(element)} scrolls sideways: ${element.scrollWidth} px in ${element.clientWidth} px`,
      );
    }
  }
  return { problems: [...new Set(problems)], fields, messages: messages.length };
}

/** Mentés is in the window, and its middle is not under anything. */
export function saveInReach(): string | null {
  const save = document.querySelector<HTMLElement>('[data-action="save"]');
  if (!save) return 'no Mentés on the screen';
  const box = save.getBoundingClientRect();
  if (box.top < 0 || box.bottom > innerHeight || box.left < 0 || box.right > innerWidth) {
    return `Mentés is outside the window (${Math.round(box.top)}..${Math.round(box.bottom)} of ${innerHeight})`;
  }
  const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
  if (!hit || !(save === hit || save.contains(hit))) return 'Mentés is covered';
  return null;
}

export interface KeyboardWalk {
  stops: number;
  problems: string[];
}

/**
 * Tab from the top of the form to Mentés (or `max` stops): every stop is
 * wholly seen, and Mentés, where the walk ends, can be pressed.
 */
export async function walkWithKeyboardOpen(page: Page, max = 60): Promise<KeyboardWalk> {
  await page.evaluate(() => {
    const probe = document.createElement('span');
    probe.id = '__walk-start';
    probe.tabIndex = -1;
    document.querySelector('form')?.prepend(probe);
    probe.focus({ preventScroll: true });
  });
  const problems: string[] = [];
  let stops = 0;
  for (let n = 1; n <= max; n += 1) {
    await page.keyboard.press('Tab');
    if (n === 1) await page.evaluate(() => document.getElementById('__walk-start')?.remove());
    await page.evaluate(
      () =>
        new Promise((done) =>
          requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(done, 30))),
        ),
    );
    const stop = await page.evaluate(lookAtFocus);
    if (!stop) break;
    stops += 1;
    if (stop.seen < 3) problems.push(`stop ${n} ${stop.what}: ${stop.seen} of 3 points seen`);
    if (stop.ringCut.length > 0) {
      problems.push(`stop ${n} ${stop.what}: focus ring cut off at ${stop.ringCut.join(', ')}`);
    }
    const atSave = await page.evaluate(
      () => document.activeElement?.getAttribute('data-action') === 'save',
    );
    if (atSave) {
      const reach = await page.evaluate(saveInReach);
      if (reach) problems.push(`stop ${n} ${stop.what}: ${reach}`);
      break;
    }
  }
  return { stops, problems };
}
