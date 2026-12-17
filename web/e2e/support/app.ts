// What a browser test of the application gets (every spec of this
// folder). Import `test` and `expect` from here, not from @playwright/test.
//
//   site       the REAL server binary on a fresh, empty data folder, behind
//              the stand-in for nginx (e2e/site/standin.mjs), started anew
//              for every test. `test.use({ tree: 'small' })` loads one of
//              the sample trees of testdata/fixtures first. Helpers: the
//              first admin link through the real `familytree admin invite`,
//              accounts and invites through the API, signing a browser in
//              as a given role, further devices.
//   problems   every page of the test is watched for anything the
//              Content-Security-Policy blocks, for errors in the console
//              and for failed requests; the test fails if there was any
//              that it did not say it expects (`problems.allow(...)`).
//   page       the usual page: https://csaladfa.example.org/ resolves to the
//              stand-in, at 1280x800 or 390x844, in hu-HU.
import { mkdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import {
  test as base,
  expect,
  type Browser,
  type BrowserContext,
  type BrowserContextOptions,
  type Page,
  type TestInfo,
} from '@playwright/test';
import type { JoinAnswer, Me, Role, StepUp, TextSize } from '../../src/lib/api';
import type { Lang } from '../../src/lib/i18n';
import { SiteClient, type ClientOptions } from './client';
import { CONTROL_URL, ORIGIN, SESSION_COOKIE } from './settings';

/** Where results go: the folder `make e2e` exports. */
export const OUT = process.env.E2E_OUT ?? 'test-results';

/** The admin password the helpers set. */
export const ADMIN_PASSWORD = 'lila tehén repül az égen';

export interface CspViolation {
  directive: string;
  blocked: string;
  sample: string;
  source: string;
  line: number;
}

export interface Problems {
  csp: CspViolation[];
  /** Console messages of level "error" and uncaught exceptions, with the address they are about. */
  errors: string[];
  /** "401 GET https://…/api/me" for every answer from 400 up; "net::ERR_… GET https://…" for requests that failed. */
  failedRequests: string[];
  /**
   * Says that the test expects a failed request or console error: anything
   * in `errors` or `failedRequests` that matches is not held against it.
   */
  allow(pattern: RegExp): void;
}

/** An invite as the server hands it out: the link is shown once. */
export interface Invite {
  /** https://csaladfa.example.org/join#<token> */
  link: string;
  token: string;
}

/** An account as the administrators see it (docs/API.md, "Accounts"); the fields the tests use. */
export interface Account {
  id: string;
  name: string;
  role: Role;
  lang: Lang;
  textSize: TextSize;
  person: string | null;
  disabled: boolean;
  state: 'never-opened' | 'signed-in' | 'signed-out';
  devices: number;
  invite: null | {
    id: string;
    state: 'unused' | 'open' | 'spent' | 'expired' | 'ended';
    uses: number;
  };
  hasPassword: boolean;
}

/** Somebody who is signed in on a Node-side "device". */
export interface Member {
  client: SiteClient;
  me: Me;
}

export interface NewAccount {
  name: string;
  role?: Role;
  lang?: Lang;
  textSize?: TextSize;
  person?: string;
}

export interface Site {
  /** The data folder of the running server (inside the test container). */
  dataDir: string;
  /** The loopback port the server itself listens on: what nginx talks to, and nobody else should. */
  appPort: number;
  /** Stops the server and starts it again on a new, empty data folder. Every test begins with one. */
  reset(options?: {
    tree?: 'small' | 'big' | null;
    env?: Record<string, string>;
    /**
     * After this many requests to /api/join the stand-in answers like
     * nginx's own rate limit on that route: an HTML 429, not the API's JSON.
     */
    joinLimit?: number;
  }): Promise<void>;
  /** Stops the server; the site then answers 502 as it does behind nginx while the container restarts. */
  stop(): Promise<void>;
  /**
   * Stops the server and starts it again on the same data folder, as a
   * restart of the container does (502 in between); resolves once it answers.
   */
  restart(): Promise<void>;
  /** Runs the server binary with arguments, as `docker compose exec familytree /familytree …` does. */
  cli(...args: string[]): Promise<{ code: number; stdout: string; stderr: string }>;
  /** `familytree admin invite …`: the first administrator's link on a new site, a fresh one later. */
  adminInvite(...args: string[]): Promise<Invite>;
  /** Everything the server has written to its log since it started. */
  logs(): Promise<string>;
  /** A device that is not signed in. */
  client(options?: Partial<ClientOptions>): SiteClient;
  /** Presses the join button of an invite on a device (a new one unless given). */
  redeem(
    invite: Invite | string,
    client?: SiteClient,
  ): Promise<{ client: SiteClient; answer: JoinAnswer }>;
  /**
   * The first administrator, through the real path: `familytree admin
   * invite`, the link redeemed, the admin password set (ADMIN_PASSWORD), so
   * the admin window is open for the next 30 minutes.
   */
  bootstrapAdmin(name?: string): Promise<Member>;
  /** Creates an account with its invite, as the administrator given. */
  createAccount(admin: Member, account: NewAccount): Promise<{ account: Account; invite: Invite }>;
  /** A fresh invite for an account (the earlier one stops working). */
  newInvite(admin: Member, accountId: string): Promise<Invite>;
  /** The account as the administrators see it now. */
  account(admin: Member, accountId: string): Promise<Account>;
  /** Creates an account and signs it in on a new device. */
  member(
    admin: Member,
    account: NewAccount,
  ): Promise<Member & { account: Account; invite: Invite }>;
  /** Signs a browser context in as a member: it gets that device's session cookie. */
  signIn(context: BrowserContext, member: Member): Promise<void>;
  /**
   * Another browser (its own cookies and storage) with the window, language
   * and so on of the project, watched for problems like the main page.
   */
  newDevice(options?: BrowserContextOptions): Promise<Page>;
}

declare global {
  interface Window {
    __reportCspViolation?: (violation: CspViolation) => void;
  }
}

async function control<T>(path: string, body?: unknown): Promise<T> {
  const response = await fetch(`${CONTROL_URL}${path}`, {
    method: body === undefined ? 'GET' : 'POST',
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  if (!response.ok) throw new Error(`stand-in ${path}: ${response.status} ${text}`);
  return (response.headers.get('content-type') ?? '').startsWith('application/json')
    ? (JSON.parse(text) as T)
    : (text as T);
}

interface StandinState {
  running: boolean;
  dataDir: string | null;
  appPort: number | null;
  cert: string;
}

/** The token of an invite link. */
export function tokenOf(link: string): string {
  const token = /\/join#([A-Za-z0-9_-]+)$/.exec(link.trim())?.[1];
  if (!token)
    throw new Error('not an invite link (the link itself is not printed: it is a secret)');
  return token;
}

function inviteFrom(link: string): Invite {
  const trimmed = link.trim();
  const token = tokenOf(trimmed);
  if (trimmed !== `${ORIGIN}/join#${token}`) {
    throw new Error(`an invite link must be built from the public address ${ORIGIN}`);
  }
  return { link: trimmed, token };
}

/** Watches every page of a context. */
async function watch(context: BrowserContext, problems: Problems): Promise<void> {
  await context.exposeBinding('__reportCspViolation', (_source, violation: CspViolation) => {
    problems.csp.push(violation);
  });
  await context.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      window.__reportCspViolation?.({
        directive: event.effectiveDirective,
        blocked: event.blockedURI,
        sample: event.sample,
        source: event.sourceFile,
        line: event.lineNumber,
      });
    });
  });
  context.on('console', (message) => {
    if (message.type() === 'error') {
      problems.errors.push(`${message.text()} [${message.location().url}]`);
    }
  });
  context.on('weberror', (error) => problems.errors.push(String(error.error())));
  context.on('response', (response) => {
    if (response.status() >= 400) {
      problems.failedRequests.push(
        `${response.status()} ${response.request().method()} ${response.url()}`,
      );
    }
  });
  context.on('requestfailed', (request) => {
    problems.failedRequests.push(
      `${request.failure()?.errorText ?? 'failed'} ${request.method()} ${request.url()}`,
    );
  });
}

/**
 * The one thing every page of somebody who is not signed in does: it asks
 * `GET /api/me` and is told 401, which is how the page learns that nobody is
 * signed in (docs/API.md). The browser notes every 4xx answer in its console.
 */
const NOT_SIGNED_IN =
  /(^401 GET |status of 401 \([^)]*\) \[)https:\/\/csaladfa\.example\.org\/api\/me\]?$/;

/** The context options of the project a test runs in (window, language, touch …). */
function projectOptions(testInfo: TestInfo): BrowserContextOptions {
  const use = testInfo.project.use;
  return {
    viewport: use.viewport,
    userAgent: use.userAgent,
    deviceScaleFactor: use.deviceScaleFactor,
    isMobile: use.isMobile,
    hasTouch: use.hasTouch,
    locale: use.locale,
    timezoneId: use.timezoneId,
    baseURL: use.baseURL,
    ignoreHTTPSErrors: use.ignoreHTTPSErrors,
  };
}

function makeSite(
  state: StandinState,
  browser: Browser,
  testInfo: TestInfo,
  problems: Problems,
  opened: BrowserContext[],
): Site {
  let current = state;
  const site: Site = {
    get dataDir() {
      if (current.dataDir === null) throw new Error('the server is not running');
      return current.dataDir;
    },
    get appPort() {
      if (current.appPort === null) throw new Error('the server is not running');
      return current.appPort;
    },
    async reset(options = {}) {
      current = await control<StandinState>('/reset', {
        fixture: options.tree ?? null,
        env: options.env ?? {},
        joinLimit: options.joinLimit ?? null,
      });
    },
    async stop() {
      current = await control<StandinState>('/stop', {});
    },
    async restart() {
      current = await control<StandinState>('/restart', {});
    },
    cli: (...args) => control('/cli', { args }),
    async adminInvite(...args) {
      const result = await site.cli('admin', 'invite', ...args);
      if (result.code !== 0) {
        throw new Error(`familytree admin invite: exit ${result.code}\n${result.stderr}`);
      }
      // The link stands alone on standard output.
      return inviteFrom(result.stdout);
    },
    logs: () => control<string>('/logs'),
    client: (options = {}) => new SiteClient({ cert: current.cert, ...options }),
    async redeem(invite, client = site.client()) {
      const token = typeof invite === 'string' ? tokenOf(invite) : invite.token;
      const answer = await client.ok<JoinAnswer>('POST', '/api/join', { token });
      return { client, answer };
    },
    async bootstrapAdmin(name = 'Kovács Géza') {
      const invite = await site.adminInvite('--name', name);
      const { client, answer } = await site.redeem(invite);
      if (answer.outcome !== 'ok')
        throw new Error(`the first admin link answered "${answer.outcome}"`);
      await client.ok<StepUp>('POST', '/api/admin/stepup/password', { new: ADMIN_PASSWORD });
      return { client, me: await client.ok<Me>('GET', '/api/me') };
    },
    async createAccount(admin, account) {
      const created = await admin.client.ok<{ account: Account; invite: { link: string } }>(
        'POST',
        '/api/admin/accounts',
        account,
      );
      return { account: created.account, invite: inviteFrom(created.invite.link) };
    },
    async newInvite(admin, accountId) {
      const made = await admin.client.ok<{ invite: { link: string } }>(
        'POST',
        `/api/admin/accounts/${accountId}/invite`,
      );
      return inviteFrom(made.invite.link);
    },
    async account(admin, accountId) {
      const got = await admin.client.ok<{ account: Account }>(
        'GET',
        `/api/admin/accounts/${accountId}`,
      );
      return got.account;
    },
    async member(admin, account) {
      const created = await site.createAccount(admin, account);
      const { client, answer } = await site.redeem(created.invite);
      if (answer.outcome !== 'ok') throw new Error(`the invite answered "${answer.outcome}"`);
      return { client, me: answer.me, ...created };
    },
    async signIn(context, member) {
      if (member.client.session === '') throw new Error('signIn: this member is not signed in');
      await context.addCookies([
        {
          name: SESSION_COOKIE,
          value: member.client.session,
          url: `${ORIGIN}/`,
          httpOnly: true,
          secure: true,
          sameSite: 'Lax',
          ...(member.client.sessionExpires > 0 ? { expires: member.client.sessionExpires } : {}),
        },
      ]);
      const set = (await context.cookies(ORIGIN)).some((cookie) => cookie.name === SESSION_COOKIE);
      if (!set) throw new Error('signIn: the browser did not take the session cookie');
    },
    async newDevice(options = {}) {
      const context = await browser.newContext({ ...projectOptions(testInfo), ...options });
      opened.push(context);
      await watch(context, problems);
      return context.newPage();
    },
  };
  return site;
}

export const test = base.extend<{
  /** The tree the server starts with: none (an empty site) or a sample tree of testdata/fixtures. */
  tree: 'small' | 'big' | null;
  problems: Problems;
  site: Site;
}>({
  tree: [null, { option: true }],

  problems: [
    async ({ context }, use) => {
      // A font still on its way when the test leaves the page is cancelled
      // by the browser (seen on a loaded host). A font that is missing or
      // refused answers with a status and is still counted.
      // The same holds for the side panel's note and "Utolsó módosítás" (it
      // asks for the person 150 ms after they are shown) when the test moves
      // on before the answer is in: the browser cancels it. A person that is
      // missing or refused answers with a status and is still counted.
      const allowed: RegExp[] = [
        NOT_SIGNED_IN,
        /^net::ERR_ABORTED GET https:\/\/[^/]+\/assets\/[^/]+\.woff2$/,
        /^net::ERR_ABORTED GET https:\/\/[^/]+\/api\/people\/I\d+$/,
      ];
      const problems: Problems = {
        csp: [],
        errors: [],
        failedRequests: [],
        allow: (pattern) => allowed.push(pattern),
      };
      await watch(context, problems);
      await use(problems);
      const unexpected = (entries: string[]) =>
        entries.filter((entry) => !allowed.some((pattern) => pattern.test(entry)));
      expect(problems.csp, 'Content-Security-Policy violations').toEqual([]);
      expect(unexpected(problems.errors), 'errors in the console').toEqual([]);
      expect(unexpected(problems.failedRequests), 'failed requests').toEqual([]);
    },
    { auto: true },
  ],

  site: [
    async ({ browser, problems, tree }, use, testInfo) => {
      const opened: BrowserContext[] = [];
      const started = await control<StandinState>('/reset', { fixture: tree, env: {} });
      const site = makeSite(started, browser, testInfo, problems, opened);
      await use(site);
      for (const context of opened) await context.close();
      if (testInfo.status !== testInfo.expectedStatus) {
        // The server's side of a failed test. It holds no names and no
        // tokens (a test checks that).
        await testInfo.attach('server-log', { body: await site.logs(), contentType: 'text/plain' });
      }
    },
    { auto: true },
  ],
});

export { expect };

function outFile(folder: string, name: string): string {
  const file = join(OUT, folder, name);
  mkdirSync(dirname(file), { recursive: true });
  return file;
}

/** A picture of the whole page at CSS pixel size: <out>/screenshots/<name>.<project>.png. */
export async function screenshot(page: Page, testInfo: TestInfo, name: string): Promise<void> {
  await page.screenshot({
    path: outFile('screenshots', `${name}.${testInfo.project.name}.png`),
    scale: 'css',
    animations: 'disabled',
    fullPage: true,
  });
}

/**
 * The comfort rules for everything the family sees, measured on the page as
 * it is now: text of at least 18 px, things to press of at least 56 px in
 * both directions (a radio button or check box counts with its label), and
 * nothing wider than the window.
 */
export async function expectComfortable(page: Page): Promise<void> {
  const findings = await page.evaluate(() => {
    const found: string[] = [];
    const shown = (element: Element) => {
      const box = element.getBoundingClientRect();
      const style = getComputedStyle(element);
      return box.width > 0 && box.height > 0 && style.visibility !== 'hidden';
    };
    const words = (element: Element) =>
      (element.textContent || element.getAttribute('aria-label') || '').trim().slice(0, 40);

    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const parent = node.parentElement;
      if (!parent || (node.nodeValue ?? '').trim() === '') continue;
      if (parent.closest('script, style, noscript') || !shown(parent)) continue;
      const size = Number.parseFloat(getComputedStyle(parent).fontSize);
      if (size < 17.99) found.push(`text of ${size}px: "${words(parent)}"`);
    }

    const targets =
      'a[href], button, input:not([type="hidden"]), select, textarea, summary, [role="button"]';
    for (const element of document.querySelectorAll(targets)) {
      if (!shown(element)) continue;
      let hit: Element = element;
      if (element instanceof HTMLInputElement && ['radio', 'checkbox'].includes(element.type)) {
        hit = element.closest('label') ?? element;
      }
      const box = hit.getBoundingClientRect();
      if (box.width < 55.99 || box.height < 55.99) {
        found.push(
          `target of ${Math.round(box.width)}x${Math.round(box.height)}px: ` +
            `<${element.tagName.toLowerCase()}> "${words(hit)}"`,
        );
      }
    }

    const page = document.documentElement;
    if (page.scrollWidth > page.clientWidth) {
      found.push(`the page is ${page.scrollWidth}px wide in a window of ${page.clientWidth}px`);
    }
    return found;
  });
  expect(
    findings,
    'text under 18 px, targets under 56 px, or a page wider than the window',
  ).toEqual([]);
}
