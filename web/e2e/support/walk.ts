// Getting around the signed-in site in a browser test: signing a relative in
// with a language and text size on the account, opening the view-only
// screens by their address, and waiting until a screen is complete (fonts,
// photos, data, the tree at rest).
import type { Page } from '@playwright/test';
import type { TextSize } from '../../src/lib/api';
import type { Lang } from '../../src/lib/i18n';
import { expect, type Site } from './app';
import { text } from './texts';

/** The home person of the sample trees (the same id in both). */
export const HOME = 'I28';

/** The card the tree is centred on. */
export const focused = (page: Page) =>
  page.locator('.tree[data-focus] a.card[aria-current="true"]');

/** A card of the tree. */
export const card = (page: Page, id: string) =>
  page.locator(`.tree[data-focus] a.card[data-person="${id}"]`);

/** A relative linked to the home person, signed in on the page's browser. */
export async function signIn(
  site: Site,
  page: Page,
  lang: Lang = 'hu',
  textSize: TextSize = 'normal',
  name = 'Kovács Zoltán',
) {
  const admin = await site.bootstrapAdmin();
  const member = await site.member(admin, { name, person: HOME, lang, textSize });
  await site.signIn(page.context(), member);
  return { admin, member };
}

/** Waits until the tree has stopped moving: the same transform four times in a row. */
export async function settleTree(page: Page): Promise<void> {
  await page.evaluate(() => {
    const state = window as unknown as { __seen?: string; __stable?: number };
    delete state.__seen;
    state.__stable = 0;
  });
  await page.waitForFunction(
    () => {
      const world = document.querySelector('.tree[data-focus] .world');
      if (!world?.hasAttribute('transform')) return false;
      const state = window as unknown as { __seen?: string; __stable?: number };
      const now = world.getAttribute('transform') ?? '';
      state.__stable = state.__seen === now ? (state.__stable ?? 0) + 1 : 0;
      state.__seen = now;
      return state.__stable >= 4;
    },
    undefined,
    { polling: 60, timeout: 30_000 },
  );
}

/** Fonts, photos and data are in; nothing is moving. */
export async function ready(page: Page): Promise<void> {
  await page.waitForLoadState('networkidle');
  await page.waitForFunction(
    () =>
      document.fonts.status === 'loaded' &&
      // A lazy photo far down a list loads only when it comes near the window.
      [...document.images].every(
        (image) => (image.complete && image.naturalWidth > 0) || image.loading === 'lazy',
      ),
    undefined,
    { timeout: 30_000 },
  );
  if ((await page.locator('.tree[data-focus]').count()) > 0) await settleTree(page);
}

export async function openTree(page: Page, id: string, path = `/tree/${id}`): Promise<void> {
  await page.goto(path);
  await expect(focused(page)).toHaveAttribute('data-person', id);
}

export async function openPerson(page: Page, id: string): Promise<void> {
  await page.goto(`/person/${id}`);
  await expect(page.locator('main h1').first()).toBeVisible();
  await page.waitForLoadState('networkidle');
}

/** Keresés with `typed` in the box, or the whole list drawn (`drawn` rows). */
export async function openSearch(
  page: Page,
  lang: Lang,
  typed: string,
  drawn: number,
): Promise<void> {
  await page.goto('/search');
  await expect(page.locator('.list a.row').first()).toBeVisible();
  // A reload of the same address keeps what was typed (router.remember).
  await page.getByLabel(text(lang, 'search.label')).fill(typed);
  if (typed) {
    await expect(page.getByRole('status')).toHaveText(/\d/);
  } else {
    await expect(page.locator('.list')).toHaveAttribute('data-drawn', String(drawn), {
      timeout: 60_000,
    });
  }
}
