// Reading and driving the tree view of the main screen in a real browser:
// the tree's own button bar, the buttons a person would press, and the
// whole-tree view ("Mindenki a fán").
import { expect, type Page, type TestInfo } from '@playwright/test';

export type Side = 'left' | 'right' | 'up' | 'down';

// --- the bar ----------------------------------------------------------------

/**
 * Buttons of the bar that are cut, overflow or are smaller than 56 px. On a
 * narrow tree the zoom and generation buttons are behind "Nézet": the bar is
 * measured closed, then with them open (and closed again afterwards).
 */
export async function barProblems(page: Page): Promise<string[]> {
  const view = page.locator('.tree .bar button.view[aria-expanded="false"]');
  if ((await view.count()) === 0) return measureBar(page);
  const closed = await measureBar(page, true);
  await view.click();
  await page.locator('.tree .bar .options:not([hidden])').waitFor();
  const open = (await measureBar(page)).map((problem) => `with Nézet open: ${problem}`);
  await page.locator('.tree .bar button.view').click();
  await page.locator('.tree .bar .options[hidden]').waitFor({ state: 'attached' });
  return [...closed, ...open];
}

async function measureBar(page: Page, skipHidden = false): Promise<string[]> {
  return page.evaluate((skipHidden) => {
    const bar = document.querySelector('.tree .bar');
    if (!bar) return ['no bar'];
    const outer = bar.getBoundingClientRect();
    const problems: string[] = [];
    if (bar.scrollWidth > bar.clientWidth + 1) {
      problems.push(`the bar overflows: ${bar.scrollWidth} > ${bar.clientWidth}`);
    }
    for (const button of bar.querySelectorAll('button')) {
      const name = button.className.replace(/\s*svelte-[\w-]+/g, '').trim();
      const r = button.getBoundingClientRect();
      if (getComputedStyle(button).visibility === 'hidden') continue;
      if (skipHidden && button.closest('[hidden]')) continue;
      if (r.left < outer.left - 0.5 || r.right > outer.right + 0.5) {
        problems.push(`${name} sticks out of the bar`);
      }
      if (r.width < 55.5 || r.height < 55.5) {
        problems.push(`${name} is ${Math.round(r.width)}x${Math.round(r.height)} px`);
      }
      if (button.scrollWidth > button.clientWidth + 1) {
        problems.push(`the label of ${name} overflows`);
      }
      // A label may take two lines, but no word may be broken.
      const walker = document.createTreeWalker(button, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const text = node.textContent ?? '';
        for (const word of text.matchAll(/\S+/g)) {
          const range = document.createRange();
          range.setStart(node, word.index);
          range.setEnd(node, word.index + word[0].length);
          const tops = new Set([...range.getClientRects()].map((rect) => Math.round(rect.top)));
          if (tops.size > 1) problems.push(`"${word[0]}" of ${name} is broken over two lines`);
          const box = range.getBoundingClientRect();
          if (box.left < r.left - 0.5 || box.right > r.right + 0.5) {
            problems.push(`"${word[0]}" sticks out of ${name}`);
          }
        }
      }
    }
    return problems;
  }, skipHidden);
}

/**
 * Presses a button of the tree's bar the way a person does: on a narrow tree
 * the zoom and generation buttons are behind "Nézet", which is opened for the
 * press and closed again, so the tree has its usual room afterwards.
 */
export async function press(page: Page, selector: string): Promise<void> {
  const button = page.locator(`.tree .bar ${selector}`);
  const view = page.locator('.tree .bar button.view[aria-expanded="false"]');
  const opened = !(await button.isVisible()) && (await view.count()) > 0;
  if (opened) await view.click();
  await button.click();
  if (opened) await page.locator('.tree .bar button.view[aria-expanded="true"]').click();
}

export function round(value: number, digits = 1): number {
  const factor = 10 ** digits;
  return Math.round(value * factor) / factor;
}

export function median(values: readonly number[]): number {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)] ?? NaN;
}

export function isPhone(testInfo: TestInfo): boolean {
  return testInfo.project.name === 'phone';
}

// --- the whole-tree view, "Mindenki a fán" ----------------------------------
// For the signed-in site (support/app.ts): the tree of the main screen.

/** The tree view of the main screen (its wrapper in TreeScreen is a `.tree` too). */
export const treeView = (page: Page) => page.locator('.tree[data-focus]');

/** The "Mindenki a fán" label; on a narrow tree it is in the "Nézet" sheet. */
export const everyoneLabel = (page: Page) => page.locator('.tree[data-focus] .bar label.everyone');
export const everyoneBox = (page: Page) => everyoneLabel(page).locator('input[type="checkbox"]');

/** "Nézet", on a narrow tree only. */
export const viewButton = (page: Page) => page.locator('.tree[data-focus] .bar button.view');

/** Opens the "Nézet" sheet of a narrow tree (nothing on a wide one); true if it was opened. */
export async function openViewSheet(page: Page): Promise<boolean> {
  const view = viewButton(page);
  if ((await view.count()) === 0 || (await view.getAttribute('aria-expanded')) === 'true') {
    return false;
  }
  await view.click();
  await page.locator('.tree[data-focus] .bar .options:not([hidden])').waitFor();
  return true;
}

export async function closeViewSheet(page: Page): Promise<void> {
  const view = viewButton(page);
  if ((await view.count()) > 0 && (await view.getAttribute('aria-expanded')) === 'true') {
    await view.click();
    await page.locator('.tree[data-focus] .bar .options[hidden]').waitFor({ state: 'attached' });
  }
}

/**
 * Ticks or clears "Mindenki a fán" with a press on its label, as a person
 * does (the "Nézet" sheet of a narrow tree must be open), and waits until the
 * tree shows the result: the whole map (`data-whole` on the view) or the
 * usual one.
 */
export async function pressEveryone(page: Page, on: boolean): Promise<void> {
  const box = everyoneBox(page);
  await expect(box).not.toHaveAttribute('aria-disabled', 'true', { timeout: 60_000 });
  const label = everyoneLabel(page);
  const before = await label.boundingBox();
  const turn = (await box.isChecked()) !== on;
  if (turn) await label.locator('span').click();
  if (on) await page.locator('.tree[data-focus][data-whole]').waitFor({ timeout: 60_000 });
  else await page.locator('.tree[data-focus]:not([data-whole])').waitFor({ timeout: 60_000 });
  if (on && turn && before) {
    // The switch itself does not move, so a second press finds it: not with the
    // words on the edges, nor with the rows of a phone's open sheet.
    await page.evaluate(
      () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
    );
    const after = await label.boundingBox();
    const moved =
      !after ||
      Math.abs(after.x - before.x) > 1 ||
      Math.abs(after.y - before.y) > 1 ||
      Math.abs(after.width - before.width) > 1 ||
      Math.abs(after.height - before.height) > 1;
    expect(moved, `the switch moved: ${JSON.stringify(before)} -> ${JSON.stringify(after)}`).toBe(
      false,
    );
  }
}

/** How many whole-map layouts the view has made (`data-whole`), or null in the usual view. */
export async function wholeRuns(page: Page): Promise<number | null> {
  const value = await treeView(page).getAttribute('data-whole');
  return value === null ? null : Number(value);
}

export interface CardOnScreen {
  /** The person of a person's card or of a "máshol a fán" card. */
  id: string;
  kind: 'card' | 'reference';
  focus: boolean;
  left: number;
  top: number;
  right: number;
  bottom: number;
  /** Completely inside the tree's window. */
  inView: boolean;
  /** The transform of the card's group: where it stands on the map. */
  place: string;
}

/** Every card in the page (only those near the window are), with where it is on the screen. */
export async function cardsOnScreen(page: Page): Promise<CardOnScreen[]> {
  return page.evaluate(() => {
    const view = document.querySelector('.tree[data-focus]');
    const stage = view?.querySelector('.stage')?.getBoundingClientRect();
    if (!view || !stage) return [];
    return [...view.querySelectorAll<SVGAElement>('.cards a.card, .cards a.reference')].map(
      (element) => {
        const r = element.getBoundingClientRect();
        const reference = element.classList.contains('reference');
        return {
          id:
            (reference
              ? element.getAttribute('data-reference')
              : element.getAttribute('data-person')) ?? '',
          kind: reference ? ('reference' as const) : ('card' as const),
          focus: element.getAttribute('aria-current') === 'true',
          left: r.left,
          top: r.top,
          right: r.right,
          bottom: r.bottom,
          inView:
            r.left >= stage.left - 0.5 &&
            r.right <= stage.right + 0.5 &&
            r.top >= stage.top - 0.5 &&
            r.bottom <= stage.bottom + 0.5,
          place: element.parentElement?.getAttribute('transform') ?? '',
        };
      },
    );
  });
}

/**
 * The rectangle of the centred card in the tree's window (relative to its
 * top left corner: a larger text size makes the bars above it taller).
 */
export async function focusRect(
  page: Page,
): Promise<{ left: number; top: number; width: number; height: number }> {
  const rect = await page
    .locator('.tree[data-focus] a.card[aria-current="true"]')
    .evaluate((element) => {
      const r = element.getBoundingClientRect();
      const stage = element.closest('.tree')!.querySelector('.stage')!.getBoundingClientRect();
      return {
        left: r.left - stage.left,
        top: r.top - stage.top,
        width: r.width,
        height: r.height,
      };
    });
  return rect;
}

/** The edge button of a side on the main screen's tree. */
export const edgeButton = (page: Page, side: Side) =>
  page.locator(`.tree[data-focus] .bar button.more-${side}`);

/** Waits until the main screen's tree rests: the same transform four times in a row. */
export async function settleView(page: Page): Promise<void> {
  await page.evaluate(() => {
    const state = window as unknown as { __viewSeen?: string; __viewStable?: number };
    delete state.__viewSeen;
    state.__viewStable = 0;
  });
  await page.waitForFunction(
    () => {
      const world = document.querySelector('.tree[data-focus] .world');
      if (!world?.hasAttribute('transform')) return false;
      const state = window as unknown as { __viewSeen?: string; __viewStable?: number };
      const now = world.getAttribute('transform') ?? '';
      state.__viewStable = state.__viewSeen === now ? (state.__viewStable ?? 0) + 1 : 0;
      state.__viewSeen = now;
      return state.__viewStable >= 4;
    },
    undefined,
    { polling: 60, timeout: 30_000 },
  );
}

/**
 * Walks the whole map with the edge buttons alone, as somebody who never
 * drags would: to the top, then band after band of rows, all the way left
 * and all the way right in each, then one press down. Returns everybody whose
 * card was completely in the window at some point, and the presses it took.
 */
export async function sweepWithEdges(
  page: Page,
  maxPresses = 600,
): Promise<{ seen: Set<string>; presses: number }> {
  const seen = new Set<string>();
  let presses = 0;
  const look = async (): Promise<void> => {
    for (const shown of await cardsOnScreen(page)) {
      if (shown.inView && shown.kind === 'card') seen.add(shown.id);
    }
  };
  const step = async (side: Side): Promise<boolean> => {
    const button = edgeButton(page, side);
    if (presses >= maxPresses || (await button.isDisabled())) return false;
    await button.click();
    presses++;
    await settleView(page);
    await look();
    return true;
  };
  await look();
  while (await step('up'));
  do {
    while (await step('left'));
    while (await step('right'));
  } while (await step('down'));
  return { seen, presses };
}
