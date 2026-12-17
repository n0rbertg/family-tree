// Every photo screen and every admin screen,
// in each of their states, proved in a real browser against the real server
// (the small sample tree of invented people) at 1280x800 and 390x844 (the
// two projects), at A and A+, in Hungarian and English.
//
// "Measured" is support/measure.ts (text of 18 px or more, contrast 7:1
// against what is really behind it, targets of 56 x 56 px with an accessible
// name and 8 px apart, a word beside every icon, nothing sticking out, a full
// Tab walk whose every stop is seen and shows its focus) and support/forms.ts
// (a visible label above every field that is also its name, every message
// tied to its field and announced, nothing scrolling sideways). Every page
// is watched for CSP violations, console errors and failed requests
// (support/app.ts): a test fails on any it did not provoke on purpose.
//
// The whole walk-through and the behaviour checks are in
// photos-admin-behaviour.spec.ts.
//
// Results: $E2E_OUT/measurements/photos-admin-*.json, every measured screen in
// $E2E_OUT/screenshots/photos-admin-*.
import { mkdirSync, writeFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
import { dirname, join } from 'node:path';
import type { Locator, Page, TestInfo } from '@playwright/test';
import type { TextSize } from '../src/lib/api';
import type { Lang, MessageKey } from '../src/lib/i18n';
import {
  ADMIN_PASSWORD,
  OUT,
  expect,
  test,
  type Member,
  type Problems,
  type Site,
} from './support/app';
import { auditFields } from './support/forms';
import { auditScreen } from './support/measure';
import { drawn, heic, portrait, svg } from './support/pictures';
import { ORIGIN } from './support/settings';
import { pattern, text } from './support/texts';
import { answerUndo, askUndo } from './support/undo';
import { HOME, focused, ready, signIn } from './support/walk';

// People of testdata/fixtures/small.ged.
/** Kovács Dóra, 1990. */
const DORA = 'I30';
/** Kovács János, 1939–†2010: the home person's father. */
const FATHER = 'I6';
/** Kovács Zalán, 2023: no photo yet. */
const YOUNGEST = 'I41';

type Say = (key: MessageKey, values?: Record<string, string | number>) => string;
const sayIn =
  (lang: Lang): Say =>
  (key, values = {}) =>
    text(lang, key, values);

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';
const button = (scope: Page | Locator, name: string) =>
  scope.getByRole('button', { name, exact: true });
const addScreen = (page: Page) => page.locator('section[data-photo-add]');
const viewScreen = (page: Page) => page.locator('section[data-photo-view]');
const failure = (page: Page) => addScreen(page).locator('[data-failure]');
const savedBar = (page: Page) => page.locator('.saved');
const heading = (page: Page) => page.getByRole('heading', { level: 1 });
const prompt = (page: Page) => page.locator('form[data-prompt]');
const action = (page: Page | Locator, name: string) =>
  page.locator(`[data-action="${name}"]`).first();

function save(folder: string, name: string, data: unknown): void {
  const file = join(OUT, folder, name);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, `${JSON.stringify(data, null, 2)}\n`);
}

/** Refusals of a route that the test causes on purpose: the browser notes each in its console. */
function expectRefusals(problems: Problems, path: RegExp): void {
  problems.allow(new RegExp(`^\\d{3} (GET|POST) https:\\/\\/[^/]+${path.source}`));
  problems.allow(new RegExp(`status of \\d{3} \\([^)]*\\) \\[https:\\/\\/[^/]+${path.source}`));
}

test.beforeEach(({ problems }) => {
  // A photo still on its way when the screen changes is cancelled by the
  // browser (as in the other specs).
  problems.allow(
    /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}(\/(avatar|thumb))?$/,
  );
  // An admin action that meets a closed admin window is answered 403
  // step-up-required (how the page learns to ask for the password), and the
  // wrong password the test types is answered 403.
  problems.allow(/^403 (GET|POST) https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+$/);
  problems.allow(
    /^Failed to load resource: the server responded with a status of 403 \(Forbidden\) \[https:\/\/csaladfa\.example\.org\/api\/admin\/[a-z0-9/]+\]$/,
  );
});

// --- measuring a screen -----------------------------------------------------------------------

interface Measured {
  screen: string;
  smallestTextPx: number;
  smallestTarget: unknown;
  lowestContrast: string;
  smallestGap: string;
  texts: number;
  targets: number;
  fields: number;
  messages: number;
  tabStops: number;
  tabWalkCapped: boolean;
  problems: string[];
}

class Measurer {
  readonly results: Measured[] = [];
  constructor(
    private readonly page: Page,
    private readonly testInfo: TestInfo,
    private readonly tag: string,
  ) {}

  async screen(name: string, options: { maxStops?: number; announced?: boolean } = {}) {
    const { page, testInfo, tag } = this;
    await ready(page);
    await page.screenshot({
      path: join(OUT, 'screenshots', `photos-admin-${name}-${tag}.${testInfo.project.name}.png`),
      scale: 'css',
      animations: 'disabled',
    });
    const fields = await page.evaluate(auditFields);
    // A message the screen shows is announced: it is, or lies in, a live region or an alert.
    const unannounced = await page.evaluate(() =>
      [...document.querySelectorAll('.d-message, .adm-error, [data-failure]')]
        .filter((element) => {
          const box = element.getBoundingClientRect();
          return box.width > 0 && box.height > 0 && !element.closest('[hidden]');
        })
        .filter((element) => !element.closest('[role="alert"], [role="status"], [aria-live]'))
        .map((element) => (element.textContent ?? '').trim().slice(0, 60)),
    );
    const audit = await auditScreen(page, name, { maxStops: options.maxStops ?? 120 });
    const problems = [
      ...audit.problems,
      ...fields.problems,
      ...unannounced.map((words) => `a message nothing announces: "${words}"`),
    ];
    this.results.push({
      screen: name,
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
      problems,
    });
    expect.soft(problems, `${name} ${tag}`).toEqual([]);
    expect.soft(audit.walk.stops, `${name}: the Tab walk`).toBeGreaterThan(2);
    expect.soft(audit.walk.capped, `${name}: the Tab walk came round`).toBe(false);
  }

  save(kind: string, extra: Record<string, unknown>): void {
    save('measurements', `photos-admin-${kind}-${this.tag}.${this.testInfo.project.name}.json`, {
      ...extra,
      window: this.page.viewportSize(),
      screens: this.results,
    });
  }
}

const COMBINATIONS: [Lang, TextSize][] = [
  ['hu', 'normal'],
  ['hu', 'large'],
  ['en', 'normal'],
  ['en', 'large'],
];
const tagOf = (lang: Lang, size: TextSize) => `${lang}-${size === 'normal' ? 'a' : 'aplus'}`;

// --- photos --------------------------------------------------------------------------------

/** "Fénykép kiválasztása" (or "Másik fénykép választása"): the real file chooser. */
async function choose(
  page: Page,
  file: { name: string; mimeType: string; buffer: Buffer },
): Promise<void> {
  const chooser = page.waitForEvent('filechooser');
  await addScreen(page).locator('[data-action="choose"]').first().click();
  await (await chooser).setFiles(file);
}

/** An answer of the server to an upload, as the test makes it up. */
interface Answer {
  code: string;
  status: number;
  /** An HTML page of nginx's instead of the API's JSON. */
  html?: boolean;
  fields?: Record<string, unknown>;
  /** The connection breaks instead. */
  abort?: boolean;
}

/** Every refusal of an upload the server (or nginx) can give that the family can meet. */
const SERVER_ANSWERS: Answer[] = [
  { code: 'photo-empty', status: 400 },
  { code: 'photo-too-large', status: 413 },
  { code: 'nginx-413', status: 413, html: true },
  { code: 'photo-unsupported', status: 415 },
  { code: 'photo-too-many-pixels', status: 422 },
  { code: 'photo-damaged', status: 422 },
  { code: 'photo-timeout', status: 500 },
  { code: 'photo-busy', status: 503, fields: { retryAfter: 120 } },
  { code: 'rate-limited', status: 429, fields: { retryAfter: 600 } },
  { code: 'photo-unattached', status: 429 },
  { code: 'storage-full', status: 507 },
  { code: 'needs-admin', status: 409 },
  { code: 'forbidden', status: 403 },
  { code: 'not-found', status: 404 },
  { code: 'internal', status: 500 },
  { code: 'nginx-502', status: 502, html: true },
  { code: 'network', status: 0, abort: true },
];

async function answerUpload(page: Page, answer: Answer): Promise<void> {
  await page.route(
    '**/api/media/upload?*',
    (route) => {
      if (answer.abort) return route.abort('internetdisconnected');
      if (answer.html) {
        return route.fulfill({
          status: answer.status,
          contentType: 'text/html',
          body: `<html><body><h1>${answer.status}</h1></body></html>`,
        });
      }
      return route.fulfill({
        status: answer.status,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: answer.code, ...answer.fields } }),
      });
    },
    // Too many pixels: the page makes the picture smaller and sends it once
    // more by itself; refused again, it says so.
    { times: answer.code === 'photo-too-many-pixels' ? 2 : 1 },
  );
}

test.describe('every photo screen and state, measured', () => {
  test.use({ tree: 'small' });
  for (const [lang, size] of COMBINATIONS) {
    const tag = tagOf(lang, size);
    test(`photos ${tag}`, async ({ page, site, problems }, testInfo) => {
      test.setTimeout(1_500_000);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      const say = sayIn(lang);
      const phone = isPhone(testInfo);
      const measure = new Measurer(page, testInfo, tag);
      await signIn(site, page, lang, size);
      expectRefusals(problems, /\/api\/media\/upload\?/);
      problems.allow(/ERR_INTERNET_DISCONNECTED/);

      await test.step('the panel with its three buttons', async () => {
        if (phone) {
          await page.goto(`/person/${HOME}`);
          await expect(page.locator('[data-action="photo"]:visible').first()).toBeVisible();
        } else {
          await page.goto(`/tree/${HOME}`);
          await expect(focused(page)).toHaveAttribute('data-person', HOME);
          await expect(page.locator('aside.panel [data-action="photo"]:visible')).toHaveCount(1);
        }
        await expect(page.locator('html')).toHaveAttribute('lang', lang);
        await expect(page.locator('html')).toHaveAttribute('data-text-size', size);
        await measure.screen('photo-panel');
      });

      await test.step('choose', async () => {
        await page.locator('[data-action="photo"]:visible').first().click();
        await expect(page).toHaveURL(new RegExp(`/person/${HOME}/photo$`));
        await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
        await measure.screen('photo-choose');
      });

      await test.step('preview, rotated', async () => {
        await choose(page, {
          name: 'oldalt.jpg',
          mimeType: 'image/jpeg',
          buffer: await drawn(page, 'sideways', 'image/jpeg', 600, 400),
        });
        await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
        await expect(addScreen(page).locator('canvas[data-preview]')).toBeVisible();
        await measure.screen('photo-preview');
        await button(page, say('photo.rotate')).click();
        await expect(addScreen(page).locator('figure')).toHaveAttribute('data-rotation', '90');
        await measure.screen('photo-rotated');
      });

      let added = '';
      await test.step('sending, then done', async () => {
        // The answer is held until the screen is measured.
        let release = () => {};
        const held = new Promise<void>((resolve) => (release = resolve));
        await page.route(
          '**/api/media/upload?*',
          async (route) => {
            await held;
            await route.continue();
          },
          { times: 1 },
        );
        await action(addScreen(page), 'save').click();
        await expect(addScreen(page).locator('.status[data-progress]')).not.toHaveAttribute(
          'data-progress',
          '',
        );
        await expect(addScreen(page).locator('progress')).toBeVisible();
        // networkidle cannot come while the answer is held: measured as it is.
        await page.screenshot({
          path: join(
            OUT,
            'screenshots',
            `photos-admin-photo-sending-${tag}.${testInfo.project.name}.png`,
          ),
          scale: 'css',
        });
        const audit = await auditScreen(page, 'photo-sending', { maxStops: 80 });
        expect.soft(audit.problems, `photo-sending ${tag}`).toEqual([]);
        measure.results.push({
          screen: 'photo-sending',
          smallestTextPx: audit.inspection.smallestTextPx,
          smallestTarget: audit.inspection.smallestTarget,
          lowestContrast: audit.page.lowestContrast,
          smallestGap: audit.page.smallestGap,
          texts: audit.page.texts,
          targets: audit.page.targets,
          fields: 0,
          messages: 0,
          tabStops: audit.walk.stops,
          tabWalkCapped: audit.walk.capped,
          problems: audit.problems,
        });
        release();
        const card = addScreen(page).locator('[data-done]');
        await expect(card).toBeVisible({ timeout: 30_000 });
        added = (await card.getAttribute('data-done')) ?? '';
        expect(added).toMatch(/^[0-9a-f]{64}$/);
        await expect(savedBar(page)).toContainText(pattern(lang, 'saved.photo'));
        await measure.screen('photo-done');
      });

      await test.step('the question before Visszavonás, in the photo case', async () => {
        const dialog = await askUndo(page, button(savedBar(page), say('action.undo')), { lang });
        await expect(dialog.locator('[data-undo-what]')).toHaveText(
          say('undo.confirm.photoAdded', {
            name: `\u2068${lang === 'hu' ? 'Kovács Zoltán' : 'Zoltán Kovács'}\u2069`,
          }),
        );
        await ready(page);
        await page.screenshot({
          path: join(
            OUT,
            'screenshots',
            `photos-admin-photo-undo-question-${tag}.${testInfo.project.name}.png`,
          ),
          scale: 'css',
          animations: 'disabled',
        });
        // Only the dialog counts while it is open (support/measure.ts); its
        // Tab walk is proved in undo-confirm.spec.ts.
        const audit = await auditScreen(page, 'photo-undo-question', { walk: false });
        expect.soft(audit.problems, `photo-undo-question ${tag}`).toEqual([]);
        expect.soft(audit.inspection.smallestTextPx).toBeGreaterThanOrEqual(18);
        measure.results.push({
          screen: 'photo-undo-question',
          smallestTextPx: audit.inspection.smallestTextPx,
          smallestTarget: audit.inspection.smallestTarget,
          lowestContrast: audit.page.lowestContrast,
          smallestGap: audit.page.smallestGap,
          texts: audit.page.texts,
          targets: audit.page.targets,
          fields: 0,
          messages: 0,
          tabStops: audit.walk.stops,
          tabWalkCapped: audit.walk.capped,
          problems: audit.problems,
        });
        // "Nem, maradjon így": the photo stays for the steps that follow.
        await answerUndo(page, { lang, answer: 'no' });
        await expect(savedBar(page)).toContainText(pattern(lang, 'saved.photo'));
      });

      await test.step('every refusal, in its own sentence', async () => {
        await action(addScreen(page), 'another').click();
        await expect(addScreen(page)).toHaveAttribute('data-stage', 'empty');
        // Refused by the page itself, before a byte is sent.
        for (const [name, file, key] of [
          [
            'not-a-picture',
            { name: 'level.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('Kedves Mária!') },
            'photo.error.unknown',
          ],
          [
            'heic',
            { name: 'IMG_0001.HEIC', mimeType: 'image/heic', buffer: heic() },
            'photo.error.heif',
          ],
          [
            'svg',
            { name: 'rajz.svg', mimeType: 'image/svg+xml', buffer: svg() },
            'photo.error.svg',
          ],
        ] as const) {
          await choose(page, file);
          await expect(failure(page)).toHaveText(say(key));
          await expect(failure(page)).toBeFocused();
          await measure.screen(`photo-error-${name}`);
        }
        const good = await drawn(page, 'upright', 'image/jpeg', 300, 400);
        for (const answer of SERVER_ANSWERS) {
          await choose(page, { name: 'csalad.jpg', mimeType: 'image/jpeg', buffer: good });
          await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
          await answerUpload(page, answer);
          await action(addScreen(page), 'save').click();
          await expect(addScreen(page).locator('[role="alert"][data-failure]')).toBeVisible();
          const said = (await failure(page).textContent())?.trim() ?? '';
          expect(said, answer.code).not.toBe('');
          expect(said, answer.code).not.toMatch(/\{[a-z]+\}|photo-|\b[45]\d\d\b/);
          await measure.screen(`photo-error-${answer.code}`, { maxStops: 60 });
          // Next: give the file up, as the family would.
          if ((await addScreen(page).locator('[data-action="choose"]').count()) === 0) {
            await action(addScreen(page), 'cancel').click();
            await page.goto(`/person/${HOME}/photo`);
          }
        }
        await page.unrouteAll({ behavior: 'wait' });
      });

      await test.step('the gallery, the large view, the main photo, the order, removing', async () => {
        await page.goto(`/person/${HOME}`);
        const gallery = page.locator('section[data-photos]').first();
        await expect(gallery.locator('li[data-photo]')).toHaveCount(2);
        await gallery.scrollIntoViewIfNeeded();
        await measure.screen('photo-gallery');

        await gallery.locator(`li[data-photo="${added}"] a`).click();
        await expect(page).toHaveURL(new RegExp(`/person/${HOME}/photos/${added}$`));
        await expect(viewScreen(page).locator('img')).toHaveAttribute('data-loaded', 'true');
        await measure.screen('photo-view');

        await action(page, 'main').click();
        await expect(viewScreen(page).locator('[data-main]')).toBeVisible();
        await expect(savedBar(page)).toContainText(pattern(lang, 'saved.photos'));
        await measure.screen('photo-main-set');

        await action(page, 'later').click();
        await expect(viewScreen(page)).toContainText(say('photo.view.count', { n: 2, count: 2 }));
        await measure.screen('photo-reordered');

        await action(page, 'remove-photo').click();
        await expect(viewScreen(page).locator('[data-confirm="remove-photo"]')).toBeVisible();
        await measure.screen('photo-remove-confirm');
      });

      measure.save('photos', { lang, size });
    });
  }
});

// --- the admin area -----------------------------------------------------------------------

/** A small family made up by the test: no _UID (the import gives them), CRLF, no trailer. */
const NEW_TREE = [
  '0 HEAD',
  '1 SOUR TESZTPROGRAM',
  '2 VERS 2.1',
  '1 GEDC',
  '2 VERS 5.5.1',
  '2 FORM LINEAGE-LINKED',
  '1 CHAR UTF-8',
  '0 @I1@ INDI',
  '1 NAME Tihamér /Bodnár/',
  '1 SEX M',
  '1 BIRT',
  '2 DATE 4 MAY 1950',
  '1 FAMS @F1@',
  '0 @I2@ INDI',
  '1 NAME Aranka /Kiss/',
  '1 SEX F',
  '1 FAMS @F1@',
  '0 @I3@ INDI',
  '1 NAME Csongor /Bodnár/',
  '1 SEX M',
  '1 BIRT',
  '2 DATE 1979',
  '1 FAMC @F1@',
  '0 @F1@ FAM',
  '1 HUSB @I1@',
  '1 WIFE @I2@',
  '1 CHIL @I3@',
  '',
].join('\r\n');

/** The first administrator in the language and size given, signed in on the page's browser. */
async function administrator(site: Site, page: Page, lang: Lang, size: TextSize): Promise<Member> {
  const boss = await site.bootstrapAdmin('Kovács Géza');
  await boss.client.ok('POST', '/api/me', { lang, textSize: size });
  await site.signIn(page.context(), boss);
  return boss;
}

async function enterPassword(page: Page, password = ADMIN_PASSWORD): Promise<void> {
  await expect(prompt(page)).toBeVisible();
  await page.locator('#admin-password').fill(password);
  await prompt(page).locator('button[type="submit"]').click();
}

async function personNote(member: Member, id: string, note: string): Promise<void> {
  const { rev } = await member.client.ok<{ rev: number }>('GET', `/api/people/${id}`);
  await member.client.ok('POST', `/api/people/${id}`, { rev, facts: { note } });
}

/** A photo drawn in the page, added to somebody and removed again: something for the trash. */
async function photoInTrash(page: Page, member: Member, person: string): Promise<string> {
  await page.goto('/about');
  const photo = await page.evaluate(async (who) => {
    const canvas = new OffscreenCanvas(320, 240);
    const g = canvas.getContext('2d')!;
    g.fillStyle = '#b03030';
    g.fillRect(0, 0, 320, 120);
    g.fillStyle = '#3040b0';
    g.fillRect(0, 120, 320, 120);
    const blob = await canvas.convertToBlob({ type: 'image/jpeg', quality: 0.9 });
    const answer = await fetch(`/api/media/upload?person=${who}`, {
      method: 'POST',
      body: blob,
      headers: { 'Content-Type': 'image/jpeg', 'X-FT-Request': '1' },
    });
    return ((await answer.json()) as { photo: { id: string } }).photo.id;
  }, person);
  const { rev } = await member.client.ok<{ rev: number }>('GET', `/api/people/${person}`);
  await member.client.ok('POST', `/api/people/${person}/photos/remove`, { rev, photo });
  return photo;
}

test.describe('every admin screen and state, measured', () => {
  test.use({ tree: 'small' });
  for (const [lang, size] of COMBINATIONS) {
    const tag = tagOf(lang, size);
    test(`admin ${tag}`, async ({ page, site, problems }, testInfo) => {
      test.setTimeout(1_800_000);
      // The phone number the test types on purpose is refused.
      expectRefusals(problems, /\/api\/admin\/settings\b/);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      const say = sayIn(lang);
      const measure = new Measurer(page, testInfo, tag);
      const boss = await administrator(site, page, lang, size);
      // Somebody whose changes the history shows and the revert can take back.
      const editor = await site.member(boss, { name: 'Fekete Ildikó', role: 'editor' });
      await personNote(editor, YOUNGEST, 'Tévedésből írt sor.');
      await personNote(editor, FATHER, 'Ez is tévedés.');
      await photoInTrash(page, boss, YOUNGEST);
      await boss.client.ok('POST', '/api/admin/stepup/end');

      await test.step('home, the password prompt and its errors', async () => {
        await page.goto('/admin');
        await expect(heading(page)).toHaveText(say('admin.title'));
        await expect(page.locator('[data-window="closed"]')).toBeVisible();
        await measure.screen('admin-home');
        await page.locator('[data-section="accounts"] a').click();
        await expect(page).toHaveURL(`${ORIGIN}/admin/accounts`);
        await expect(page.locator('#admin-password')).toBeFocused();
        await measure.screen('admin-prompt');
        await prompt(page).locator('button[type="submit"]').click();
        await expect(prompt(page).locator('#admin-password-error')).toBeVisible();
        await measure.screen('admin-prompt-empty');
        await enterPassword(page, 'ez nem a jó jelszó, nem bizony');
        await expect(prompt(page).getByRole('alert')).toBeVisible();
        await measure.screen('admin-prompt-wrong');
        await page.waitForTimeout(1_200);
        await enterPassword(page);
        await expect(prompt(page)).toHaveCount(0);
        await expect(page.locator('[data-accounts] [data-account]')).toHaveCount(2);
        await measure.screen('admin-accounts');
      });

      let accountId = '';
      await test.step('a new account, the share sheet, the account', async () => {
        await action(page, 'new-account').click();
        await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/new`);
        await measure.screen('admin-account-new');
        await action(page, 'save').click();
        await expect(page.locator('#account-name-error')).toBeVisible();
        await measure.screen('admin-account-new-error');
        await page.locator('#account-name').fill('Kovács Dóra');
        await page.locator('[data-role-option="editor"]').click();
        await page.locator('#person-find').fill('Dóra');
        await page.locator(`[data-candidate="${DORA}"] button`).click();
        await expect(page.locator(`[data-picked="${DORA}"]`)).toBeVisible();
        await measure.screen('admin-account-new-filled');
        await action(page, 'save').click();
        await expect(page).toHaveURL(/\/admin\/accounts\/a[0-9a-f]+\/invite$/);
        accountId = /\/accounts\/(a[0-9a-f]+)\/invite$/.exec(page.url())?.[1] ?? '';
        await expect(page.locator('[data-share] svg.qr')).toBeVisible();
        await measure.screen('admin-share');
        const link = await page.locator('#share-link').inputValue();
        await site.redeem(link);
        await action(page, 'close-share').click();
        await expect(page).toHaveURL(`${ORIGIN}/admin/accounts/${accountId}`);
        // The account as loaded before the reload (else the reload cuts its request off).
        await expect(page.locator('[data-facts]')).toBeVisible();
        await ready(page);
        await page.reload();
        await expect(page.locator('[data-device]')).toHaveCount(1);
        await measure.screen('admin-account');
        const device = page.locator('[data-device]');
        await action(device, 'sign-out-device').click();
        await expect(device.locator('[data-confirm]')).toBeVisible();
        await measure.screen('admin-account-confirm');
        await button(device.locator('[data-confirm]'), say('common.cancel')).click();
        await expect(device.locator('[data-confirm]')).toHaveCount(0);
        await page.goto(`/admin/accounts/${accountId}/role`);
        await expect(page.locator('[data-form="role"]')).toBeVisible();
        await page.locator('[data-role-option="admin"]').click();
        await expect(page.locator('[data-consequences]')).toBeVisible();
        await measure.screen('admin-account-role');
        await page.goto(`/admin/accounts/${accountId}/edit`);
        await expect(page.locator('[data-form="edit-account"]')).toBeVisible();
        await measure.screen('admin-account-edit');
      });

      await test.step('notices, settings, the admin password', async () => {
        await page.goto('/admin/notices');
        await expect(page.locator('[data-notice]').first()).toBeVisible();
        await measure.screen('admin-notices');
        await page.goto('/admin/settings');
        await expect(page.locator('#contact-name')).toBeVisible();
        await page.locator('#contact-name').fill('Kovács Géza');
        await page.locator('#contact-phone').fill('nem szám');
        await action(page, 'save').click();
        await expect(page.locator('[aria-invalid="true"]').first()).toBeVisible();
        await measure.screen('admin-settings-error');
        await page.locator('#contact-phone').fill('+36 30 123 4567');
        await action(page, 'save').click();
        await expect(page.getByText(say('admin.settings.saved'), { exact: true })).toBeVisible();
        await measure.screen('admin-settings');
        await page.goto('/admin/password');
        await expect(page.locator('#admin-new')).toBeVisible();
        await measure.screen('admin-password');
      });

      await test.step('import and export', async () => {
        await page.goto('/admin/import');
        await expect(heading(page)).toHaveText(say('admin.section.import'));
        await measure.screen('admin-import');
        await page.locator('[data-input="import"]').setInputFiles({
          name: 'bodnar.ged',
          mimeType: 'application/octet-stream',
          buffer: Buffer.from(NEW_TREE),
        });
        await action(page, 'analyse').click();
        await expect(page.locator('[data-plan]')).toBeVisible({ timeout: 60_000 });
        await measure.screen('admin-import-plan');
        await action(page, 'load').click();
        await expect(page.locator('[data-confirm]:not(dialog)')).toBeVisible();
        await measure.screen('admin-import-confirm');
        await button(page.locator('[data-confirm]:not(dialog)'), say('common.cancel')).click();
        await action(page, 'cancel-import').click();
        await expect(page.getByText(say('admin.import.cancelled'))).toBeVisible();
      });

      await test.step('history, revert, snapshots, audit', async () => {
        await page.goto('/admin/history');
        await expect(page.locator('[data-history] [data-entry]').first()).toBeVisible();
        await measure.screen('admin-history');
        await page.goto('/admin/history/revert');
        await page.locator('#revert-account').selectOption(editor.account.id);
        await page.locator('[data-since]').last().click();
        await measure.screen('admin-revert');
        await action(page, 'dry-run').click();
        await expect(page.locator('[data-plan] [data-reverted] [data-seq]')).toHaveCount(2);
        await measure.screen('admin-revert-dry-run');
        await page.goto('/admin/history/snapshots');
        await action(page, 'take').click();
        await expect(page.locator('[data-snapshot]').first()).toBeVisible();
        await measure.screen('admin-snapshots');
        const kept = page.locator('[data-snapshot]').first();
        await action(kept, 'restore').click();
        await expect(kept.locator('[data-confirm]')).toBeVisible();
        await measure.screen('admin-snapshot-confirm');
        await page.goto('/admin/history/audit');
        await expect(page.locator('[data-audit] [data-event]').first()).toBeVisible();
        await measure.screen('admin-audit');
      });

      await test.step('trash, storage, backup', async () => {
        await page.goto('/admin/trash');
        await expect(page.locator('[data-photo] img').first()).toBeVisible();
        await measure.screen('admin-trash');
        await page.goto('/admin/storage');
        await expect(page.locator('[data-part="total"]')).toBeVisible();
        await measure.screen('admin-storage');
        await page.goto('/admin/backup');
        await expect(page.locator('[data-part="backup"]')).toBeVisible();
        await measure.screen('admin-backup');
      });

      measure.save('admin', { lang, size });
    });
  }
});

test.describe('a tree that needs an administrator, measured', () => {
  test.use({ tree: null });
  for (const [lang, size] of COMBINATIONS) {
    const tag = tagOf(lang, size);
    test(`repair ${tag}`, async ({ page, site }, testInfo) => {
      test.setTimeout(300_000);
      await page.emulateMedia({ reducedMotion: 'reduce' });
      const say = sayIn(lang);
      const measure = new Measurer(page, testInfo, tag);
      const boss = await administrator(site, page, lang, size);
      await boss.client.ok('POST', '/api/admin/stepup/end');
      // Written by hand: nobody has the permanent id the site needs.
      writeFileSync(
        join(site.dataDir, 'tree.ged'),
        '0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ilona /Kovács/\n1 SEX F\n' +
          '0 @I2@ INDI\n1 NAME Ferenc /Kovács/\n1 SEX M\n0 TRLR\n',
      );
      await site.restart();
      await page.goto('/');
      const banner = page.locator('[data-needs-admin="admin"]');
      await expect(banner).toContainText(say('admin.banner.needsAdmin'));
      await measure.screen('admin-banner');
      await action(banner, 'open-repair').click();
      await expect(page).toHaveURL(`${ORIGIN}/admin/repair`);
      await expect(heading(page)).toHaveText(say('admin.repair.title'));
      await measure.screen('admin-repair');
      await action(page, 'repair').click();
      await enterPassword(page);
      await expect(page.locator('[data-repaired="done"]')).toBeVisible();
      await measure.screen('admin-repaired');
      measure.save('repair', { lang, size });
    });
  }
});

// --- the bundle -------------------------------------------------------------------------------

test.describe('the bundle', () => {
  test.use({ tree: 'small' });
  test('the page the family loads stays inside 200 kB of gzipped JS; the admin area comes apart', async ({
    page,
    site,
  }, testInfo) => {
    test.skip(isPhone(testInfo), 'the same files on both windows');
    const scripts: string[] = [];
    page.on('request', (request) => {
      if (request.resourceType() === 'script') scripts.push(new URL(request.url()).pathname);
    });
    const { admin } = await signIn(site, page);
    await page.goto(`/person/${HOME}`);
    await expect(page.locator('main h1').first()).toBeVisible();
    await ready(page);
    // The entry the page loads, and what it weighs gzipped (at most 200 kB of JS, for slow phones).
    const html = await page.evaluate(async () => (await fetch('/')).text());
    const entry = /<script[^>]+src="(\/assets\/[^"]+\.js)"/.exec(html)?.[1] ?? '';
    expect(entry).toMatch(/^\/assets\/index-[A-Za-z0-9_-]{8}\.js$/);
    const bytes = await page.evaluate(
      async (src) => [...new Uint8Array(await (await fetch(src)).arrayBuffer())],
      entry,
    );
    const gzipped = gzipSync(Buffer.from(bytes), { level: 9 }).length;
    // A family member's visit never fetches the admin area.
    expect(scripts.filter((src) => /admin/i.test(src))).toEqual([]);
    expect(gzipped).toBeLessThanOrEqual(200 * 1000);
    // And it grows by at most 2.5 kB for the whole-tree view, whose code is
    // a chunk of its own: measured against the main file as it was just
    // before the whole-tree view was added (with the note in the side
    // panel), index-CFOOM1_9.js, 185,643 bytes gzipped this way (Node zlib,
    // level 9, as e2e/bundle-sizes.mjs measures; `gzip -9` makes 185,197 of
    // it).
    expect(gzipped, 'main file: at most 2.5 kB more than main without it').toBeLessThanOrEqual(
      185_643 + 2_500,
    );
    // The sentences only the admin area shows are not in it (src/lib/message-parts.ts);
    // the ones the family's pages use are.
    const entryText = Buffer.from(bytes).toString('utf8');
    expect(entryText).toMatch(/["']admin\.title["']/);
    expect(entryText).not.toMatch(/["']admin\.notice\.other["']/);

    // An administrator's first visit to /admin does, as a script of its own.
    await site.signIn(page.context(), admin);
    await page.goto('/admin');
    await expect(heading(page)).toBeVisible();
    await expect(page.locator('.adm-page')).toBeVisible();
    const chunk = scripts.find((src) => /^\/assets\/AdminFrame-[A-Za-z0-9_-]{8}\.js$/.test(src));
    expect(chunk, scripts.join(' ')).toBeDefined();
    const chunkBytes = await page.evaluate(
      async (src) => [...new Uint8Array(await (await fetch(src)).arrayBuffer())],
      chunk ?? '',
    );
    expect(Buffer.from(chunkBytes).toString('utf8')).toMatch(/["']admin\.notice\.other["']/);
    save('measurements', 'photos-admin-bundle.json', {
      entry,
      entryBytes: bytes.length,
      entryGzip: gzipped,
      adminChunk: chunk,
      adminChunkBytes: chunkBytes.length,
      adminChunkGzip: gzipSync(Buffer.from(chunkBytes), { level: 9 }).length,
    });
  });
});

// --- the large view ----------------------------------------------------------------------------

test.describe('the large view of a photo', () => {
  test.use({ tree: 'small' });
  test('fits a tall photo and a wide one inside its frame, not over the buttons', async ({
    page,
    site,
  }) => {
    test.setTimeout(180_000);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await signIn(site, page, 'hu', 'normal');
    for (const [name, width, height] of [
      ['magas.jpg', 600, 800],
      ['szeles.jpg', 800, 600],
    ] as const) {
      await page.goto(`/person/${YOUNGEST}/photo`);
      await choose(page, {
        name,
        mimeType: 'image/jpeg',
        buffer: await portrait(page, width, height),
      });
      await expect(addScreen(page)).toHaveAttribute('data-stage', 'ready');
      await action(addScreen(page), 'save').click();
      await expect(addScreen(page).locator('[data-done]')).toBeVisible({ timeout: 30_000 });
    }
    await page.goto(`/person/${YOUNGEST}`);
    const gallery = page.locator('section[data-photos]').first();
    await expect(gallery.locator('li[data-photo]')).toHaveCount(2);
    await gallery.locator('li[data-photo] a').first().click();
    for (const at of [0, 1]) {
      await expect(viewScreen(page).locator('img')).toHaveAttribute('data-loaded', 'true');
      const frame = await viewScreen(page).locator('.frame').boundingBox();
      const img = await viewScreen(page).locator('.frame img').boundingBox();
      expect(frame && img).toBeTruthy();
      if (frame && img) {
        expect(img.y).toBeGreaterThanOrEqual(frame.y);
        expect(img.y + img.height).toBeLessThanOrEqual(frame.y + frame.height + 0.5);
        expect(img.x + img.width).toBeLessThanOrEqual(frame.x + frame.width + 0.5);
      }
      if (at === 0) await action(page, 'next').click();
    }
  });
});
