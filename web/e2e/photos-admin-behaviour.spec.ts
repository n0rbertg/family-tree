// Photos and administration, part two: the whole walk-through as one
// continuous test in Hungarian and English on both windows (open an invite →
// land on yourself → add a parent with the duplicate prompt → add a photo,
// turned → undo → switch language → re-open the old invite → the
// expired-invite page), and the promised behaviour around photos and
// administration:
//
//   - the upload-abuse list, as the page meets it: too
//     large, 100 megapixels, a progressive 60-megapixel JPEG, a 16-bit PNG,
//     HEIC, SVG, a polyglot, a phone photo lying on its side with GPS in its
//     EXIF; each gets its sentence or comes out clean, the server stays up,
//     and the next ordinary upload works;
//   - two uploads started at the same moment from two browsers;
//   - an upload cut off by a restart of the server, sent again with the file
//     kept;
//   - the admin window closing in the middle of an admin form: the action is
//     carried out after the password, nothing typed is lost;
//   - a tree imported while another member has a form open: their save is
//     told in a sentence, and nothing lands on a different person;
//   - the invite link never appears in an address, the console, storage, or
//     a request other than the join call;
//   - questions take the focus and give it back.
//
// Every page is watched for CSP violations, console errors and failed
// requests (support/app.ts). Screenshots: $E2E_OUT/screenshots/photos-admin-*.
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import type { Locator, Page, Request, TestInfo } from '@playwright/test';
import type { Lang, MessageKey } from '../src/lib/i18n';
import { ADMIN_PASSWORD, OUT, expect, test, type Member, type Problems } from './support/app';
import {
  UPRIGHT,
  drawn,
  heic,
  jpegFrame,
  look,
  png16,
  polyglot,
  svg,
  withOrientation6,
} from './support/pictures';
import { CONTROL_URL, ORIGIN } from './support/settings';

/** What the stand-in's control listener says about the server (support/app.ts). */
interface State {
  running: boolean;
}
import { pattern, text } from './support/texts';
import { answerUndo, askUndo } from './support/undo';
import { HOME, card, focused, ready, signIn } from './support/walk';

/** Kovács Dóra, 1990: no father recorded (testdata/fixtures/small.ged). */
const DORA = 'I30';
/** Kovács János, 1939–†2010. */
const FATHER = 'I6';
/** Kovács István, 1912–†1987: I1, an id the imported file uses too. */
const FIRST = 'I1';
/** Kovács Zalán, 2023: no photo yet. */
const YOUNGEST = 'I41';
/** Kovács Máté, 2000: no photo yet. */
const MATE = 'I37';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);
const hu = sayIn('hu');

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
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
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const addScreen = (page: Page) => page.locator('section[data-photo-add]');
const failure = (page: Page) => addScreen(page).locator('[data-failure]');
const savedBar = (page: Page) => page.locator('.saved');
const prompt = (page: Page) => page.locator('form[data-prompt]');
const action = (scope: Page | Locator, name: string) =>
  scope.locator(`[data-action="${name}"]`).first();
const joinButton = (page: Page) => page.getByRole('button', { name: /^Belépés\s*\/\s*Sign in$/ });
const editForm = (page: Page) => page.locator('form.edit');
const addForm = (page: Page) => page.locator('form.add');
const box = (page: Page, field: string, label: string) =>
  page.locator(`form [data-field="${field}"]`).getByLabel(label, { exact: true });

async function shot(page: Page, testInfo: TestInfo, name: string): Promise<void> {
  await ready(page);
  const file = join(OUT, 'screenshots', `photos-admin-${name}.${testInfo.project.name}.png`);
  mkdirSync(dirname(file), { recursive: true });
  await page.screenshot({ path: file, scale: 'css', animations: 'disabled' });
}

function save(name: string, testInfo: TestInfo, data: unknown): void {
  const file = join(OUT, 'measurements', `photos-admin-${name}.${testInfo.project.name}.json`);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}

/** Refusals of a route that the test causes on purpose: the browser notes each in its console. */
function expectRefusals(problems: Problems, path: RegExp): void {
  problems.allow(new RegExp(`^\\d{3} (GET|POST) https:\\/\\/[^/]+${path.source}`));
  problems.allow(new RegExp(`status of \\d{3} \\([^)]*\\) \\[https:\\/\\/[^/]+${path.source}`));
}

/** "Fénykép kiválasztása" (or "Másik fénykép választása"): the real file chooser. */
async function choose(
  page: Page,
  file: { name: string; mimeType: string; buffer: Buffer },
): Promise<void> {
  const chooser = page.waitForEvent('filechooser');
  await addScreen(page).locator('[data-action="choose"]').first().click();
  await (await chooser).setFiles(file);
}

/** The new photo's id, once "A fénykép felkerült." is shown. */
async function done(page: Page, timeout = 60_000): Promise<string> {
  const doneCard = addScreen(page).locator('[data-done]');
  await expect(doneCard).toBeVisible({ timeout });
  const id = (await doneCard.getAttribute('data-done')) ?? '';
  expect(id).toMatch(/^[0-9a-f]{64}$/);
  return id;
}

interface PhotoList {
  rev: number;
  photos: { id: string; main: boolean }[];
}
const photosOf = (member: Member, person: string) =>
  member.client.ok<PhotoList>('GET', `/api/people/${person}/photos`);

/** The bytes of a stored photo, read by the page with its own cookie. */
async function storedBytes(page: Page, id: string): Promise<Buffer> {
  const bytes = await page.evaluate(async (photo) => {
    const answer = await fetch(`/api/media/${photo}`);
    return [...new Uint8Array(await answer.arrayBuffer())];
  }, id);
  return Buffer.from(bytes);
}

/** The server answers. */
async function serverUp(page: Page): Promise<void> {
  expect(await page.evaluate(async () => (await fetch('/healthz')).status)).toBe(200);
}

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the
  // browser (as in the other specs).
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}(\/(avatar|thumb))?$/,
  );
  // An admin action that meets a closed admin window is answered 403
  // step-up-required: that is how the page learns to ask for the password.
  problems.allow(/^403 (GET|POST) https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+$/);
  problems.allow(
    /^Failed to load resource: the server responded with a status of 403 \(Forbidden\) \[https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+\]$/,
  );
});

// --- the whole walk-through -----------------------------------------------------------------

/** Everything a browser sends, and everything it says or keeps, for looking for the token. */
function watchToken(page: Page) {
  const requests: { method: string; url: string; body: string }[] = [];
  const said: string[] = [];
  const addresses: string[] = [];
  page.on('request', (request: Request) =>
    requests.push({ method: request.method(), url: request.url(), body: request.postData() ?? '' }),
  );
  page.on('console', (message) => said.push(message.text()));
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame()) addresses.push(frame.url());
  });
  return {
    requests,
    said,
    addresses,
    async kept(): Promise<string> {
      if (!page.url().startsWith(ORIGIN)) return '';
      return page.evaluate(() =>
        JSON.stringify({
          url: location.href,
          history: history.state as unknown,
          local: { ...localStorage },
          session: { ...sessionStorage },
          cookies: document.cookie,
          title: document.title,
        }),
      );
    },
  };
}

test.describe('the whole walk-through', () => {
  test.use({ tree: 'small' });
  for (const lang of ['hu', 'en'] as const) {
    test(`invite, yourself, a parent, a photo turned, undo, language, the old invite (${lang})`, async ({
      page,
      site,
    }, testInfo) => {
      test.setTimeout(300_000);
      const phone = isPhone(testInfo);
      const say = sayIn(lang);
      const other: Lang = lang === 'hu' ? 'en' : 'hu';
      const later = sayIn(other);
      const step = (n: number, name: string) => shot(page, testInfo, `walk-${lang}-${n}-${name}`);
      const admin = await site.bootstrapAdmin();
      const { account, invite } = await site.createAccount(admin, {
        name: 'Kovács Dóra',
        person: DORA,
        lang,
        textSize: 'normal',
      });
      const watched = watchToken(page);

      // 1. The invite: one big bilingual button.
      await page.goto(invite.link);
      await expect(joinButton(page)).toBeVisible();
      await step(1, 'invite');
      await joinButton(page).click();

      // 2. On herself.
      await expect(page).toHaveURL(`${ORIGIN}/`);
      await expect(focused(page)).toHaveAttribute('data-person', DORA);
      await expect(page.locator('html')).toHaveAttribute('lang', lang);
      await step(2, 'yourself');

      // 3. Her father, through the dashed card; the tree offers the three
      // Kovács Istváns it has, and none of them is he.
      await page.locator('.tree[data-focus] .ghost[data-ghost="father"]').click();
      await expect(page).toHaveURL(new RegExp(`/person/${DORA}/add/father$`));
      await box(page, 'given', say('edit.given')).pressSequentially('Istvan');
      const cards = addForm(page).locator('.suggestions li');
      await expect(cards).toHaveCount(3);
      await step(3, 'duplicate-prompt');
      for (let left = 3; left > 0; left -= 1) {
        await button(cards.first(), say('add.dup.no')).click();
        await expect(cards).toHaveCount(left - 1);
      }
      await box(page, 'birth', say('edit.year')).fill('1963');
      await page.locator('[data-action="save"]').click();
      await expect(page).toHaveURL(/\/tree\/I\d+$/);
      const father = new URL(page.url()).pathname.split('/').pop() ?? '';
      await expect(focused(page)).toHaveAttribute('data-person', father);
      await expect(savedBar(page)).toContainText(pattern(lang, 'saved.added'));
      await step(4, 'parent-added');

      // 4. A photo of herself, taken with the phone on its side: turned upright.
      await card(page, DORA).first().click();
      await expect(focused(page)).toHaveAttribute('data-person', DORA);
      if (phone) {
        await page.locator('a.peek').click();
        await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
      }
      await page.locator('[data-action="photo"]:visible').first().click();
      await expect(page).toHaveURL(new RegExp(`/person/${DORA}/photo$`));
      await choose(page, {
        name: 'IMG_2024.jpg',
        mimeType: 'image/jpeg',
        buffer: await drawn(page, 'sideways', 'image/jpeg', 480, 320),
      });
      await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
      await button(page, say('photo.rotate')).click();
      await expect(addScreen(page).locator('figure')).toHaveAttribute('data-rotation', '90');
      await step(5, 'photo-turned');
      await action(addScreen(page), 'save').click();
      const photo = await done(page);
      await expect(savedBar(page)).toContainText(pattern(lang, 'saved.photo'));
      expect(await look(page, `/api/media/${photo}`)).toMatchObject({ ...UPRIGHT, width: 320 });
      expect((await photosOf(admin, DORA)).photos).toEqual([{ id: photo, main: true }]);
      await step(6, 'photo-added');

      // 5. Visszavonás: it asks first, naming the photo case, and sends
      // nothing before "Igen, visszavonom"; then the photo is off her page.
      const undos = countUndos(page);
      const question = await askUndo(page, button(savedBar(page), say('action.undo')), { lang });
      await expect(question.locator('[data-undo-what]')).toHaveText(
        say('undo.confirm.photoAdded', {
          name: `\u2068${lang === 'hu' ? 'Kovács Dóra' : 'Dóra Kovács'}\u2069`,
        }),
      );
      expect(undos.sent).toBe(0);
      await answerUndo(page, { lang });
      await expect(savedBar(page)).toContainText(say('saved.undone'));
      expect(undos.sent).toBe(1);
      await expect(addScreen(page).locator('[data-undone="true"]')).toBeVisible();
      expect((await photosOf(admin, DORA)).photos).toEqual([]);
      await step(7, 'undone');

      // 6. The other language: the page, and the account. On a phone the
      // photo and person screens are sheets; the switch is on the tree behind.
      if (phone) {
        // The photo sheet closes onto her page, her page onto the tree.
        await page.getByRole('link', { name: say('person.close') }).click();
        await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
        await page.getByRole('link', { name: say('person.close') }).click();
        await expect(focused(page)).toHaveAttribute('data-person', DORA);
      }
      await page.getByRole('button', { name: other === 'en' ? 'English' : 'Magyar' }).click();
      await expect(page.locator('html')).toHaveAttribute('lang', other);
      await expect.poll(async () => (await site.account(admin, account.id)).lang).toBe(other);
      if (phone) await page.goto(`/person/${DORA}`);
      else await action(addScreen(page), 'open').click();
      await expect(page).toHaveURL(new RegExp(`/person/${DORA}$`));
      await expect(page.locator('main h1').first()).toBeVisible();
      await step(8, 'other-language');

      // 7. The old message opened again on this device: it just goes on.
      await page.goto(invite.link);
      await expect(page).toHaveURL(`${ORIGIN}/`);
      await expect(focused(page)).toHaveAttribute('data-person', DORA);
      await expect(joinButton(page)).toHaveCount(0);
      expect((await site.account(admin, account.id)).devices).toBe(1);

      // 8. The administrator sent her a new invite (a new phone); the old one,
      // opened on another device, is the personal "expired" page.
      await site.newInvite(admin, account.id);
      const device = await site.newDevice({ locale: other === 'en' ? 'en-GB' : 'hu-HU' });
      const watchedThere = watchToken(device);
      await device.goto(invite.link);
      await joinButton(device).click();
      await expect(
        device.getByRole('heading', {
          level: 1,
          name: later('invite.expired.title', { name: 'Kovács Dóra' }),
        }),
      ).toBeVisible();
      expect(device.url()).toBe(`${ORIGIN}/join`);
      expect(await device.context().cookies()).toEqual([]);
      await shot(device, testInfo, `walk-${lang}-9-expired`);

      // The link: in no address after arrival, no console line, no storage,
      // and in no request but the join call (its body).
      for (const seen of [watched, watchedThere]) {
        // (The test itself opens the link twice; the page must not keep it.)
        const kept = seen.addresses.filter((a) => a !== invite.link);
        expect(kept.length).toBeGreaterThan(0);
        expect(kept.some((a) => a.includes(invite.token))).toBe(false);
        expect(seen.said.some((line) => line.includes(invite.token))).toBe(false);
        expect(await seen.kept()).not.toContain(invite.token);
        const carrying = seen.requests.filter(
          (r) => r.url.includes(invite.token) || r.body.includes(invite.token),
        );
        expect(carrying.map((r) => `${r.method} ${new URL(r.url).pathname}`)).toEqual([
          'POST /api/join',
        ]);
        expect(carrying[0]?.url).not.toContain(invite.token);
      }
      expect(await watchedThere.kept()).not.toContain(invite.token);
      expect(await site.logs()).not.toContain(invite.token);
    });
  }
});

// --- photos: the upload-abuse list --------------------------------------------------------------

test.describe('photos', () => {
  test.use({ tree: 'small' });

  test('the upload-abuse list: each gets its sentence or comes out clean, the server stays up', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.setTimeout(300_000);
    const { member } = await signIn(site, page);
    expectRefusals(problems, /\/api\/media\/upload\?/);
    await page.goto(`/person/${YOUNGEST}/photo`);
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
    const sends: string[] = [];
    page.on('request', (request) => {
      if (request.url().includes('/api/media/upload')) sends.push(request.method());
    });
    const results: Record<string, string> = {};
    /** The file is refused with this sentence; `sent`: by the server, after it was sent. */
    const refused = async (
      name: string,
      file: { name: string; mimeType: string; buffer: Buffer },
      key: MessageKey,
      sent: boolean,
    ) => {
      const before = sends.length;
      await choose(page, file);
      if (sent) {
        await expect(addScreen(page)).toHaveAttribute('data-stage', /ready|failed/);
        if ((await addScreen(page).getAttribute('data-stage')) === 'ready') {
          await action(addScreen(page), 'save').click();
        }
      }
      await expect(failure(page)).toHaveText(hu(key), { timeout: 30_000 });
      await expect(failure(page)).toBeFocused();
      expect(sends.length - before, `${name}: sent`).toBe(sent ? 1 : 0);
      results[name] = (await failure(page).getAttribute('data-failure')) ?? '';
      await serverUp(page);
    };

    // Too large for the site (32 MB), and not a picture this browser can
    // open and make smaller: said before a byte leaves.
    await refused(
      'oversized',
      {
        name: 'nagy.jpg',
        mimeType: 'image/jpeg',
        buffer: Buffer.concat([Buffer.from([0xff, 0xd8, 0xff]), Buffer.alloc(33 * 1024 * 1024)]),
      },
      'photo.error.tooLarge',
      false,
    );
    // 100 megapixels, the page's own limit: sent. In full colour (4:4:4)
    // it needs more memory than the server may use: too big to decode.
    await refused(
      '100-megapixels',
      {
        name: 'panorama.jpg',
        mimeType: 'image/jpeg',
        buffer: jpegFrame(10_000, 10_000, false, '4:4:4'),
      },
      'photo.error.tooManyPixels',
      true,
    );
    await shot(page, testInfo, 'abuse-100mp');
    // The same size as a camera writes it (4:2:0) fits the server's budget,
    // but this file is only its header: damaged.
    await refused(
      '100-megapixels-cut-off',
      { name: 'panorama2.jpg', mimeType: 'image/jpeg', buffer: jpegFrame(10_000, 10_000) },
      'photo.error.damaged',
      true,
    );
    // A progressive JPEG of 60 megapixels (the server cannot decode it within its memory budget).
    await refused(
      'progressive-60mp',
      { name: 'szkennelt.jpg', mimeType: 'image/jpeg', buffer: jpegFrame(7_746, 7_746, true) },
      'photo.error.tooManyPixels',
      true,
    );
    // HEIC that this browser cannot open, and an SVG: the page names them.
    await refused(
      'heic',
      { name: 'IMG_0001.HEIC', mimeType: 'image/heic', buffer: heic() },
      'photo.error.heif',
      false,
    );
    await refused(
      'svg',
      { name: 'rajz.svg', mimeType: 'image/svg+xml', buffer: svg() },
      'photo.error.svg',
      false,
    );

    // A PNG of 16 bits per channel: an ordinary photo for the site.
    await choose(page, { name: 'szkenner.png', mimeType: 'image/png', buffer: png16(120, 160) });
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
    await action(addScreen(page), 'save').click();
    const deep = await done(page);
    expect(await look(page, `/api/media/${deep}`)).toEqual({ ...UPRIGHT, width: 120, height: 160 });
    results['16-bit-png'] = 'added';
    await serverUp(page);

    // A polyglot: a real JPEG with a script in a comment, a web page and a
    // ZIP after its end. What is stored is a clean JPEG of the picture alone.
    await action(addScreen(page), 'another').click();
    const sly = polyglot(await drawn(page, 'upright', 'image/jpeg', 200, 260));
    await choose(page, { name: 'kep.jpg', mimeType: 'image/jpeg', buffer: sly });
    await action(addScreen(page), 'save').click();
    const clean = await done(page);
    const stored = await storedBytes(page, clean);
    expect(stored.subarray(0, 2).toString('hex')).toBe('ffd8');
    expect(stored.subarray(-2).toString('hex')).toBe('ffd9');
    for (const word of ['script', '<html', 'PK\u0003\u0004', 'payload']) {
      expect(stored.includes(Buffer.from(word, 'latin1')), word).toBe(false);
    }
    results.polyglot = 'added, clean';
    await serverUp(page);

    // A phone photo lying on its side, with GPS in its EXIF: upright, and
    // nothing of the EXIF kept.
    await action(addScreen(page), 'another').click();
    const fromPhone = withOrientation6(await drawn(page, 'sideways', 'image/jpeg', 300, 200));
    await choose(page, { name: 'IMG_20241224.jpg', mimeType: 'image/jpeg', buffer: fromPhone });
    await action(addScreen(page), 'save').click();
    const turned = await done(page);
    expect(await look(page, `/api/media/${turned}`)).toEqual({
      ...UPRIGHT,
      width: 200,
      height: 300,
    });
    const turnedBytes = await storedBytes(page, turned);
    expect(turnedBytes.includes(Buffer.from('Exif', 'latin1'))).toBe(false);
    results['rotated-phone-photo'] = 'added upright, no EXIF';
    await serverUp(page);

    // And the next ordinary upload works.
    await action(addScreen(page), 'another').click();
    await choose(page, {
      name: 'csalad.jpg',
      mimeType: 'image/jpeg',
      buffer: await drawn(page, 'upright', 'image/jpeg', 300, 400),
    });
    await action(addScreen(page), 'save').click();
    const last = await done(page);
    expect((await photosOf(member, YOUNGEST)).photos.map((p) => p.id)).toEqual([
      deep,
      clean,
      turned,
      last,
    ]);
    save('abuse', testInfo, results);
  });

  test('two uploads started at the same moment from two browsers both arrive', async ({
    page,
    site,
    problems,
  }) => {
    test.setTimeout(180_000);
    const { admin, member } = await signIn(site, page);
    const second = await site.member(admin, { name: 'Kovács Gergő', role: 'editor' });
    const other = await site.newDevice();
    await site.signIn(other.context(), second);
    // The server may say it is busy; the page then waits and sends again by itself.
    expectRefusals(problems, /\/api\/media\/upload\?/);
    const before = {
      [YOUNGEST]: (await photosOf(member, YOUNGEST)).photos,
      [MATE]: (await photosOf(member, MATE)).photos,
    };
    for (const [where, person] of [
      [page, YOUNGEST],
      [other, MATE],
    ] as const) {
      await where.goto(`/person/${person}/photo`);
      await choose(where, {
        name: 'nagy.jpg',
        mimeType: 'image/jpeg',
        buffer: await drawn(where, 'upright', 'image/jpeg', 2400, 1800, true),
      });
      await expect(addScreen(where)).toHaveAttribute('data-stage', 'ready');
    }
    await Promise.all([
      action(addScreen(page), 'save').click(),
      action(addScreen(other), 'save').click(),
    ]);
    const [one, two] = await Promise.all([done(page, 120_000), done(other, 120_000)]);
    expect((await photosOf(member, YOUNGEST)).photos.map((p) => p.id)).toEqual([
      ...before[YOUNGEST].map((p) => p.id),
      one,
    ]);
    expect((await photosOf(member, MATE)).photos.map((p) => p.id)).toEqual([
      ...before[MATE].map((p) => p.id),
      two,
    ]);
    await serverUp(page);
  });

  test('an upload cut off by a restart of the server is sent again with the file kept', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.setTimeout(240_000);
    const { member } = await signIn(site, page);
    // While the server restarts the site answers 502 (as nginx does while
    // the container restarts): on purpose.
    expectRefusals(problems, /\/api\//);
    problems.allow(/net::ERR_[A-Z_]+ (GET|POST) https:\/\/[^/]+\/api\//);
    await page.goto(`/person/${YOUNGEST}/photo`);
    const file = await drawn(page, 'sideways', 'image/jpeg', 1200, 900, true);
    expect(file.length).toBeGreaterThan(400_000);

    // 1. The server restarts while the photo is still on its way from a
    // slow line (about 20 kB a second). nginx (here: its stand-in) takes the
    // whole body before it passes it on, so the restart is over by then and
    // the photo simply arrives.
    await choose(page, { name: 'karacsony.jpg', mimeType: 'image/jpeg', buffer: file });
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
    await button(page, hu('photo.rotate')).click();
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Network.enable');
    const line = (upload: number) =>
      cdp.send('Network.emulateNetworkConditions', {
        offline: false,
        latency: upload > 0 ? 20 : 0,
        downloadThroughput: -1,
        uploadThroughput: upload,
      });
    await line(20 * 1024);
    await action(addScreen(page), 'save').click();
    await expect(addScreen(page).locator('.progress-words')).toContainText(/\d+\s?%/);
    await page.waitForTimeout(2_000);
    await expect(addScreen(page).locator('progress')).not.toHaveAttribute('value', '100');
    await shot(page, testInfo, 'restart-sending');
    await site.restart();
    const first = await done(page, 120_000);
    await line(-1);

    // 2. The server goes down just as the photo reaches it: the site answers
    // 502. The screen says so, keeps the file (turned as it was), and
    // "Próbálja újra" sends it once the server is back.
    await action(addScreen(page), 'another').click();
    // Another picture: the same bytes turned the same way would be the same photo.
    await choose(page, {
      name: 'karacsony2.jpg',
      mimeType: 'image/jpeg',
      buffer: await drawn(page, 'sideways', 'image/jpeg', 1000, 750),
    });
    await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
    await button(page, hu('photo.rotate')).click();
    let restarting: Promise<void> = Promise.resolve();
    await page.route(
      '**/api/media/upload?*',
      async (route) => {
        restarting = site.restart();
        // Passed on the moment the server is down.
        await expect
          .poll(
            async () => ((await (await fetch(`${CONTROL_URL}/state`)).json()) as State).running,
            {
              intervals: [5],
            },
          )
          .toBe(false);
        await route.continue();
      },
      { times: 1 },
    );
    await action(addScreen(page), 'save').click();
    await expect(failure(page)).toBeVisible({ timeout: 30_000 });
    await expect(failure(page)).toHaveText(hu('photo.error.restarting'));
    await expect(addScreen(page).locator('canvas[data-preview]')).toBeVisible();
    await expect(addScreen(page).locator('figure')).toHaveAttribute('data-rotation', '90');
    const retry = action(addScreen(page), 'save');
    await expect(retry).toHaveText(hu('common.retry'));
    await shot(page, testInfo, 'restart-retry');
    await restarting;
    await retry.click();
    const second = await done(page, 120_000);
    expect((await photosOf(member, YOUNGEST)).photos).toEqual([
      { id: first, main: true },
      { id: second, main: false },
    ]);
    expect(await look(page, `/api/media/${first}`)).toMatchObject({ ...UPRIGHT, width: 900 });
    expect(await look(page, `/api/media/${second}`)).toMatchObject({ ...UPRIGHT, width: 750 });
  });
});

// --- the admin area ---------------------------------------------------------------------------

/** A small family made up by the test (ids I1–I3, which the sample tree uses for others). */
const NEW_TREE = [
  '0 HEAD',
  '1 GEDC',
  '2 VERS 5.5.1',
  '2 FORM LINEAGE-LINKED',
  '1 CHAR UTF-8',
  '0 @I1@ INDI',
  '1 NAME Tihamér /Bodnár/',
  '1 SEX M',
  '1 FAMS @F1@',
  '0 @I2@ INDI',
  '1 NAME Aranka /Kiss/',
  '1 SEX F',
  '1 FAMS @F1@',
  '0 @I3@ INDI',
  '1 NAME Csongor /Bodnár/',
  '1 SEX M',
  '1 FAMC @F1@',
  '0 @F1@ FAM',
  '1 HUSB @I1@',
  '1 WIFE @I2@',
  '1 CHIL @I3@',
  '0 TRLR',
  '',
].join('\n');

/** The tree replaced from a file, through the API, as another administrator's page would. */
async function importTree(admin: Member, ged: string): Promise<void> {
  const analysed = await admin.client.send<{ token: string }>('POST', '/api/admin/import', ged, {
    'Content-Type': 'application/x-gedcom',
    'X-FT-Request': '1',
  });
  expect(analysed.status, JSON.stringify(analysed.body)).toBe(200);
  await admin.client.ok('POST', '/api/admin/import/confirm', { token: analysed.body.token });
}

test.describe('administration', () => {
  test.use({ tree: 'small' });

  test('the admin window closes in the middle of a form: the action is carried out after the password, nothing typed is lost', async ({
    page,
    site,
  }, testInfo) => {
    test.setTimeout(120_000);
    const boss = await site.bootstrapAdmin('Kovács Géza');
    await site.signIn(page.context(), boss);
    await page.goto('/admin/accounts/new');
    await expect(page.locator('[data-form="new-account"]')).toBeVisible();
    await page.locator('#account-name').fill('Szabó Borbála');
    await page.locator('[data-role-option="viewer"]').click();
    await page.locator('[data-field="lang"] label', { hasText: 'English' }).click();
    await page.locator('[data-field="textSize"] label').last().click();
    await page.locator('#person-find').fill('Dóra');
    await page.locator(`[data-candidate="${DORA}"] button`).click();

    // Meanwhile the window closes (here: ended from another tab).
    await boss.client.ok('POST', '/api/admin/stepup/end');
    await action(page, 'save').click();
    await expect(prompt(page)).toBeVisible();
    await expect(page.locator('#admin-password')).toBeFocused();
    await shot(page, testInfo, 'window-closed-mid-form');
    await page.locator('#admin-password').fill(ADMIN_PASSWORD);
    await prompt(page).locator('button[type="submit"]').click();
    // The account is made with what was typed, and its invite is shown.
    await expect(page).toHaveURL(/\/admin\/accounts\/a[0-9a-f]+\/invite$/);
    await expect(page.locator('[data-share]')).toBeVisible();
    const id = /\/accounts\/(a[0-9a-f]+)\/invite$/.exec(page.url())?.[1] ?? '';
    expect(await site.account(boss, id)).toMatchObject({
      name: 'Szabó Borbála',
      role: 'viewer',
      lang: 'en',
      textSize: 'large',
      person: DORA,
    });

    // The same with Mégse in between: the form is still there, filled in.
    await page.goto('/admin/settings');
    await page.locator('#contact-name').fill('Kovács Géza');
    await page.locator('#contact-phone').fill('+36 30 123 4567');
    await boss.client.ok('POST', '/api/admin/stepup/end');
    await action(page, 'save').click();
    await expect(prompt(page)).toBeVisible();
    await button(prompt(page), hu('common.cancel')).click();
    await expect(prompt(page)).toHaveCount(0);
    await expect(page.locator('#contact-name')).toHaveValue('Kovács Géza');
    await expect(page.locator('#contact-phone')).toHaveValue('+36 30 123 4567');
    await action(page, 'save').click();
    await page.locator('#admin-password').fill(ADMIN_PASSWORD);
    await prompt(page).locator('button[type="submit"]').click();
    await expect(page.getByText(hu('admin.settings.saved'), { exact: true })).toBeVisible();
    expect(await boss.client.ok('GET', '/api/admin/settings')).toEqual({
      contact: { name: 'Kovács Géza', phone: '+36 30 123 4567' },
    });
  });

  test('a tree imported while another member has a form open: the save is told, nothing lands on somebody else', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.setTimeout(180_000);
    const { admin } = await signIn(site, page);
    // The member's saves after the import are refused (409, 404) on purpose.
    expectRefusals(problems, /\/api\/people\//);

    // Two forms open, text typed: one for a person the new tree does not
    // have, one for an id the new tree gives to somebody else.
    await page.goto(`/person/${FATHER}/edit`);
    await expect(editForm(page)).toHaveAttribute('data-stage', 'ready');
    await box(page, 'note', hu('edit.note')).fill('Asztalos volt Kecskeméten.');
    const second = await site.newDevice();
    await site.signIn(second.context(), (await signInAgain(site, admin)) as Member);
    await second.goto(`/person/${FIRST}/edit`);
    await expect(editForm(second)).toHaveAttribute('data-stage', 'ready');
    await box(second, 'note', hu('edit.note')).fill('Nagyapa a háborúban Doberdónál szolgált.');
    const third = await second.context().newPage();
    await third.goto(`/person/${FIRST}/add/child`);
    await expect(addForm(third)).toHaveAttribute('data-add', 'child');
    await box(third, 'given', hu('edit.given')).fill('Ottó');

    await importTree(admin, NEW_TREE);

    // Gone from the tree: the save says so in a sentence.
    await page.locator('[data-action="save"]').click();
    await expect(page.getByRole('alert')).toContainText(hu('change.error.notFound'));
    await shot(page, testInfo, 'import-while-editing-gone');

    // The same id, another person: the note is never put on Bodnár Tihamér,
    // and no child is added to him.
    await second.locator('[data-action="save"]').click();
    await expect(second.getByRole('alert').first()).toContainText(hu('change.error.notFound'));
    await expect(editForm(second).locator('[data-field="note"]')).toHaveCount(0);
    await shot(second, testInfo, 'import-while-editing-other');
    await third.locator('[data-action="save"]').click();
    await expect(third.locator('[data-gone]')).toHaveText(hu('change.error.notFound'));
    await expect(addForm(third).locator('[data-field="given"]')).toHaveCount(0);
    const now = await admin.client.ok<{
      person: { given: string; note: string; fams: string[] };
    }>('GET', `/api/people/${FIRST}`);
    expect(now.person.given).toBe('Tihamér');
    expect(now.person.note).toBe('');
    expect(
      (await admin.client.ok<{ persons: unknown[] }>('GET', '/api/tree')).persons,
    ).toHaveLength(3);
    // Nor do their drafts come back on his forms.
    await second.goto(`/person/${FIRST}/edit`);
    await expect(editForm(second)).toHaveAttribute('data-stage', 'ready');
    await expect(box(second, 'note', hu('edit.note'))).toHaveValue('');
    await third.goto(`/person/${FIRST}/add/child`);
    await expect(box(third, 'given', hu('edit.given'))).toHaveValue('');
  });

  test('a question takes the focus and gives it back', async ({ page, site }) => {
    test.setTimeout(120_000);
    const boss = await site.bootstrapAdmin('Kovács Géza');
    const member = await site.member(boss, { name: 'Fekete Ildikó' });
    await site.signIn(page.context(), boss);

    // A device signed out: asked first; Mégse puts the focus back.
    await page.goto(`/admin/accounts/${member.account.id}`);
    const device = page.locator('[data-device]');
    const signOut = action(device, 'sign-out-device');
    await signOut.click();
    await expect(device.locator('[data-confirm] p').first()).toBeFocused();
    await button(device.locator('[data-confirm]'), hu('common.cancel')).click();
    await expect(signOut).toBeFocused();

    // The password prompt: Mégse, and the page's heading has the focus.
    await boss.client.ok('POST', '/api/admin/stepup/end');
    await action(page, 'disable').click();
    await action(page.locator('[data-part="disable"] [data-confirm]'), 'confirm').click();
    await expect(page.locator('#admin-password')).toBeFocused();
    await button(prompt(page), hu('common.cancel')).click();
    await expect(page.locator('.adm-content h1')).toBeFocused();

    // A photo removed: asked first; "Nem" puts the focus back.
    await page.goto(`/person/${HOME}`);
    await page.locator('section[data-photos] li[data-photo] a').first().click();
    const remove = action(page, 'remove-photo');
    await remove.click();
    await expect(page.locator('[data-confirm="remove-photo"] .question')).toBeFocused();
    await action(page, 'remove-no').click();
    await expect(remove).toBeFocused();
  });
});

/** Another device of the same member: a fresh invite redeemed. */
async function signInAgain(site: Parameters<typeof signIn>[0], admin: Member): Promise<Member> {
  const accounts = await admin.client.ok<{ accounts: { id: string; name: string }[] }>(
    'GET',
    '/api/admin/accounts',
  );
  const zoltan = accounts.accounts.find((a) => a.name === 'Kovács Zoltán');
  if (!zoltan) throw new Error('no account Kovács Zoltán');
  const invite = await site.newInvite(admin, zoltan.id);
  const { client, answer } = await site.redeem(invite);
  if (answer.outcome !== 'ok') throw new Error(`invite: ${answer.outcome}`);
  return { client, me: answer.me };
}
