// The photo screens: photos, in a real browser against the real server
// (testdata/fixtures, invented people), in both windows.
//
//   - an editor adds a photo with "Fénykép hozzáadása": a JPEG lying on its
//     side, turned upright with Forgatás, is upright in the preview, on the
//     server, in the gallery, as the main photo on the person page and on
//     the tree card (no reload in between); the photo is made the main one,
//     moved in the order, removed and brought back with Visszavonás;
//   - Visszavonás after a photo was added (the bar, and the "Utolsó
//     módosítás" line) asks first and names the photo; "Nem" sends nothing;
//   - a JPEG whose EXIF says "turn me" and a PNG come out upright;
//   - every refusal says its own sentence (not a picture, too large, too
//     many pixels, damaged), and "Próbálja újra" after a lost connection
//     sends the same file again, once; a busy server is waited for by the
//     page itself; a session that ended mid-upload is said kindly, and the
//     screen says after the next sign-in that the file is gone;
//   - a viewer sees the photos and no editing control at all;
//   - the screens measured (support/measure.ts).
// The pictures are drawn by the test (two coloured halves, so "upright" can
// be checked by pixel): no photograph of anybody. Results are read back
// from the server. Every page is watched for CSP violations, console errors
// and failed requests (support/app.ts): a test fails on any it does not expect.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Locator, Page, TestInfo } from '@playwright/test';
import type { MessageKey } from '../src/lib/i18n';
import { OUT, expect, screenshot, test, type Member, type Problems } from './support/app';
import { auditScreen } from './support/measure';
import { pattern, text } from './support/texts';
import { answerUndo, askUndo, pressUndo, undoDialog } from './support/undo';
import { HOME, card, ready, signIn } from './support/walk';

/** Kovács János, 1939–†2010: the home person's father, with one photo. */
const FATHER = 'I6';
/** Kovács Zalán, 2023: no photo yet. */
const YOUNGEST = 'I41';

const hu = (key: MessageKey, values: Record<string, string | number> = {}) =>
  text('hu', key, values);
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const addScreen = (page: Page) => page.locator('section[data-photo-add]');
const viewScreen = (page: Page) => page.locator('section[data-photo-view]');
const savedBar = (page: Page) => page.locator('.saved');
const failure = (page: Page) => addScreen(page).locator('[data-failure]');

interface PhotoList {
  rev: number;
  photos: { id: string; main: boolean }[];
}

const photosOf = (member: Member, person: string) =>
  member.client.ok<PhotoList>('GET', `/api/people/${person}/photos`);

/** A name as the page puts it into a sentence: set apart for the bidirectional algorithm. */
const iso = (name: string) => `\u2068${name}\u2069`;

/** Counts the undos the page sends (none may go before "Igen, visszavonom"). */
function countUndos(page: Page): { sent: number } {
  const seen = { sent: 0 };
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/undo') {
      seen.sent += 1;
    }
  });
  return seen;
}

// --- pictures drawn by the test ------------------------------------------------------------

/**
 * A picture of two halves, red and blue: "upright" has red at the top.
 * Sideways (red left, blue right) is what a picture taken with the phone on
 * its side looks like before it is turned a quarter clockwise.
 */
async function drawn(
  page: Page,
  look: 'upright' | 'sideways',
  type: 'image/jpeg' | 'image/png',
  width: number,
  height: number,
): Promise<Buffer> {
  const bytes = await page.evaluate(
    async ({ look, type, width, height }) => {
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const context = canvas.getContext('2d');
      if (!context) throw new Error('no 2d context');
      context.fillStyle = '#1040e0';
      context.fillRect(0, 0, width, height);
      context.fillStyle = '#e01010';
      if (look === 'upright') context.fillRect(0, 0, width, height / 2);
      else context.fillRect(0, 0, width / 2, height);
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, type, 0.92));
      if (!blob) throw new Error('no picture');
      return [...new Uint8Array(await blob.arrayBuffer())];
    },
    { look, type, width, height },
  );
  return Buffer.from(bytes);
}

/**
 * The JPEG with an EXIF segment right after its start that says
 * "orientation 6": shown turned a quarter clockwise, as phones write it.
 */
function withOrientation6(jpeg: Buffer): Buffer {
  const tiff = Buffer.from(
    [
      '4d4d002a00000008', // big-endian TIFF, its first IFD at 8
      '0001', // one entry
      '0112000300000001' + '00060000', // Orientation (SHORT, one) = 6
      '00000000', // no next IFD
    ].join(''),
    'hex',
  );
  const payload = Buffer.concat([Buffer.from('Exif\0\0', 'latin1'), tiff]);
  const length = payload.length + 2;
  const app1 = Buffer.concat([Buffer.from([0xff, 0xe1, length >> 8, length & 0xff]), payload]);
  return Buffer.concat([jpeg.subarray(0, 2), app1, jpeg.subarray(2)]);
}

/** The start of a JPEG whose frame header claims 20000 x 20000 pixels (400 megapixels). */
function hugeFrame(): Buffer {
  return Buffer.from(
    [
      'ffd8', // start of image
      'ffc0' + '0011' + '08' + '4e20' + '4e20' + '03', // frame: 8 bits, 20000 high, 20000 wide, 3 parts
      '012200' + '021101' + '031101', // the three parts
      'ffd9', // end of image
    ].join(''),
    'hex',
  );
}

/**
 * Where a picture the site serves is red and blue: the colour of the middle
 * column near the top and near the bottom, and its size. Read in the page
 * (its cookie, its decoder, EXIF applied as the browser shows it).
 */
async function look(page: Page, url: string) {
  return page.evaluate(async (address) => {
    const response = await fetch(address);
    if (!response.ok) throw new Error(`${address}: ${response.status}`);
    const bitmap = await createImageBitmap(await response.blob());
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    const context = canvas.getContext('2d');
    if (!context) throw new Error('no 2d context');
    context.drawImage(bitmap, 0, 0);
    const colour = (y: number) => {
      const [r = 0, , b = 0] = context.getImageData(
        Math.floor(bitmap.width / 2),
        Math.floor(y),
        1,
        1,
      ).data;
      return r > 150 && b < 110 ? 'red' : b > 150 && r < 110 ? 'blue' : `rgb ${r} ${b}`;
    };
    return {
      top: colour(bitmap.height * 0.1),
      bottom: colour(bitmap.height * 0.9),
      width: bitmap.width,
      height: bitmap.height,
    };
  }, url);
}

/** The preview the add screen draws, read the same way. */
async function previewLook(page: Page) {
  const canvas = addScreen(page).locator('canvas[data-preview]');
  await expect(canvas).toBeVisible();
  return canvas.evaluate((element: HTMLCanvasElement) => {
    const context = element.getContext('2d');
    if (!context) throw new Error('no 2d context');
    const colour = (y: number) => {
      const [r = 0, , b = 0] = context.getImageData(
        Math.floor(element.width / 2),
        Math.floor(y),
        1,
        1,
      ).data;
      return r > 150 && b < 110 ? 'red' : b > 150 && r < 110 ? 'blue' : `rgb ${r} ${b}`;
    };
    return {
      top: colour(element.height * 0.1),
      bottom: colour(element.height * 0.9),
      tall: element.height > element.width,
    };
  });
}

const UPRIGHT = { top: 'red', bottom: 'blue' };

// --- getting around --------------------------------------------------------------------------

/** "Fénykép hozzáadása" on the person page, the way the family gets there. */
async function openAdd(page: Page, person: string): Promise<void> {
  await page.goto(`/person/${person}`);
  await page
    .getByRole('link', { name: hu('action.addPhoto'), exact: true })
    .first()
    .click();
  await expect(page).toHaveURL(new RegExp(`/person/${person}/photo$`));
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
}

/** "Fénykép kiválasztása": the real file chooser. */
async function choose(
  page: Page,
  file: { name: string; mimeType: string; buffer: Buffer },
): Promise<void> {
  const chooser = page.waitForEvent('filechooser');
  await addScreen(page).locator('[data-action="choose"]').first().click();
  await (await chooser).setFiles(file);
}

/** The new photo's id, once "A fénykép felkerült." is shown. */
async function done(page: Page): Promise<string> {
  const card = addScreen(page).locator('[data-done]');
  await expect(card).toBeVisible({ timeout: 30_000 });
  await expect(card.getByRole('heading', { name: hu('photo.done') })).toBeVisible();
  const id = (await card.getAttribute('data-done')) ?? '';
  expect(id).toMatch(/^[0-9a-f]{64}$/);
  return id;
}

/** A refusal the test causes on purpose: the browser notes its status in the console. */
function expectRefusal(problems: Problems, status: number, path: RegExp): void {
  problems.allow(new RegExp(`^${status} (GET|POST) https:\\/\\/[^/]+${path.source}`));
  problems.allow(new RegExp(`status of ${status} \\([^)]*\\) \\[https:\\/\\/[^/]+${path.source}`));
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
  // browser: no fault (as in the other specs).
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}(\/(avatar|thumb))?$/,
  );
});

test('a photo on its side is turned upright, made the main one, moved, removed and brought back', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  const before = await photosOf(member, HOME);
  expect(before.photos).toHaveLength(1);
  const [old] = before.photos.map((photo) => photo.id);

  await openAdd(page, HOME);
  await expect(addScreen(page)).toContainText(hu('photo.add.lead', { name: 'Kovács Zoltán' }));
  // The input takes what the server takes; the camera has a button and an
  // input of its own on a phone (photos-admin-hard-paths.spec.ts).
  const input = addScreen(page).locator('input[data-photo-input]');
  await expect(input).toHaveAttribute('accept', 'image/jpeg,image/png,image/webp');
  await expect(input).not.toHaveAttribute('capture');
  // No reload from here on: the page keeps this mark until it is loaded again.
  await page.evaluate(() => ((window as unknown as { __kept?: boolean }).__kept = true));

  const sideways = await drawn(page, 'sideways', 'image/jpeg', 300, 200);
  await choose(page, { name: 'oldalt.jpg', mimeType: 'image/jpeg', buffer: sideways });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  // As it was taken: lying on its side, wider than tall.
  await expect.poll(async () => (await previewLook(page)).tall).toBe(false);
  await button(page, hu('photo.rotate')).click();
  await expect(addScreen(page).locator('figure')).toHaveAttribute('data-rotation', '90');
  await expect.poll(() => previewLook(page)).toEqual({ ...UPRIGHT, tall: true });
  await ready(page);
  const audit = await auditScreen(page, 'photo-add', { maxStops: 60 });
  expect.soft(audit.problems, 'the add screen with a picture chosen').toEqual([]);
  await screenshot(page, testInfo, 'photo-add-turned');

  await button(page, hu('photo.add.save')).click();
  const added = await done(page);
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.photo'));
  await expect(button(savedBar(page), hu('action.undo'))).toBeVisible();
  await ready(page);
  const doneAudit = await auditScreen(page, 'photo-done', { maxStops: 60 });
  expect.soft(doneAudit.problems, 'the add screen when the photo is added').toEqual([]);
  await screenshot(page, testInfo, 'photo-added');

  // The server has it, turned, after the photo that was there; the main one stays.
  const after = await photosOf(member, HOME);
  expect(after.photos).toEqual([
    { id: old, main: true },
    { id: added, main: false },
  ]);
  expect(await look(page, `/api/media/${added}`)).toEqual({
    ...UPRIGHT,
    width: 200,
    height: 300,
  });
  expect(await look(page, `/api/media/${added}/thumb`)).toMatchObject(UPRIGHT);

  // In the gallery of the person page, second.
  await addScreen(page).locator('[data-action="open"]').click();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}$`));
  const gallery = page.locator('section[data-photos]').first();
  await expect(gallery.locator('li[data-photo]')).toHaveCount(2);
  await expect(gallery.locator('li[data-photo]').nth(1)).toHaveAttribute('data-photo', added);
  await expect(gallery.locator('li[data-photo]').first()).toContainText(hu('photo.gallery.main'));

  // Larger, at its own address: make it the main photo.
  await gallery.locator(`li[data-photo="${added}"] a`).click();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}/photos/${added}$`));
  await expect(viewScreen(page).locator('img')).toHaveAttribute('data-loaded', 'true');
  await expect(viewScreen(page)).toContainText(hu('photo.view.count', { n: 2, count: 2 }));
  await expect(page.getByRole('link', { name: hu('photo.view.prev') })).toBeVisible();
  await expect(page.getByRole('link', { name: hu('photo.view.next') })).toHaveCount(0);
  await ready(page);
  const viewAudit = await auditScreen(page, 'photo-view', { maxStops: 60 });
  expect.soft(viewAudit.problems, 'the large view for an editor').toEqual([]);
  await screenshot(page, testInfo, 'photo-view-editor');
  save(testInfo, 'photos-ui', {
    add: { problems: audit.problems, stops: audit.walk.stops },
    done: { problems: doneAudit.problems, stops: doneAudit.walk.stops },
    view: { problems: viewAudit.problems, stops: viewAudit.walk.stops },
  });

  await button(page, hu('photo.view.makeMain')).click();
  await expect(viewScreen(page).locator('[data-main]')).toContainText(hu('photo.view.isMain'));
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.photos'));
  await expect(viewScreen(page)).toContainText(hu('photo.view.count', { n: 1, count: 2 }));
  expect((await photosOf(member, HOME)).photos).toEqual([
    { id: added, main: true },
    { id: old, main: false },
  ]);

  // Everywhere the person's face is shown, the new main photo, upright, without a reload.
  await page.goBack();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}$`));
  await expect(page.locator('main img.photo').first()).toHaveAttribute(
    'src',
    new RegExp(`/api/media/${added}/`),
  );
  await page
    .getByRole('link', { name: hu('person.showTree') })
    .first()
    .click();
  await expect(card(page, HOME).first().locator('image.photo')).toHaveAttribute(
    'href',
    `/api/media/${added}/avatar`,
  );
  expect(await look(page, `/api/media/${added}/avatar`)).toMatchObject(UPRIGHT);
  await ready(page);
  await screenshot(page, testInfo, 'photo-main-tree');

  // The order: the old photo moved in front again (and so the main one).
  await page.goto(`/person/${HOME}/photos/${old}`);
  await expect(viewScreen(page)).toContainText(hu('photo.view.count', { n: 2, count: 2 }));
  await page.evaluate(() => ((window as unknown as { __kept?: boolean }).__kept = true));
  await button(page, hu('photo.view.earlier')).click();
  await expect(viewScreen(page)).toContainText(hu('photo.view.count', { n: 1, count: 2 }));
  await expect(viewScreen(page).locator('[data-main]')).toBeVisible();
  await expect(button(page, hu('photo.view.later'))).toBeFocused();
  expect((await photosOf(member, HOME)).photos).toEqual([
    { id: old, main: true },
    { id: added, main: false },
  ]);

  // Removed, with a question that says it can be taken back; then taken back.
  await page.getByRole('link', { name: hu('photo.view.next') }).click();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}/photos/${added}$`));
  await button(page, hu('photo.view.remove')).click();
  const confirm = viewScreen(page).locator('[data-confirm="remove-photo"]');
  await expect(confirm).toContainText(hu('photo.remove.question', { name: 'Kovács Zoltán' }));
  await expect(confirm).toContainText(hu('photo.remove.undo'));
  await screenshot(page, testInfo, 'photo-remove-confirm');
  await button(confirm, hu('photo.remove.yes')).click();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}$`));
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.photoRemoved'));
  await expect(page.locator('section[data-photos] li[data-photo]')).toHaveCount(1);
  expect((await photosOf(member, HOME)).photos).toEqual([{ id: old, main: true }]);

  // Visszavonás asks first, naming the photo that comes back; nothing is sent before "Igen".
  const question = await askUndo(page, button(savedBar(page), hu('action.undo')));
  await expect(question.locator('[data-undo-what]')).toHaveText(
    hu('undo.confirm.photoRemoved', { name: iso('Kovács Zoltán') }),
  );
  await expect(question).toContainText(hu('undo.confirm.after.photoRemoved'));
  expect(undos.sent).toBe(0);
  await answerUndo(page);
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  expect(undos.sent).toBe(1);
  await expect(page.locator('section[data-photos] li[data-photo]')).toHaveCount(2);
  expect((await photosOf(member, HOME)).photos).toEqual([
    { id: old, main: true },
    { id: added, main: false },
  ]);
  expect(
    await page.evaluate(() => (window as unknown as { __kept?: boolean }).__kept === true),
    'no reload since the order was changed',
  ).toBe(true);
});

test('Visszavonás after a photo was added asks first: "Nem" keeps it, "Igen" takes it off', async ({
  page,
  site,
}, testInfo) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  const undos = countUndos(page);
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([]);

  await openAdd(page, YOUNGEST);
  await choose(page, {
    name: 'unoka.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'upright', 'image/jpeg', 240, 320),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await button(page, hu('photo.add.save')).click();
  const added = await done(page);
  await expect(savedBar(page)).toContainText(pattern('hu', 'saved.photo'));
  const barUndo = button(savedBar(page), hu('action.undo'));

  // The question names the photo case: it comes off his page, and adding
  // it again is the only way back.
  const dialog = await askUndo(page, barUndo);
  await expect(dialog.locator('[data-undo-what]')).toHaveText(
    hu('undo.confirm.photoAdded', { name: iso('Kovács Zalán') }),
  );
  await expect(dialog).toContainText(hu('undo.confirm.after.photoAdded'));
  await ready(page);
  await screenshot(page, testInfo, 'undo-confirm-photo');

  // "Nem, maradjon így": nothing sent; the photo is still his on the server.
  await answerUndo(page, { answer: 'no' });
  await expect(barUndo).toBeFocused();
  expect(undos.sent).toBe(0);
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([{ id: added, main: true }]);
  await expect(addScreen(page).locator('[data-done]')).not.toHaveAttribute('data-undone', 'true');

  // Asked again, "Igen, visszavonom": off his page, on the server too.
  await pressUndo(page, barUndo);
  await expect(savedBar(page)).toContainText(hu('saved.undone'));
  await expect(addScreen(page).locator('[data-undone="true"]')).toBeVisible();
  expect(undos.sent).toBe(1);
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([]);

  // The "Utolsó módosítás" line after a reload (the bar is gone): the
  // server's operation gives the same sentence; "Nem" sends nothing.
  await openAdd(page, YOUNGEST);
  await choose(page, {
    name: 'unoka2.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'upright', 'image/jpeg', 200, 300),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await button(page, hu('photo.add.save')).click();
  const second = await done(page);
  // A fresh page (the bar lives in the page only); the copy of the tree is
  // fetched in full first, so that leaving cancels nothing.
  await ready(page);
  await page.goto(`/person/${YOUNGEST}`);
  await expect(savedBar(page)).toHaveCount(0);
  const lineUndo = page.locator('p.change [data-undo]');
  await askUndo(page, lineUndo);
  await expect(undoDialog(page).locator('[data-undo-what]')).toHaveText(
    hu('undo.confirm.photoAdded', { name: iso('Kovács Zalán') }),
  );
  await answerUndo(page, { answer: 'no' });
  expect(undos.sent).toBe(1);
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([{ id: second, main: true }]);
});

test('a JPEG whose EXIF says it is turned, and a PNG, come out upright', async ({ page, site }) => {
  test.setTimeout(90_000);
  const { member } = await signIn(site, page);
  await openAdd(page, YOUNGEST);
  // Stored lying down (red left); the EXIF orientation says "turn a quarter clockwise".
  const turned = withOrientation6(await drawn(page, 'sideways', 'image/jpeg', 240, 160));
  await choose(page, { name: 'telefon.jpg', mimeType: 'image/jpeg', buffer: turned });
  await expect.poll(() => previewLook(page)).toEqual({ ...UPRIGHT, tall: true });
  await button(page, hu('photo.add.save')).click();
  const fromPhone = await done(page);
  expect(await look(page, `/api/media/${fromPhone}`)).toEqual({
    ...UPRIGHT,
    width: 160,
    height: 240,
  });
  // His first photo is his main one, and the tree card shows it.
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([{ id: fromPhone, main: true }]);

  // "Újabb fénykép hozzáadása": a PNG, as it is.
  await button(addScreen(page), hu('photo.done.another')).click();
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
  const png = await drawn(page, 'upright', 'image/png', 180, 260);
  await choose(page, { name: 'rajz.png', mimeType: 'image/png', buffer: png });
  await expect.poll(() => previewLook(page)).toEqual({ ...UPRIGHT, tall: true });
  await button(page, hu('photo.add.save')).click();
  const drawing = await done(page);
  expect(await look(page, `/api/media/${drawing}`)).toEqual({
    ...UPRIGHT,
    width: 180,
    height: 260,
  });
  expect((await photosOf(member, YOUNGEST)).photos.map((photo) => photo.id)).toEqual([
    fromPhone,
    drawing,
  ]);
});

test('every refusal says its own sentence, and Próbálja újra keeps the file', async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  await openAdd(page, FATHER);
  const sends: string[] = [];
  page.on('request', (request) => {
    if (request.url().includes('/api/media/upload')) sends.push(request.method());
  });

  // Not a picture, whatever its name says: refused by the page, nothing sent.
  await choose(page, {
    name: 'level.jpg',
    mimeType: 'image/jpeg',
    buffer: Buffer.from('Kedves Mária! Ez egy levél, nem fénykép.', 'utf8'),
  });
  await expect(failure(page)).toHaveAttribute('data-failure', 'photo-format');
  await expect(failure(page)).toHaveText(hu('photo.error.unknown'));
  await expect(failure(page)).toBeFocused();
  await expect(button(page, hu('photo.add.chooseOther'))).toBeVisible();
  await screenshot(page, testInfo, 'photo-refused-not-a-picture');

  // Larger than 32 MB, and not a picture this browser can open and make smaller.
  await choose(page, {
    name: 'nagy.jpg',
    mimeType: 'image/jpeg',
    buffer: Buffer.concat([Buffer.from([0xff, 0xd8, 0xff]), Buffer.alloc(33 * 1024 * 1024)]),
  });
  await expect(failure(page)).toHaveAttribute('data-failure', 'photo-too-large', {
    timeout: 20_000,
  });
  await expect(failure(page)).toHaveText(hu('photo.error.tooLarge'));

  // A picture of 400 megapixels: said before a byte leaves.
  await choose(page, { name: 'panorama.jpg', mimeType: 'image/jpeg', buffer: hugeFrame() });
  await expect(failure(page)).toHaveAttribute('data-failure', 'photo-too-many-pixels');
  await expect(failure(page)).toHaveText(hu('photo.error.tooManyPixels'));
  expect(sends, 'none of the three was sent').toEqual([]);

  // A damaged JPEG (cut off after its first part): the server says so.
  expectRefusal(problems, 422, /\/api\/media\/upload\?/);
  const whole = await drawn(page, 'upright', 'image/jpeg', 400, 300);
  await choose(page, {
    name: 'felbe.jpg',
    mimeType: 'image/jpeg',
    buffer: whole.subarray(0, Math.floor(whole.length * 0.4)),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await button(page, hu('photo.add.save')).click();
  await expect(failure(page)).toHaveAttribute('data-failure', 'photo-damaged');
  await expect(failure(page)).toHaveText(hu('photo.error.damaged'));
  expect(sends).toEqual(['POST']);

  // The connection breaks while the photo is on its way: the file stays,
  // and Próbálja újra sends it (turned as it was) once more, once.
  const good = await drawn(page, 'sideways', 'image/jpeg', 300, 200);
  await choose(page, { name: 'jo.jpg', mimeType: 'image/jpeg', buffer: good });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  await button(page, hu('photo.rotate')).click();
  problems.allow(/^net::ERR_INTERNET_DISCONNECTED POST https:\/\/[^/]+\/api\/media\/upload\?/);
  problems.allow(/ERR_INTERNET_DISCONNECTED/);
  await page.route('**/api/media/upload?*', (route) => route.abort('internetdisconnected'), {
    times: 1,
  });
  await button(page, hu('photo.add.save')).click();
  await expect(failure(page)).toHaveAttribute('data-failure', 'network');
  await expect(failure(page)).toHaveText(hu('photo.error.network'));
  await expect(addScreen(page).locator('canvas[data-preview]')).toBeVisible();
  await expect(addScreen(page).locator('figure')).toHaveAttribute('data-rotation', '90');
  await screenshot(page, testInfo, 'photo-network-lost');
  const retry = addScreen(page).locator('[data-action="save"]');
  await expect(retry).toHaveText(hu('common.retry'));
  // Pressed twice in a row: the second press, while it is on its way, does nothing.
  await retry.dblclick();
  const sent = await done(page);
  expect(sends).toEqual(['POST', 'POST', 'POST']);
  expect(await look(page, `/api/media/${sent}`)).toMatchObject({ ...UPRIGHT, height: 300 });
  const father = await photosOf(member, FATHER);
  expect(father.photos.map((photo) => photo.id)).toContain(sent);
  expect(father.photos).toHaveLength(2);
});

test('a busy server is waited for by the page, and an ended session is said kindly', async ({
  page,
  site,
  problems,
}, testInfo) => {
  test.setTimeout(120_000);
  const { member } = await signIn(site, page);
  await openAdd(page, YOUNGEST);

  // "Most más fényképek feldolgozása folyik": the page waits the second the
  // server names, says so, and sends again by itself.
  expectRefusal(problems, 503, /\/api\/media\/upload\?/);
  await page.route(
    '**/api/media/upload?*',
    (route) =>
      route.fulfill({
        status: 503,
        contentType: 'application/json',
        headers: { 'Retry-After': '2' },
        body: JSON.stringify({ error: { code: 'photo-busy', retryAfter: 2 } }),
      }),
    { times: 1 },
  );
  await choose(page, {
    name: 'csalad.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'upright', 'image/jpeg', 200, 260),
  });
  await button(page, hu('photo.add.save')).click();
  const waiting = addScreen(page).locator('[data-waiting]');
  await expect(waiting).toBeVisible();
  await expect(waiting).toContainText(/\d másodperc múlva magától újra megpróbálja/);
  await screenshot(page, testInfo, 'photo-busy-waiting');
  const first = await done(page);
  expect((await photosOf(member, YOUNGEST)).photos).toEqual([{ id: first, main: true }]);

  // The session ends while the photo is on its way (here: the cookie is gone).
  await button(addScreen(page), hu('photo.done.another')).click();
  await choose(page, {
    name: 'masik.jpg',
    mimeType: 'image/jpeg',
    buffer: await drawn(page, 'sideways', 'image/jpeg', 260, 200),
  });
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
  expectRefusal(problems, 401, /\/api\//);
  await page.context().clearCookies();
  await button(page, hu('photo.add.save')).click();
  await expect(failure(page)).toHaveAttribute('data-failure', 'not-signed-in');
  await expect(failure(page)).toHaveText(hu('photo.error.signedOut'));
  await screenshot(page, testInfo, 'photo-signed-out');
  await button(page, hu('photo.signedOut.ok')).click();
  await expect(addScreen(page)).toHaveCount(0);
  // The signed-out screen asks who is there; the test's sign-in below cuts that short.
  problems.allow(/^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/me$/);

  // Signed in again: the screen says that the file did not survive it.
  await site.signIn(page.context(), member);
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page).locator('[data-lost]')).toHaveText(hu('photo.add.lost'));
  expect((await photosOf(member, YOUNGEST)).photos).toHaveLength(1);
  // Once: the next visit starts afresh.
  await page.goto(`/person/${YOUNGEST}`);
  await page.goto(`/person/${YOUNGEST}/photo`);
  await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
  await expect(addScreen(page).locator('[data-lost]')).toHaveCount(0);
});

test('a viewer sees the photos and no control that changes them', async ({
  page,
  site,
}, testInfo) => {
  const admin = await site.bootstrapAdmin();
  const viewer = await site.member(admin, {
    name: 'Kovács Zoltán',
    person: HOME,
    role: 'viewer',
  });
  await site.signIn(page.context(), viewer);
  await page.goto(`/person/${HOME}`);
  await expect(page.locator('main h1').first()).toBeVisible();
  const gallery = page.locator('section[data-photos]').first();
  await expect(gallery.locator('li[data-photo]')).toHaveCount(1);
  await expect(page.getByText(hu('action.addPhoto'))).toHaveCount(0);
  await expect(page.locator('[data-action="photo"], [data-action="photo-tile"]')).toHaveCount(0);

  await gallery.locator('li[data-photo] a').first().click();
  await expect(page).toHaveURL(new RegExp(`/person/${HOME}/photos/[0-9a-f]{64}$`));
  await expect(viewScreen(page).locator('img')).toHaveAttribute('data-loaded', 'true');
  await expect(viewScreen(page).locator('[data-editing]')).toHaveCount(0);
  for (const key of [
    'photo.view.makeMain',
    'photo.view.earlier',
    'photo.view.later',
    'photo.view.remove',
  ] as const) {
    await expect(page.getByRole('button', { name: hu(key) })).toHaveCount(0);
  }
  await ready(page);
  const audit = await auditScreen(page, 'photo-view-viewer', { maxStops: 40 });
  expect.soft(audit.problems, 'the large view for a viewer').toEqual([]);
  await screenshot(page, testInfo, 'photo-view-viewer');

  // The address of the add screen leads nowhere for a viewer.
  await page.goto(`/person/${HOME}/photo`);
  await expect(page.locator('main h1').first()).toBeVisible();
  await expect(page.locator('input[type="file"]')).toHaveCount(0);
  await expect(page.locator('[data-action="choose"]')).toHaveCount(0);
  await expect(page.locator('[data-refused="viewer"]')).toHaveText(hu('edit.viewer'));
});
