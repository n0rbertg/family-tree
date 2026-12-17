// The state behind the join flow, against a made-up server: which screen a
// visitor gets, and that nothing redeems an invite but the press of the
// button.
import { describe, expect, it } from 'vitest';
import { createApi, type Me } from './api';
import { AppState, type Surroundings } from './app.svelte';
import { readArrival } from './arrival';
import { failureText } from './messages';

const TOKEN = 'Example_Token-0123456789abcdefghijklmnopqrs';

function me(over: Partial<Me> = {}): Me {
  return {
    account: {
      id: 'a0000000001',
      name: 'Nagy Réka',
      role: 'editor',
      lang: 'hu',
      textSize: 'normal',
    },
    person: null,
    device: { id: 'd1', label: 'Chrome · Windows', created: '', lastSeen: '' },
    stepUp: { active: false, hasPassword: false },
    tree: { state: 'ready', rev: 3 },
    ...over,
  };
}

const firstAdmin = (over: Partial<Me> = {}) =>
  me({
    account: {
      id: 'a0000000009',
      name: 'Kovács Géza',
      role: 'admin',
      lang: 'hu',
      textSize: 'normal',
    },
    stepUp: { active: false, hasPassword: false, canSetPassword: true },
    tree: { state: 'empty', rev: 1 },
    ...over,
  });

type Answer = { status: number; body: unknown } | 'offline';

/** A server that answers each route from a list, in order, and notes every request. */
function world(
  address: string,
  routes: Record<string, Answer[]>,
  chosenLang: string | null = null,
  extra: Partial<Surroundings> = {},
) {
  const url = new URL(address, 'https://csaladfa.example.org');
  const requests: { route: string; body: unknown; headers: Record<string, string> }[] = [];
  const addresses: string[] = [];
  const remembered: string[] = [];
  const env: Surroundings = {
    api: createApi(async (input, init) => {
      const route = `${init?.method ?? 'GET'} ${String(input)}`;
      requests.push({
        route,
        body: typeof init?.body === 'string' ? JSON.parse(init.body) : undefined,
        headers: (init?.headers ?? {}) as Record<string, string>,
      });
      const answer = routes[route]?.shift();
      if (answer === undefined) throw new Error(`the test did not expect ${route}`);
      if (answer === 'offline') throw new TypeError('Failed to fetch');
      return new Response(JSON.stringify(answer.body), {
        status: answer.status,
        headers: { 'Content-Type': 'application/json' },
      });
    }),
    arrival: readArrival(url),
    search: url.search,
    languages: ['hu-HU'],
    chosenLang,
    rememberLang: (lang) => remembered.push(lang),
    replaceAddress: (path) => addresses.push(path),
    ...extra,
  };
  return { app: new AppState(env), requests, addresses, remembered };
}

const routesOf = (w: { requests: { route: string }[] }) => w.requests.map((r) => r.route);
const noSession = { status: 401, body: { error: { code: 'not-signed-in' } } };
const ok = (body: unknown) => ({ status: 200, body });

describe('somebody without a link', () => {
  it('gets the welcome page and nothing else is asked', async () => {
    const w = world('/', {
      'GET /api/me': [noSession],
      'GET /api/public': [ok({ initialised: true, lang: 'hu', langs: ['hu', 'en'] })],
    });
    expect(w.app.screen).toBe('loading');
    await w.app.boot();
    expect(w.app.screen).toBe('welcome');
    expect(w.app.initialised).toBe(true);
    expect(routesOf(w)).toEqual(['GET /api/me', 'GET /api/public']);
  });

  it('is told when the site has no account yet', async () => {
    const w = world('/join', {
      'GET /api/me': [noSession],
      'GET /api/public': [ok({ initialised: false, lang: 'hu', langs: ['hu', 'en'] })],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('welcome');
    expect(w.app.initialised).toBe(false);
  });

  it('gets the offline page when the server cannot be asked, and can try again', async () => {
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': ['offline', { status: 502, body: 'restarting' }, noSession],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('offline');
    expect(w.app.bootFailure).toBe('network');
    await w.app.boot();
    expect(w.app.screen).toBe('offline');
    // The proxy's 502 while the site restarts: not the visitor's connection.
    expect(w.app.bootFailure).toBe('unavailable');
    await w.app.boot();
    // The link that was opened is still there.
    expect(w.app.screen).toBe('join');
    expect(w.app.bootFailure).toBeNull();
  });
});

describe('an invite link', () => {
  it('is redeemed by the press of the button and by nothing before it', async () => {
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [noSession],
      'POST /api/join': [ok({ outcome: 'ok', me: me() })],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('join');
    expect(routesOf(w)).toEqual(['GET /api/me']);

    await w.app.join();
    expect(w.app.screen).toBe('home');
    const press = w.requests[1];
    expect(press?.route).toBe('POST /api/join');
    // The token travels in the body, with what the server asks of every POST.
    expect(press?.body).toEqual({ token: TOKEN });
    expect(press?.headers).toEqual({ 'Content-Type': 'application/json', 'X-FT-Request': '1' });
    expect(w.requests.every((r) => !r.route.includes(TOKEN))).toBe(true);
    // The join page's address has done its work.
    expect(w.addresses).toEqual(['/']);
  });

  it('takes the language and the text size of the account', async () => {
    const account = { ...me().account, lang: 'en' as const, textSize: 'large' as const };
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [noSession],
      'POST /api/join': [ok({ outcome: 'ok', me: me({ account }) })],
    });
    await w.app.boot();
    expect(w.app.lang).toBe('hu');
    expect(w.app.textSize).toBe('normal');
    await w.app.join();
    expect(w.app.lang).toBe('en');
    expect(w.app.textSize).toBe('large');
    expect(w.remembered).toEqual(['en']);
  });

  it('opened on a device that is signed in just goes on, and uses nothing up', async () => {
    const w = world(`/join#${TOKEN}`, { 'GET /api/me': [ok(me())] });
    await w.app.boot();
    expect(w.app.screen).toBe('home');
    expect(routesOf(w)).toEqual(['GET /api/me']);
    expect(w.addresses).toEqual(['/']);
    // The link may be somebody else's: that is offered, not done.
    expect(w.app.otherInvite).toBe(true);
  });

  it('of somebody else can be used on a signed-in device after all', async () => {
    const other = me({ account: { ...me().account, id: 'a0000000002', name: 'Kiss Tamás' } });
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [ok(me())],
      'POST /api/join': [ok({ outcome: 'ok', me: other })],
    });
    await w.app.boot();
    expect(await w.app.useOtherInvite()).toBeNull();
    expect(w.app.me?.account.name).toBe('Kiss Tamás');
    expect(w.app.otherInvite).toBe(false);
    expect(w.app.sameAccount).toBe(false);
  });

  it('that has expired gives the personal page with whom to call', async () => {
    const contact = { name: 'Kovács Géza', phone: '+36 30 123 4567' };
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [noSession],
      'POST /api/join': [ok({ outcome: 'expired', name: 'Kovács Mária', contact })],
    });
    await w.app.boot();
    await w.app.join();
    expect(w.app.screen).toBe('problem');
    expect(w.app.problem).toEqual({ kind: 'expired', name: 'Kovács Mária', contact });
    // A second press has nothing to send.
    await w.app.join();
    expect(routesOf(w)).toEqual(['GET /api/me', 'POST /api/join']);
  });

  it.each(['unknown', 'disabled'] as const)(
    'that is %s gives a page without a name',
    async (outcome) => {
      const w = world(`/join#${TOKEN}`, {
        'GET /api/me': [noSession],
        'POST /api/join': [ok({ outcome })],
      });
      await w.app.boot();
      await w.app.join();
      expect(w.app.screen).toBe('problem');
      expect(w.app.problem).toEqual({ kind: outcome });
    },
  );

  it('opened while the page is already there takes the place of what the page showed', async () => {
    const w = world('/', {
      'GET /api/me': [noSession],
      'GET /api/public': [ok({ initialised: true, lang: 'hu', langs: ['hu', 'en'] })],
      'POST /api/join': [ok({ outcome: 'unknown' }), ok({ outcome: 'ok', me: me() })],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('welcome');
    w.app.openInvite('first');
    expect(w.app.screen).toBe('join');
    await w.app.join();
    expect(w.app.screen).toBe('problem');
    // The right link, pasted over the wrong one.
    w.app.openInvite(TOKEN);
    expect(w.app.screen).toBe('join');
    await w.app.join();
    expect(w.requests.at(-1)?.body).toEqual({ token: TOKEN });
    expect(w.app.screen).toBe('home');
    // The address bar showed /join by then; signed in, it shows the site's own.
    expect(w.addresses).toEqual(['/']);
    // An address without a token changes nothing.
    w.app.openInvite('');
    expect(w.app.screen).toBe('home');
    expect(w.app.otherInvite).toBe(false);
  });

  it('survives a press that could not be answered: the button works again', async () => {
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [noSession],
      'POST /api/join': [
        { status: 429, body: { error: { code: 'rate-limited', retryAfter: 7 } } },
        'offline',
        ok({ outcome: 'ok', me: me() }),
      ],
    });
    await w.app.boot();
    await w.app.join();
    expect(w.app.screen).toBe('join');
    expect(w.app.joinFailure).toEqual({ code: 'rate-limited', values: { retryAfter: 7 } });
    expect(failureText('hu', w.app.joinFailure!)).toContain('Túl sok próbálkozás');
    await w.app.join();
    expect(w.app.joinFailure?.code).toBe('network');
    await w.app.join();
    expect(w.app.screen).toBe('home');
    expect(w.app.joinFailure).toBeNull();
  });
});

describe('the first administrator', () => {
  it('sets the admin password, then starts with themselves', async () => {
    const open = { active: true, hasPassword: true, remaining: 1800 };
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [
        noSession,
        ok(firstAdmin({ stepUp: open, person: 'I1', tree: { state: 'ready', rev: 2 } })),
      ],
      'POST /api/join': [ok({ outcome: 'ok', me: firstAdmin() })],
      'POST /api/admin/stepup/password': [
        { status: 400, body: { error: { code: 'password-too-short', min: 15 } } },
        ok(open),
      ],
      'POST /api/tree/start': [ok({ rev: 2, seq: 1, person: 'I1', linked: true })],
    });
    await w.app.boot();
    await w.app.join();
    expect(w.app.screen).toBe('password');

    const refused = await w.app.setPassword('rövid');
    expect(refused).toEqual({ code: 'password-too-short', values: { min: 15 } });
    expect(failureText('hu', refused!)).toBe('A jelszó túl rövid: legalább 15 karakter kell.');
    expect(w.app.screen).toBe('password');

    expect(await w.app.setPassword('lila tehén repül az égen')).toBeNull();
    expect(w.requests.at(-1)?.body).toEqual({ new: 'lila tehén repül az égen' });
    expect(w.app.screen).toBe('start');

    const facts = { surname: 'Kovács', given: 'Géza', sex: 'M' as const, birth: { y: 1975 } };
    expect(await w.app.startTree(facts, null)).toBeNull();
    expect(w.requests.at(-2)).toMatchObject({ route: 'POST /api/tree/start', body: { facts } });
    expect(w.app.screen).toBe('home');
    expect(w.app.me?.person).toBe('I1');
  });

  it('is asked for the password again when the admin window has closed', async () => {
    const open = { active: true, hasPassword: true, remaining: 1800 };
    const w = world('/', {
      'GET /api/me': [
        ok(firstAdmin({ stepUp: open })),
        ok(firstAdmin({ stepUp: open, person: 'I1', tree: { state: 'ready', rev: 2 } })),
      ],
      'POST /api/tree/start': [
        { status: 403, body: { error: { code: 'step-up-required' } } },
        ok({ rev: 2, seq: 1, person: 'I1', linked: true }),
      ],
      'POST /api/admin/stepup': [
        { status: 403, body: { error: { code: 'wrong-password', retryAfter: 1 } } },
        ok(open),
      ],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('start');
    expect((await w.app.startTree({ given: 'Géza' }, null))?.code).toBe('step-up-required');
    expect(w.app.me?.stepUp).toEqual({ ...open, active: false });

    expect((await w.app.startTree({ given: 'Géza' }, 'nem ez a jelszó volt'))?.code).toBe(
      'wrong-password',
    );
    expect(await w.app.startTree({ given: 'Géza' }, 'lila tehén repül az égen')).toBeNull();
    expect(w.app.screen).toBe('home');
  });

  it('needs a new invitation to set the password on a device that may not', async () => {
    // Signed in to an administrator's account that has no password, but not
    // with the invitation issued for setting it (or more than a day ago).
    const w = world('/', {
      'GET /api/me': [ok(firstAdmin({ stepUp: { active: false, hasPassword: false } }))],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('home');
    expect(w.app.needsFreshLink).toBe(true);
    w.app.openStart();
    expect(w.app.screen).toBe('home');
  });

  it('sets the password after opening the new invitation on the same device', async () => {
    const stuck = firstAdmin({ stepUp: { active: false, hasPassword: false } });
    const fresh = firstAdmin({
      device: { ...stuck.device, id: 'd2' },
      stepUp: { active: false, hasPassword: false, canSetPassword: true },
    });
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [ok(stuck)],
      'POST /api/join': [ok({ outcome: 'ok', me: fresh })],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('home');
    expect(w.app.needsFreshLink).toBe(true);
    expect(w.app.otherInvite).toBe(true);
    expect(await w.app.useOtherInvite()).toBeNull();
    // The server signed the device in afresh: no "your own invitation" note.
    expect(w.app.sameAccount).toBe(false);
    expect(w.app.needsFreshLink).toBe(false);
    expect(w.app.screen).toBe('password');
  });

  it('says the invitation changed nothing when the server kept the device as it was', async () => {
    const stuck = firstAdmin({ stepUp: { active: false, hasPassword: false } });
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [ok(stuck)],
      'POST /api/join': [ok({ outcome: 'ok', me: stuck })],
    });
    await w.app.boot();
    expect(await w.app.useOtherInvite()).toBeNull();
    expect(w.app.sameAccount).toBe(true);
    expect(w.app.screen).toBe('home');
    expect(w.app.needsFreshLink).toBe(true);
  });

  it("says why another account's invite did nothing when that account is on five devices", async () => {
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [ok(me())],
      'POST /api/join': [ok({ outcome: 'device-limit', name: 'Kiss Tamás' })],
    });
    await w.app.boot();
    expect(w.app.otherInvite).toBe(true);
    expect(await w.app.useOtherInvite()).toBeNull();
    // Not "this is your own invitation": the right note, and still signed in.
    expect(w.app.sameAccount).toBe(false);
    expect(w.app.otherRefused).toBe('device-limit');
    expect(w.app.otherInvite).toBe(false);
    expect(w.app.me?.account.name).toBe('Nagy Réka');
    expect(w.app.screen).toBe('home');
  });

  it('names an expired or unusable invite of another account as such', async () => {
    for (const [outcome, refusal] of [
      ['expired', 'expired'],
      ['unknown', 'refused'],
      ['disabled', 'refused'],
    ] as const) {
      const w = world(`/join#${TOKEN}`, {
        'GET /api/me': [ok(me())],
        'POST /api/join': [
          ok(outcome === 'expired' ? { outcome, name: 'Kiss Tamás' } : { outcome }),
        ],
      });
      await w.app.boot();
      await w.app.useOtherInvite();
      expect(w.app.otherRefused, outcome).toBe(refusal);
      expect(w.app.sameAccount, outcome).toBe(false);
    }
  });

  it('is told so when the day ran out while the password form was open', async () => {
    const w = world('/', {
      'GET /api/me': [ok(firstAdmin())],
      'POST /api/admin/stepup/password': [
        { status: 403, body: { error: { code: 'fresh-link-required' } } },
      ],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('password');
    expect(w.app.needsFreshLink).toBe(false);
    const refused = await w.app.setPassword('lila tehén repül az égen');
    expect(refused?.code).toBe('fresh-link-required');
    expect(failureText('en', refused!)).toContain('new invitation');
    expect(w.app.screen).toBe('home');
    expect(w.app.needsFreshLink).toBe(true);
  });

  it('may leave "start with yourself" for later and come back to it', async () => {
    const w = world('/', {
      'GET /api/me': [ok(firstAdmin({ stepUp: { active: true, hasPassword: true } }))],
    });
    await w.app.boot();
    expect(w.app.screen).toBe('start');
    w.app.skipStart();
    expect(w.app.screen).toBe('home');
    w.app.openStart();
    expect(w.app.screen).toBe('start');
  });
});

describe('a signed-in device', () => {
  it('changes the language for the account too', async () => {
    const english = me({ account: { ...me().account, lang: 'en' } });
    const w = world('/', { 'GET /api/me': [ok(me())], 'POST /api/me': [ok(english)] });
    await w.app.boot();
    await w.app.chooseLang('en');
    expect(w.app.lang).toBe('en');
    expect(w.requests.at(-1)).toMatchObject({ route: 'POST /api/me', body: { lang: 'en' } });
    expect(w.remembered).toEqual(['hu', 'en', 'en']);
  });

  it('signs out to the welcome page', async () => {
    const w = world('/', { 'GET /api/me': [ok(me())], 'POST /api/signout': [ok({ ok: true })] });
    await w.app.boot();
    expect(await w.app.signOut()).toBeNull();
    expect(w.app.screen).toBe('welcome');
    expect(w.app.me).toBeNull();
  });

  it('follows the tree going read-only and being repaired while the page stays open', async () => {
    const broken = me({ tree: { state: 'needs-admin', rev: 3 } });
    const repaired = me({ tree: { state: 'ready', rev: 5 } });
    const w = world('/', {
      'GET /api/me': [ok(me()), ok(broken), ok(broken), ok(repaired), 'offline'],
    });
    await w.app.boot();
    expect(w.app.readOnly).toBe(false);
    await w.app.recheck();
    expect(w.app.readOnly).toBe(true);
    const same = w.app.me;
    await w.app.recheck();
    // Nothing new: the same object, so nothing on the screen is drawn again.
    expect(w.app.me).toBe(same);
    await w.app.recheck();
    expect(w.app.readOnly).toBe(false);
    expect(w.app.me?.tree.rev).toBe(5);
    // A check that cannot reach the server changes nothing.
    await w.app.recheck();
    expect(w.app.readOnly).toBe(false);
    expect(w.app.screen).toBe('home');
  });

  it('follows a role change by another administrator, and keeps the language chosen here', async () => {
    const viewer = me({ account: { ...me().account, role: 'viewer', lang: 'en' } });
    const w = world('/', { 'GET /api/me': [ok(me()), ok(viewer)] });
    await w.app.boot();
    expect(w.app.canEdit).toBe(true);
    await w.app.recheck();
    expect(w.app.canEdit).toBe(false);
    expect(w.app.lang).toBe('hu');
  });

  it('whose session has ended lands on the welcome page at its next action', async () => {
    const w = world('/', { 'GET /api/me': [ok(me())], 'POST /api/me': [noSession] });
    await w.app.boot();
    await w.app.chooseLang('en');
    expect(w.app.screen).toBe('welcome');
    // The page stays in the language just chosen.
    expect(w.app.lang).toBe('en');
  });
});

describe('before sign-in', () => {
  it('the language switch is for this device only', async () => {
    const w = world('/?lang=en', {
      'GET /api/me': [noSession],
      'GET /api/public': [ok({ initialised: true, lang: 'hu', langs: ['hu', 'en'] })],
    });
    expect(w.app.lang).toBe('en');
    await w.app.boot();
    await w.app.chooseLang('hu');
    expect(w.app.lang).toBe('hu');
    expect(w.remembered).toEqual(['hu']);
    expect(routesOf(w)).toEqual(['GET /api/me', 'GET /api/public']);
  });

  it('an earlier choice on this device wins over the address', () => {
    expect(world('/?lang=en', {}, 'hu').app.lang).toBe('hu');
  });
});

describe('text size and the way back after signing in', () => {
  it('applies a chosen text size at once and keeps it on the account', async () => {
    const w = world('/', {
      'GET /api/me': [ok(me())],
      'POST /api/me': [ok(me({ account: { ...me().account, textSize: 'large' } }))],
    });
    await w.app.boot();
    const pending = w.app.chooseTextSize('large');
    expect(w.app.textSize).toBe('large');
    await pending;
    expect(w.requests.at(-1)?.body).toEqual({ textSize: 'large' });
    expect(w.app.me?.account.textSize).toBe('large');
    expect(w.app.textSize).toBe('large');
  });

  it('keeps the chosen size on the page when the server could not be told', async () => {
    const w = world('/', {
      'GET /api/me': [ok(me())],
      'POST /api/me': ['offline'],
    });
    await w.app.boot();
    await w.app.chooseTextSize('large');
    expect(w.app.textSize).toBe('large');
    expect(w.app.me?.account.textSize).toBe('normal');
  });

  it("brings a visitor to the person's address they opened before signing in", async () => {
    const kept: string[] = [];
    const store = {
      save: (path: string) => kept.push(path),
      take: () => kept.shift() ?? null,
    };
    // Not signed in, at a person's address: the address is kept.
    const before = world(
      '/person/I5',
      {
        'GET /api/me': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
        'GET /api/public': [ok({ initialised: true, lang: 'hu', langs: ['hu', 'en'] })],
      },
      null,
      { pathname: '/person/I5', returnPath: store },
    );
    await before.app.boot();
    expect(before.app.screen).toBe('welcome');
    expect(kept).toEqual(['/person/I5']);
    // The invite link, opened in the same tab, signs in and goes there.
    const after = world(
      `/join#${TOKEN}`,
      {
        'GET /api/me': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
        'POST /api/join': [ok({ outcome: 'ok', me: me() })],
      },
      null,
      { pathname: '/join', returnPath: store },
    );
    await after.app.boot();
    await after.app.join();
    expect(after.addresses).toEqual(['/person/I5']);
    expect(kept).toEqual([]);
  });

  it('keeps the address shown when the session ends while the page is open', async () => {
    const kept: string[] = [];
    const store = {
      save: (path: string) => kept.push(path),
      take: () => kept.shift() ?? null,
    };
    let shown = '/person/I27';
    const w = world(
      '/person/I27',
      {
        'GET /api/me': [ok(me())],
        'POST /api/me': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
      },
      null,
      { pathname: '/person/I27', returnPath: store, currentPath: () => shown },
    );
    await w.app.boot();
    expect(w.app.screen).toBe('home');
    // An answer of the tree or of a person page said 401.
    w.app.endSession();
    expect(w.app.screen).toBe('welcome');
    expect(kept).toEqual(['/person/I27']);
    // An action of the page itself that gets 401 does the same.
    kept.length = 0;
    const again = world(
      '/about',
      {
        'GET /api/me': [ok(me())],
        'POST /api/me': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
      },
      null,
      { pathname: '/about', returnPath: store, currentPath: () => shown },
    );
    shown = '/search';
    await again.app.boot();
    await again.app.chooseLang('en');
    expect(again.app.screen).toBe('welcome');
    expect(kept).toEqual(['/search']);
    // An address not worth coming back to is not kept.
    kept.length = 0;
    shown = '/valami/mas';
    const third = world('/', { 'GET /api/me': [ok(me())] }, null, {
      pathname: '/',
      returnPath: store,
      currentPath: () => shown,
    });
    await third.app.boot();
    third.app.endSession();
    expect(kept).toEqual([]);
  });

  it('lands on Kezdőlap after signing in when nothing was kept', async () => {
    const w = world(`/join#${TOKEN}`, {
      'GET /api/me': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
      'POST /api/join': [ok({ outcome: 'ok', me: me() })],
    });
    await w.app.boot();
    await w.app.join();
    expect(w.addresses).toEqual(['/']);
  });
});

describe('editing: who may, the form after sign-in, and the drafts of a shared computer', () => {
  const viewer = () =>
    me({
      account: {
        id: 'a0000000002',
        name: 'Fekete Ilona',
        role: 'viewer',
        lang: 'hu',
        textSize: 'normal',
      },
    });

  it('lets editors and administrators edit, and no viewer', async () => {
    const editor = world('/', { 'GET /api/me': [ok(me())] });
    await editor.app.boot();
    expect(editor.app.canEdit).toBe(true);
    const looker = world('/', { 'GET /api/me': [ok(viewer())] });
    await looker.app.boot();
    expect(looker.app.canEdit).toBe(false);
  });

  it('marks the tree read-only for every screen after a 503 needs-admin', async () => {
    const w = world('/', { 'GET /api/me': [ok(me())] });
    await w.app.boot();
    expect(w.app.readOnly).toBe(false);
    w.app.noteReadOnly();
    expect(w.app.readOnly).toBe(true);
    expect(w.app.me?.tree.state).toBe('needs-admin');
  });

  it('comes back to a form after the session ended in the middle of it', async () => {
    const kept: string[] = [];
    const store = { save: (path: string) => kept.push(path), take: () => kept.shift() ?? null };
    const w = world('/person/I27/edit', { 'GET /api/me': [ok(me())] }, null, {
      pathname: '/person/I27/edit',
      returnPath: store,
      currentPath: () => '/person/I27/edit',
    });
    await w.app.boot();
    w.app.endSession();
    expect(kept).toEqual(['/person/I27/edit']);
    const back = world(
      `/join#${TOKEN}`,
      {
        'GET /api/me': [noSession],
        'POST /api/join': [ok({ outcome: 'ok', me: me() })],
      },
      null,
      { pathname: '/join', returnPath: store },
    );
    await back.app.boot();
    await back.app.join();
    expect(back.addresses).toEqual(['/person/I27/edit']);
  });

  it("removes other accounts' drafts at sign-in and the account's own at sign-out", async () => {
    const calls: string[] = [];
    const drafts = {
      keepOnly: (account: string) => calls.push(`keepOnly ${account}`),
      forget: (account: string) => calls.push(`forget ${account}`),
    };
    const w = world(
      '/',
      {
        'GET /api/me': [ok(me())],
        'POST /api/me': [ok(me())],
        'POST /api/signout': [ok({ ok: true })],
      },
      null,
      { drafts },
    );
    await w.app.boot();
    // The same account answering again changes nothing.
    await w.app.chooseLang('en');
    expect(calls).toEqual(['keepOnly a0000000001']);
    await w.app.signOut();
    expect(calls).toEqual(['keepOnly a0000000001', 'forget a0000000001']);
    // A session that merely ended keeps them: the same person signs in again.
    const ended = world('/', { 'GET /api/me': [ok(me())] }, null, { drafts });
    calls.length = 0;
    await ended.app.boot();
    ended.app.endSession();
    expect(calls).toEqual(['keepOnly a0000000001']);
  });

  it('opens the admin window with the password, and says when it is wrong', async () => {
    const admin = me({
      account: {
        id: 'a0000000009',
        name: 'Kovács Géza',
        role: 'admin',
        lang: 'hu',
        textSize: 'normal',
      },
      stepUp: { active: false, hasPassword: true },
    });
    const w = world('/', {
      'GET /api/me': [ok(admin)],
      'POST /api/admin/stepup': [
        { status: 403, body: { error: { code: 'wrong-password', retryAfter: 1 } } },
        ok({ active: true, hasPassword: true, remaining: 1800 }),
      ],
    });
    await w.app.boot();
    expect((await w.app.openAdminWindow('rossz jelszó'))?.code).toBe('wrong-password');
    expect(w.app.me?.stepUp.active).toBe(false);
    expect(await w.app.openAdminWindow('lila tehén repül az égen')).toBeNull();
    expect(w.app.me?.stepUp.active).toBe(true);
    w.app.noteAdminWindowClosed();
    expect(w.app.me?.stepUp.active).toBe(false);
  });
});
