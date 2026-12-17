// The harness itself: that the browser tests really run against the server
// binary the way production does. HTTPS on the real host names, the proxy
// secret, the stand-in's part of nginx's work, the helpers every other
// spec builds on.
import { readdirSync } from 'node:fs';
import { join } from 'node:path';
import { EXPECTED_CSP } from './support/fixtures';
import type { Me } from '../src/lib/api';
import { expect, test } from './support/app';
import type { ApiErrorBody } from './support/client';
import { ENGLISH_HOST, ORIGIN } from './support/settings';
import { hu } from './support/texts';

test.describe('the site under test', () => {
  test('is the real server behind a stand-in for nginx', async ({ site }) => {
    const device = site.client();

    // The page, with the site's security headers; HSTS comes from the proxy.
    const page = await device.get<string>('/');
    expect(page.status).toBe(200);
    expect(page.body).toContain('<div id="app">');
    expect(page.headers['content-security-policy']).toBe(EXPECTED_CSP);
    expect(page.headers['strict-transport-security']).toBe('max-age=31536000');
    expect(page.headers['x-content-type-options']).toBe('nosniff');
    expect(page.headers['referrer-policy']).toBe('no-referrer');
    expect(page.headers['x-robots-tag']).toBe('noindex, nofollow');

    // The anonymous surface, and its edge.
    expect((await device.get<string>('/healthz')).body.trim()).toBe('ok');
    const anonymous = await device.get<{ initialised: boolean }>('/api/public');
    expect(anonymous.body).toEqual({ initialised: false, lang: 'hu', langs: ['hu', 'en'] });
    const me = await device.get<ApiErrorBody>('/api/me');
    expect(me.status).toBe(401);
    expect(me.body).toEqual({ error: { code: 'not-signed-in' } });
    expect(me.headers['cache-control']).toBe('no-store');

    // A POST needs the application's own header, as from the page.
    const bare = await device.send<ApiErrorBody>('POST', '/api/join', '{"token":"x"}', {
      'Content-Type': 'application/json',
    });
    expect(bare.status).toBe(403);
    expect(bare.body.error.code).toBe('request-header-missing');

    // Only the proxy may talk to the server: straight to its port is a 403,
    // with or without a made-up secret.
    const madeUp: Record<string, string>[] = [{}, { 'X-FT-Proxy-Secret': 'ab'.repeat(32) }];
    for (const headers of madeUp) {
      const direct = await fetch(`http://127.0.0.1:${site.appPort}/api/public`, { headers });
      expect(direct.status).toBe(403);
    }
    // And what a client sends as the secret is not what reaches the server.
    const forged = await device.get('/api/public', { 'X-FT-Proxy-Secret': 'ab'.repeat(32) });
    expect(forged.status).toBe(200);

    // The second host name forwards to the first, in English.
    const english = site.client({ host: ENGLISH_HOST });
    const forward = await english.get('/join?x=1');
    expect(forward.status).toBe(302);
    expect(forward.headers.location).toBe(`${ORIGIN}/join?x=1&lang=en`);
    expect((await english.get('/')).headers.location).toBe(`${ORIGIN}/?lang=en`);
    expect((await english.get('/?lang=hu')).headers.location).toBe(`${ORIGIN}/?lang=hu`);
  });

  test('gives out the first admin link through the real command, built from the public address', async ({
    site,
  }) => {
    const list = await site.cli('admin', 'list');
    expect(list.code).toBe(0);

    const invite = await site.adminInvite('--name', 'Kovács Géza', '--lang', 'hu');
    expect(invite.link).toBe(`${ORIGIN}/join#${invite.token}`);
    expect(invite.token).toMatch(/^[A-Za-z0-9_-]{43}$/);

    const { client, answer } = await site.redeem(invite);
    expect(answer.outcome).toBe('ok');
    if (answer.outcome !== 'ok') return;
    expect(answer.me.account).toMatchObject({ name: 'Kovács Géza', role: 'admin', lang: 'hu' });
    // The device that opened the administrator's invitation may set the password.
    expect(answer.me.stepUp).toEqual({ active: false, hasPassword: false, canSetPassword: true });
    expect(answer.me.tree.state).toBe('empty');
    expect(client.session).not.toBe('');

    // A second call is a fresh link for the same administrator; the first stops working.
    const again = await site.adminInvite();
    expect(again.token).not.toBe(invite.token);
    expect((await site.redeem(invite)).answer.outcome).toBe('expired');
    const second = await site.redeem(again);
    expect(second.answer.outcome).toBe('ok');
  });

  test('answers like nginx where nginx answers itself: not JSON', async ({ site }) => {
    const device = site.client();
    const post = { 'Content-Type': 'application/json', 'X-FT-Request': '1' };
    const large = JSON.stringify({ token: 'x'.repeat(1024 * 1024) });

    // A body over 1 MB never reaches the application, whether its length
    // was announced or not: nginx's own HTML page, and the connection closes.
    for (const headers of [post, { ...post, 'Transfer-Encoding': 'chunked' }]) {
      const refused = await device.send<string>('POST', '/api/join', large, headers);
      expect(refused.status).toBe(413);
      expect(String(refused.headers['content-type'])).toContain('text/html');
      expect(refused.body).toContain('413 Request Entity Too Large');
      expect(refused.headers.connection).toBe('close');
    }
    // Under the proxy's limit the application answers, in JSON, with its
    // own limit of 256 kB, again whatever the framing.
    const medium = JSON.stringify({ token: 'x'.repeat(512 * 1024) });
    for (const headers of [post, { ...post, 'Transfer-Encoding': 'chunked' }]) {
      const refused = await device.send<ApiErrorBody>('POST', '/api/join', medium, headers);
      expect(refused.status).toBe(413);
      expect(refused.body).toEqual({ error: { code: 'body-too-large' } });
    }
    // And a small body sent in chunks is an ordinary request.
    const chunked = await device.send<{ outcome: string }>(
      'POST',
      '/api/join',
      JSON.stringify({ token: 'A'.repeat(43) }),
      { ...post, 'Transfer-Encoding': 'chunked' },
    );
    expect(chunked.status).toBe(200);
    expect(chunked.body).toEqual({ outcome: 'unknown' });

    // nginx's rate limit on the join route, when a test asks for it: the
    // first requests pass, the next gets an HTML 429 the API never wrote.
    await site.reset({ joinLimit: 2 });
    const visitor = site.client();
    for (let i = 0; i < 2; i += 1) {
      const passed = await visitor.post<{ outcome: string }>('/api/join', {
        token: 'A'.repeat(43),
      });
      expect(passed.body).toEqual({ outcome: 'unknown' });
    }
    const limited = await visitor.post<string>('/api/join', { token: 'A'.repeat(43) });
    expect(limited.status).toBe(429);
    expect(String(limited.headers['content-type'])).toContain('text/html');
    expect(limited.body).toContain('429 Too Many Requests');
    // Other routes are not counted.
    expect((await visitor.get('/api/public')).status).toBe(200);
  });

  test('starts every test on an empty data folder, and stops and starts on request', async ({
    site,
  }) => {
    const admin = await site.bootstrapAdmin();
    expect((await admin.client.get('/api/me')).status).toBe(200);
    const before = site.dataDir;

    await site.stop();
    const down = await site.client().get('/');
    expect(down.status).toBe(502);

    await site.reset();
    expect(site.dataDir).not.toBe(before);
    expect(
      (await site.client().get<{ initialised: boolean }>('/api/public')).body.initialised,
    ).toBe(false);
    // The old session means nothing to the new site.
    expect((await admin.client.get('/api/me')).status).toBe(401);
  });

  test('signs a browser in as an administrator, an editor or a viewer', async ({
    page,
    context,
    site,
  }) => {
    const admin = await site.bootstrapAdmin();
    await admin.client.ok('POST', '/api/tree/start', {
      facts: { given: 'Géza', surname: 'Kovács' },
    });
    const editor = await site.member(admin, { name: 'Nagy Réka', role: 'editor' });
    const viewer = await site.member(admin, { name: 'Kiss Tamás', role: 'viewer' });
    expect(editor.me.account.role).toBe('editor');
    expect(viewer.me.account.role).toBe('viewer');

    for (const [member, name] of [
      [viewer, 'Kiss Tamás'],
      [editor, 'Nagy Réka'],
      [admin, 'Kovács Géza'],
    ] as const) {
      await site.signIn(context, member);
      await page.goto('/about');
      await expect(page.getByText(hu('about.signedInAs', { name }))).toBeVisible();
    }
    // The browser is the same device as the helper's client: one session.
    const seen = await page.evaluate(async () => {
      const response = await fetch('/api/me');
      return (await response.json()) as { device: { id: string } };
    });
    expect(seen.device.id).toBe(admin.me.device.id);
  });
});

test.describe('the watch that every test is under', () => {
  test('notices a breach of the content security policy, a console error and a failed request', async ({
    page,
    problems,
  }) => {
    await page.goto('/');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(hu('welcome.title'));
    expect(problems.csp).toEqual([]);
    expect(problems.errors.filter((entry) => !/\/api\/me\]?$/.test(entry))).toEqual([]);

    // What a careless change would do: a style written into the page, an
    // error left in the console, a request for something that is not there.
    await page.evaluate(async () => {
      const style = document.createElement('style');
      style.textContent = 'body { color: red }';
      document.head.append(style);
      console.error('something went wrong');
      await fetch('/api/nothing-here');
    });
    await expect.poll(() => problems.csp.length).toBe(1);
    expect(problems.csp[0]?.directive).toBe('style-src-elem');
    expect(problems.errors.some((entry) => entry.startsWith('something went wrong'))).toBe(true);
    expect(problems.failedRequests).toContain(`404 GET ${ORIGIN}/api/nothing-here`);
    // The style did not apply.
    expect(await page.evaluate(() => getComputedStyle(document.body).color)).not.toBe(
      'rgb(255, 0, 0)',
    );

    // Any of the three would fail the test at its end; this test expected them.
    problems.csp.length = 0;
    problems.allow(/something went wrong/);
    problems.allow(/Content Security Policy/);
    problems.allow(/\/api\/nothing-here\]?$/);
  });
});

test.describe('a site with a sample tree', () => {
  test.use({ tree: 'small' });

  test('serves the small sample tree, with its photos in place', async ({ site }) => {
    const admin = await site.bootstrapAdmin();
    const me = await admin.client.ok<Me>('GET', '/api/me');
    expect(me.tree.state).toBe('ready');
    const tree = await admin.client.ok<{ persons: { id: string; photo: string | null }[] }>(
      'GET',
      '/api/tree',
    );
    expect(tree.persons).toHaveLength(41);
    expect(tree.persons[0]?.id).toBe('I1');
    // The portraits of the sample tree are where the server keeps photos.
    const photos = tree.persons.filter((person) => person.photo !== null);
    expect(photos).toHaveLength(12);
    const stored = readdirSync(join(site.dataDir, 'media'));
    for (const person of photos) expect(stored).toContain(`${person.photo}.jpg`);
  });
});

test.describe('a site with the big sample tree', () => {
  test.use({ tree: 'big' });

  test('serves 2,000 people', async ({ site }) => {
    const admin = await site.bootstrapAdmin();
    const tree = await admin.client.ok<{ persons: unknown[] }>('GET', '/api/tree');
    expect(tree.persons).toHaveLength(2000);
    expect((await admin.client.ok<Me>('GET', '/api/me')).tree.state).toBe('ready');
  });
});
