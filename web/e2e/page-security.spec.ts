// What a relative types or imports can never run on the page, and what the
// browser refuses on its own because of the site's Content-Security-Policy.
//
//   - hostile text: a tree whose names, dates, places and notes carry the
//     usual payloads (markup with event handlers, script elements,
//     javascript: addresses, foreign images, bidirectional overrides, very
//     long unbroken words, a note of 100,000 characters), and an account
//     whose name carries markup too, is shown on the tree, the person page,
//     Keresés, the edit form, the admin accounts list and the history. Every
//     page is checked: nothing ran (a window flag stays unset, no dialog), no
//     request left for another origin, no element with an event handler or a
//     frame appeared, the text stands there literally, and the page is no
//     wider than the window. (The fixture's CSP watch of support/app.ts adds:
//     no violation report either.)
//   - the policy itself, in the browser: the page works under the header the
//     server sends, and an injected inline script, inline style, eval, a
//     foreign image, a foreign connection, a frame, a form to a foreign
//     origin and a <base> are each refused with a securitypolicyviolation
//     event.
//   - the sign-in link's token: out of the address bar before anything is
//     drawn, in no request but the body of POST /api/join, never in a Referer,
//     web storage or the console; signing out leaves no names behind the
//     Back button and no drafts in storage.
//   - odd addresses (//evil.example.org, a backslash, encoded slashes, a
//     "next" or "return" parameter): the page stays on this site and links
//     nowhere else.
import type { BrowserContext, Page, Request, TestInfo } from '@playwright/test';
import { expect, test, type Member, type Problems } from './support/app';
import { EXPECTED_CSP } from './support/fixtures';
import { ORIGIN } from './support/settings';
import { hu } from './support/texts';

/** A foreign site, as a payload would name it. */
const FOREIGN = 'https://other.example.net';

const RLO = '‮';
const LRI = '⁦';
const PDI = '⁩';

// Invented people. Every payload sets window.__xss to a number of its own
// when it runs, so a failure names the payload that ran.
const GIVEN_1 = '"><svg onload=window.__xss=1>';
const SURNAME_1 = '<img src=x onerror=window.__xss=2>';
const BIRTH_DATE_1 = `(<img src=${FOREIGN}/d.png onerror=window.__xss=3>)`;
const BIRTH_PLACE_1 = '<iframe src=javascript:window.__xss=4></iframe>';
const DEATH_PLACE_1 = 'javascript:window.__xss=5';
const NOTE_HEAD = [
  '<script>window.__xss=6</script>',
  `<link rel=stylesheet href=${FOREIGN}/s.css>`,
  `<a href="javascript:window.__xss=7">kattints</a>`,
  `${RLO}Kecskemét${PDI} ${LRI}tükör`,
  `<style>body{display:none}</style>`,
].join(' ');
/** One word of 5,000 letters, then filler up to exactly 100,000 characters. */
const LONG_WORD = 'Á'.repeat(5000);
const NOTE_1 = (() => {
  const start = `${NOTE_HEAD} ${LONG_WORD} `;
  const filler = 'Szilágyi Ödön emlékére. '.repeat(Math.ceil(100_000 / 24));
  return (start + filler).slice(0, 100_000);
})();
const GIVEN_2 = `Mária${RLO}javascript:window.__xss=8`;
const SURNAME_2 = `Kovács<b>${'W'.repeat(120)}`;
const ACCOUNT_NAME = '<img src=x onerror=window.__xss=9> Bodnár Ilona';

/** One GEDCOM value as a first line and CONC lines of at most 200 characters. */
function wrapped(level: number, tag: string, value: string): string[] {
  const chunks: string[] = [];
  for (let at = 0; at < value.length; at += 200) chunks.push(value.slice(at, at + 200));
  // A CONC must not start or end in a space for some readers; ours keeps
  // the value exactly, which is what the test reads back.
  return [
    `${level} ${tag} ${chunks[0] ?? ''}`,
    ...chunks.slice(1).map((c) => `${level + 1} CONC ${c}`),
  ];
}

const GEDCOM = [
  '0 HEAD',
  '1 GEDC',
  '2 VERS 5.5.1',
  '2 FORM LINEAGE-LINKED',
  '1 CHAR UTF-8',
  '0 @I1@ INDI',
  `1 NAME ${GIVEN_1} /${SURNAME_1}/`,
  '1 SEX M',
  '1 BIRT',
  `2 DATE ${BIRTH_DATE_1}`,
  `2 PLAC ${BIRTH_PLACE_1}`,
  '1 DEAT',
  '2 DATE 1990',
  `2 PLAC ${DEATH_PLACE_1}`,
  ...wrapped(1, 'NOTE', NOTE_1),
  '1 FAMS @F1@',
  '0 @I2@ INDI',
  `1 NAME ${GIVEN_2} /${SURNAME_2}/`,
  '1 SEX F',
  '1 FAMS @F1@',
  '0 @I3@ INDI',
  '1 NAME Bence /Kovács/',
  '1 SEX M',
  '1 BIRT',
  '2 DATE 1960',
  '1 FAMC @F1@',
  '0 @F1@ FAM',
  '1 HUSB @I1@',
  '1 WIFE @I2@',
  '1 CHIL @I3@',
  '0 TRLR',
  '',
].join('\n');

/** The tree replaced from the file above, through the API, as the import page does. */
async function importHostileTree(admin: Member): Promise<void> {
  const analysed = await admin.client.send<{ token: string }>('POST', '/api/admin/import', GEDCOM, {
    'Content-Type': 'application/x-gedcom',
    'X-FT-Request': '1',
  });
  expect(analysed.status, JSON.stringify(analysed.body)).toBe(200);
  await admin.client.ok('POST', '/api/admin/import/confirm', { token: analysed.body.token });
}

interface Watch {
  foreign: string[];
  dialogs: string[];
}

/**
 * Notes every request to another origin and every dialog, on every page of
 * the context. With `exceptRefused`, a request the browser itself refused
 * because of the Content-Security-Policy (it never left) is not counted.
 */
function watchContext(context: BrowserContext, exceptRefused = false): Watch {
  const seen: Watch = { foreign: [], dialogs: [] };
  const entry = (request: Request) => `${request.method()} ${request.url()}`;
  context.on('request', (request: Request) => {
    const url = request.url();
    if (url.startsWith('blob:') || url.startsWith('data:')) return;
    if (new URL(url).origin !== ORIGIN) seen.foreign.push(entry(request));
  });
  context.on('requestfailed', (request: Request) => {
    // Chromium names such a refusal "csp" or net::ERR_BLOCKED_BY_CSP.
    const why = request.failure()?.errorText ?? '';
    if (!exceptRefused || !['csp', 'net::ERR_BLOCKED_BY_CSP'].includes(why)) return;
    const at = seen.foreign.indexOf(entry(request));
    if (at >= 0) seen.foreign.splice(at, 1);
  });
  context.on('page', (page) => page.on('dialog', (dialog) => seen.dialogs.push(dialog.message())));
  return seen;
}

/** Leaving a page cancels the small photos still on their way; that is no failure. */
const ABORTED_AVATAR =
  /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/media\/[0-9a-f]{64}\/(avatar|thumb)$/;

/**
 * What a page must hold after the hostile text was drawn: no payload ran,
 * nothing with an event handler, a frame, an object, a <base> or a script
 * besides the page's own, no link or image to anywhere but this site, and
 * nothing wider than the window.
 */
async function expectInert(page: Page, where: string): Promise<void> {
  const found = await page.evaluate((origin) => {
    const problems: string[] = [];
    const flag = (window as { __xss?: unknown }).__xss;
    if (flag !== undefined) problems.push(`payload ${String(flag)} ran`);
    for (const element of document.querySelectorAll('*')) {
      for (const attribute of element.getAttributeNames()) {
        if (/^on/i.test(attribute)) problems.push(`<${element.localName} ${attribute}>`);
      }
    }
    for (const element of document.querySelectorAll('iframe, frame, object, embed, base')) {
      problems.push(`<${element.localName}>`);
    }
    for (const script of document.querySelectorAll('script')) {
      const src = script.getAttribute('src') ?? '';
      if (!src.startsWith('/assets/')) problems.push(`<script src="${src}">`);
    }
    for (const element of document.querySelectorAll('[href], [src], [action], [formaction]')) {
      for (const name of ['href', 'src', 'action', 'formaction']) {
        const value = element.getAttribute(name);
        if (value === null) continue;
        if (/^\s*tel:/i.test(value)) continue;
        // Relative to the page, an address must land on this site.
        const target = new URL(value, document.baseURI);
        if (target.origin !== origin) problems.push(`${element.localName} ${name}="${value}"`);
      }
    }
    const root = document.documentElement;
    if (root.scrollWidth > root.clientWidth) {
      problems.push(`the page is ${root.scrollWidth}px wide in a window of ${root.clientWidth}px`);
    }
    return problems;
  }, ORIGIN);
  expect(found, where).toEqual([]);
}

/** The text of an element as the DOM holds it, without the soft hyphens names get. */
async function textOf(page: Page, selector: string): Promise<string> {
  return (
    await page
      .locator(selector)
      .first()
      .evaluate((element) => element.textContent ?? '')
  )
    .replaceAll('­', '')
    .replace(/\s+/g, ' ')
    .trim();
}

async function openPerson(page: Page, id: string): Promise<void> {
  await page.goto(`/person/${id}`);
  await expect(page.locator(`article[data-person="${id}"]`)).toHaveAttribute(
    'data-details',
    'loaded',
  );
}

const isPhone = (testInfo: TestInfo) => testInfo.project.name === 'phone';

test.describe('text from the tree and from accounts', () => {
  test('is shown as text everywhere and runs nothing', async ({
    page,
    site,
    problems,
  }, testInfo) => {
    test.setTimeout(180_000);
    problems.allow(ABORTED_AVATAR);
    const watch = watchContext(page.context());
    page.on('dialog', (dialog) => watch.dialogs.push(dialog.message()));

    const admin = await site.bootstrapAdmin('Kovács Géza');
    await importHostileTree(admin);
    // A member whose account name carries markup makes a change, so that
    // the name stands in the admin lists and in the history.
    const member = await site.member(admin, { name: ACCOUNT_NAME, person: 'I3' });
    const rev = (await member.client.ok<{ rev: number }>('GET', '/api/tree')).rev;
    await member.client.ok('POST', '/api/people/I3', {
      rev,
      facts: { note: `${NOTE_HEAD}\nBence jegyzete.` },
    });

    // The server keeps the note whole, character for character.
    const stored = await admin.client.ok<{ person: { note: string } }>('GET', '/api/people/I1');
    expect(stored.person.note).toBe(NOTE_1);

    await site.signIn(page.context(), admin);

    // The tree, centred on the person whose name is markup.
    await page.goto('/tree/I1');
    await expect(page.locator('.tree a.card[aria-current="true"]')).toHaveAttribute(
      'data-person',
      'I1',
    );
    await expectInert(page, 'the tree');
    const card = await textOf(page, '.tree a.card[aria-current="true"]');
    expect(card).toContain(GIVEN_1);
    if (!isPhone(testInfo)) {
      // The side panel, with the note's first lines.
      await expect(page.locator('aside.panel [data-note][data-state="loaded"]')).toBeVisible();
      expect(await textOf(page, 'aside.panel [data-note]')).toContain(
        '<script>window.__xss=6</script>',
      );
      await expectInert(page, 'the side panel');
    }

    // The person page: name, dates and places, the whole note.
    await openPerson(page, 'I1');
    expect(await textOf(page, 'article.page h1')).toContain(`${SURNAME_1} ${GIVEN_1}`);
    const article = await textOf(page, 'article.page');
    expect(article).toContain(BIRTH_PLACE_1);
    expect(article).toContain(DEATH_PLACE_1);
    expect(article).toContain('<img src=https://other.example.net/d.png onerror=window.__xss=3>');
    const note = await page
      .locator('article.page [data-note]')
      .evaluate((element) => element.textContent ?? '');
    expect(note).toContain(NOTE_HEAD);
    expect(note).toContain(LONG_WORD);
    expect(note.length).toBeGreaterThanOrEqual(100_000);
    await expectInert(page, 'the person page');

    // The other person: a bidirectional override and "javascript:" in the
    // given name, a long unbroken surname. Names lose their direction
    // controls (they would turn round the sentence a name is put in); the
    // letters stay.
    await openPerson(page, 'I2');
    const second = await textOf(page, 'article.page h1');
    expect(second).toContain(`${SURNAME_2} ${GIVEN_2.replace(RLO, '')}`);
    expect(second).not.toContain(RLO);
    await expectInert(page, 'the second person page');

    // Keresés: a search that finds both, and the list.
    await page.goto('/search');
    const box = page.getByLabel(hu('search.label'));
    await box.fill('maria');
    await expect(page.locator('.list a.row[data-person="I2"]')).toBeVisible();
    await expectInert(page, 'the search results');
    await box.fill('onerror');
    await expect(page.locator('.list a.row[data-person="I1"]')).toBeVisible();
    await expectInert(page, 'the search results (2)');

    // The edit form holds the values as typed text.
    await page.goto('/person/I1/edit');
    const given = page.locator('[data-field="given"] input');
    await expect(given).toHaveValue(GIVEN_1);
    await expect(page.locator('[data-field="surname"] input')).toHaveValue(SURNAME_1);
    await expect(page.locator('[data-field="birthPlace"] input')).toHaveValue(BIRTH_PLACE_1);
    await expect(page.locator('[data-field="deathPlace"] input')).toHaveValue(DEATH_PLACE_1);
    await expect(page.locator('[data-field="note"] textarea')).toHaveValue(NOTE_1);
    await expectInert(page, 'the edit form');

    // The admin area: the accounts list and the history.
    await page.goto('/admin/accounts');
    await expect(page.getByText(ACCOUNT_NAME, { exact: true }).first()).toBeVisible();
    await expectInert(page, 'the accounts list');
    await page.goto('/admin/history');
    await expect(page.locator('[data-history] [data-entry]').first()).toBeVisible();
    expect(await textOf(page, '[data-history]')).toContain(ACCOUNT_NAME);
    await expectInert(page, 'the history');
    await page.goto(`/admin/accounts/${member.me.account.id}`);
    await expect(page.getByRole('heading', { level: 1 })).toContainText(ACCOUNT_NAME);
    await expectInert(page, 'the account page');

    expect(watch.dialogs, 'dialogs').toEqual([]);
    expect(watch.foreign, 'requests to another origin').toEqual([]);
  });
});

/**
 * Tries, on the page, each thing the policy must refuse, and returns the
 * directive of every securitypolicyviolation event in the order they came,
 * plus what each attempt itself saw.
 */
async function tryForbidden(
  page: Page,
  foreign: string,
): Promise<{
  violations: string[];
  outcomes: Record<string, string>;
}> {
  return page.evaluate(async (foreign) => {
    const violations: string[] = [];
    document.addEventListener('securitypolicyviolation', (event) =>
      violations.push(event.effectiveDirective),
    );
    const outcomes: Record<string, string> = {};
    const w = window as unknown as Record<string, unknown>;
    const settle = () => new Promise((done) => setTimeout(done, 300));

    // An inline script element.
    const script = document.createElement('script');
    script.textContent = 'window.__cspScript = 1';
    document.body.append(script);
    await settle();
    outcomes.script = w.__cspScript === undefined ? 'refused' : 'ran';

    // An inline style element and a style attribute.
    const style = document.createElement('style');
    style.textContent = 'body { outline: 7px solid red !important; }';
    document.head.append(style);
    const styled = document.createElement('p');
    styled.setAttribute('style', 'outline: 7px solid red');
    document.body.append(styled);
    await settle();
    outcomes.styleElement =
      getComputedStyle(document.body).outlineWidth === '7px' ? 'applied' : 'refused';
    outcomes.styleAttribute =
      getComputedStyle(styled).outlineWidth === '7px' ? 'applied' : 'refused';

    // eval and new Function.
    try {
      (0, eval)('window.__cspEval = 1');
      outcomes.eval = 'ran';
    } catch (error) {
      outcomes.eval = (error as Error).name;
    }
    try {
      new Function('window.__cspFunction = 1')();
      outcomes.function = 'ran';
    } catch (error) {
      outcomes.function = (error as Error).name;
    }

    // A foreign image.
    outcomes.image = await new Promise<string>((done) => {
      const image = new Image();
      image.onload = () => done('loaded');
      image.onerror = () => done('refused');
      image.src = `${foreign}/pixel.png`;
    });

    // A foreign connection.
    try {
      await fetch(`${foreign}/collect`, { mode: 'no-cors' });
      outcomes.connect = 'sent';
    } catch {
      outcomes.connect = 'refused';
    }

    // A frame, even of this site.
    const frame = document.createElement('iframe');
    frame.src = '/about';
    document.body.append(frame);
    await settle();

    // A form to a foreign origin.
    const form = document.createElement('form');
    form.method = 'post';
    form.action = `${foreign}/steal`;
    const field = document.createElement('input');
    field.name = 'x';
    field.value = 'y';
    form.append(field);
    document.body.append(form);
    form.submit();
    await settle();

    // A <base> that would move every relative address elsewhere.
    const base = document.createElement('base');
    base.href = `${foreign}/`;
    document.head.append(base);
    await settle();
    outcomes.base = document.baseURI.startsWith(foreign) ? 'moved' : 'refused';

    // A javascript: address followed by a press.
    const link = document.createElement('a');
    link.href = 'javascript:window.__cspLink = 1';
    link.textContent = 'x';
    document.body.append(link);
    link.click();
    await settle();
    outcomes.link = w.__cspLink === undefined ? 'refused' : 'ran';

    return { violations, outcomes };
  }, foreign);
}

test.describe('the Content-Security-Policy', () => {
  test.use({ tree: 'small' });

  test('lets the page work and refuses everything else, in the browser', async ({
    page,
    site,
    problems,
  }) => {
    test.setTimeout(120_000);
    const watch = watchContext(page.context(), true);
    const admin = await site.bootstrapAdmin('Kovács Géza');
    await site.signIn(page.context(), admin);

    // The header as the browser got it on the page itself.
    const response = await page.goto('/');
    expect(response?.headers()['content-security-policy']).toBe(EXPECTED_CSP);
    await expect(page.locator('.tree a.card[aria-current="true"]')).toBeVisible();
    // The page itself drew the tree without a single violation (the fixture
    // checks that again at the end, for everything before this point).
    expect(problems.csp).toEqual([]);

    const { violations, outcomes } = await tryForbidden(page, FOREIGN);
    // These refusals were made on purpose: the reports and the browser's
    // console notes of them do not count against the test.
    expect(problems.csp.length).toBeGreaterThan(0);
    problems.csp.splice(0);
    problems.allow(/Refused to|Content Security Policy|violates the following/);
    problems.allow(/^(net::ERR_BLOCKED_BY_CSP|csp) GET https:\/\/other\.example\.net\//);
    expect(outcomes).toEqual({
      script: 'refused',
      styleElement: 'refused',
      styleAttribute: 'refused',
      eval: 'EvalError',
      function: 'EvalError',
      image: 'refused',
      connect: 'refused',
      base: 'refused',
      link: 'refused',
    });
    for (const directive of [
      'script-src-elem',
      'style-src-elem',
      'style-src-attr',
      'script-src',
      'img-src',
      'connect-src',
      'frame-src',
      'form-action',
      'base-uri',
    ]) {
      expect(violations, directive).toContain(directive);
    }
    // The page is still this site's page, and nothing left for elsewhere.
    expect(page.url()).toBe(`${ORIGIN}/`);
    expect(watch.foreign, 'requests to another origin').toEqual([]);
    expect(
      await page.evaluate(() => Object.keys(window).filter((key) => key.startsWith('__csp'))),
    ).toEqual([]);
  });
});

/** Everything the browser keeps for the site in web storage, as one text. */
async function storageDump(page: Page): Promise<string> {
  return page.evaluate(() => {
    const all: string[] = [];
    for (const storage of [window.localStorage, window.sessionStorage]) {
      for (let i = 0; i < storage.length; i++) {
        const key = storage.key(i) ?? '';
        all.push(`${key}=${storage.getItem(key) ?? ''}`);
      }
    }
    return all.join('\n');
  });
}

async function signOutFromAbout(page: Page): Promise<void> {
  await page.goto('/about');
  await page.getByRole('button', { name: hu('home.signOut') }).click();
  await page.getByRole('button', { name: hu('home.signOut.confirm') }).click();
  await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
}

test.describe('the sign-in link', () => {
  test.use({ tree: 'small' });

  test('its token goes only into the body of the join request, and signing out leaves nothing behind', async ({
    page,
    site,
    problems,
  }) => {
    test.setTimeout(120_000);
    problems.allow(ABORTED_AVATAR);
    const admin = await site.bootstrapAdmin('Kovács Géza');
    const { invite, account } = await site.createAccount(admin, {
      name: 'Szabó Borbála',
      person: 'I28',
    });
    const consoleText: string[] = [];
    page.on('console', (message) => consoleText.push(message.text()));
    const sent: { url: string; referer: string; body: string }[] = [];
    page.on('request', (request) => {
      sent.push({
        url: request.url(),
        referer: request.headers().referer ?? '',
        body: request.postData() ?? '',
      });
    });

    await page.goto(invite.link);
    await expect(page.getByRole('button', { name: new RegExp(hu('join.button')) })).toBeVisible();
    // Out of the address bar and the history entry before anything else.
    expect(page.url()).toBe(`${ORIGIN}/join`);
    expect(await page.evaluate(() => window.location.hash)).toBe('');
    expect(JSON.stringify(await page.evaluate(() => window.history.state))).not.toContain(
      invite.token,
    );
    expect(await storageDump(page)).not.toContain(invite.token);

    await page.getByRole('button', { name: new RegExp(hu('join.button')) }).click();
    await expect(page.locator('.tree a.card[aria-current="true"]')).toBeVisible();

    const carrying = sent.filter(
      (request) =>
        request.url.includes(invite.token) ||
        request.referer.includes(invite.token) ||
        request.body.includes(invite.token),
    );
    expect(carrying.map((request) => request.url)).toEqual([`${ORIGIN}/api/join`]);
    expect(carrying[0]?.body).toBe(JSON.stringify({ token: invite.token }));
    // No request of the page carries a Referer at all (no-referrer).
    expect(sent.filter((request) => request.referer !== '').map((request) => request.url)).toEqual(
      [],
    );
    expect(await storageDump(page)).not.toContain(invite.token);
    expect(consoleText.join('\n')).not.toContain(invite.token);

    // A half-typed edit is kept in this browser while signed in …
    await page.goto('/person/I28/edit');
    const note = page.locator('[data-field="note"] textarea');
    await note.fill('Félig megírt jegyzet Ödönről.');
    await expect.poll(() => storageDump(page)).toContain('Ödönről');

    // … and gone once the member signs out on purpose; Back shows no names.
    await signOutFromAbout(page);
    expect(await storageDump(page)).not.toContain('Ödönről');
    expect(await storageDump(page)).not.toContain(account.id);
    await page.goBack();
    await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
    await expect(page.locator('.tree, aside.panel, article.page, form')).toHaveCount(0);
    await page.goBack();
    await expect(page.getByRole('heading', { level: 1, name: hu('welcome.title') })).toBeVisible();
    await expect(page.locator('.tree, aside.panel, article.page, form')).toHaveCount(0);
  });
});

test.describe('odd addresses', () => {
  test.use({ tree: 'small' });

  const ODD = [
    '//evil.example.org',
    '//evil.example.org/tree/I28',
    '/\\evil.example.org',
    '/%2F%2Fevil.example.org',
    '/%5Cevil.example.org',
    '/%2fevil.example.org/',
    '/./%2F/evil.example.org',
    '/join?next=https://evil.example.org/&return=//evil.example.org',
    '/?lang=//evil.example.org',
    '/person/I28%2F..%2F..%2F%2Fevil.example.org',
    '/tree/javascript:alert(1)',
    '/admin/%2F%2Fevil.example.org',
  ];

  async function visitAll(page: Page, problems: Problems): Promise<string[]> {
    problems.allow(ABORTED_AVATAR);
    // Refused paths answer 404 (the app's page, or the plain refusal) and
    // the redirects of the server's path cleaning are no failure either.
    problems.allow(/^404 GET https:\/\/csaladfa\.example\.org\//);
    problems.allow(/status of 404 .*\[https:\/\/csaladfa\.example\.org\//);
    const landed: string[] = [];
    for (const path of ODD) {
      await page.goto(`${ORIGIN}${path}`);
      await page.waitForLoadState('load');
      landed.push(`${path} -> ${new URL(page.url()).origin}`);
      expect(new URL(page.url()).origin, path).toBe(ORIGIN);
      // When the app is drawn, every link on it stays on this site.
      if ((await page.locator('#app').count()) > 0) await expectInert(page, path);
    }
    return landed;
  }

  test('keep a visitor on this site', async ({ page, problems }) => {
    test.setTimeout(120_000);
    const watch = watchContext(page.context());
    console.log((await visitAll(page, problems)).join('\n'));
    expect(watch.foreign).toEqual([]);
  });

  test('keep a signed-in member on this site, also after a page that sends them on', async ({
    page,
    site,
    problems,
  }) => {
    test.setTimeout(120_000);
    const watch = watchContext(page.context());
    const admin = await site.bootstrapAdmin('Kovács Géza');
    await site.signIn(page.context(), admin);
    await visitAll(page, problems);
    // The button of the "not found" page leads home, on this site.
    await page.goto(`${ORIGIN}/tree/javascript:alert(1)`);
    await page.getByRole('link', { name: hu('missing.home') }).click();
    expect(page.url()).toBe(`${ORIGIN}/`);
    expect(watch.foreign).toEqual([]);
  });
});
