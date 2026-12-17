// The admin window and its password prompt, against a made-up server: an
// action that meets a closed window waits for the password and is sent
// again; "Mégse" gives it up; a wrong password says how long to wait; the
// countdown closes the window by itself; an invite link is kept in memory
// only and forgotten.
import { describe, expect, it } from 'vitest';
import type { StepUp } from '../api';
import { AdminState, Cancelled, type AdminHost } from './admin.svelte';
import { createAdminApi } from './api';
import { adminPage, adminPath, parentPage, SECTIONS } from './pages';
import { parseRoute, routePath } from '../router.svelte';

type Answer = { status: number; body: unknown; headers?: Record<string, string> };

function server(routes: Record<string, Answer[]>) {
  const sent: string[] = [];
  const api = createAdminApi(async (input, init) => {
    const route = `${init?.method ?? 'GET'} ${String(input)}`;
    sent.push(route);
    const answer = routes[route]?.shift();
    if (!answer) throw new Error(`no answer for ${route}`);
    return new Response(JSON.stringify(answer.body), {
      status: answer.status,
      headers: { 'Content-Type': 'application/json', ...answer.headers },
    });
  });
  return { api, sent };
}

function host(stepUp: StepUp) {
  const notes: StepUp[] = [];
  let ended = 0;
  const me = { account: { id: 'a0000000001' }, stepUp };
  const h: AdminHost & { notes: StepUp[]; ended: () => number } = {
    get me() {
      return me;
    },
    noteStepUp(next) {
      me.stepUp = next;
      notes.push(next);
    },
    endSession() {
      ended += 1;
    },
    notes,
    ended: () => ended,
  };
  return h;
}

const stepUpRequired = { status: 403, body: { error: { code: 'step-up-required' } } };
const open = (remaining = 1800): Answer => ({
  status: 200,
  body: { active: true, until: '2026-12-14T15:30:00Z', remaining, hasPassword: true },
});
const accounts = { status: 200, body: { accounts: [] } };
const tick = () => new Promise((done) => setTimeout(done, 0));

describe('the admin window', () => {
  it('asks for the password when an action meets a closed window, then sends it again', async () => {
    const { api, sent } = server({
      'GET /api/admin/accounts': [stepUpRequired, accounts],
      'POST /api/admin/stepup': [open()],
    });
    const h = host({ active: true, remaining: 600, hasPassword: true });
    const state = new AdminState({ api, host: h });
    const result = state.run(() => api.accounts());
    await tick();
    await tick();
    expect(state.asking).toBe(true);
    // The window is noted as closed at once.
    expect(h.me?.stepUp.active).toBe(false);
    expect(await state.enter('lila tehén repül az égen')).toBeNull();
    expect(state.asking).toBe(false);
    expect(await result).toEqual({ accounts: [] });
    expect(sent).toEqual([
      'GET /api/admin/accounts',
      'POST /api/admin/stepup',
      'GET /api/admin/accounts',
    ]);
    expect(state.open).toBe(true);
  });

  it('gives the action up when the prompt is closed', async () => {
    const { api, sent } = server({ 'POST /api/admin/accounts': [stepUpRequired] });
    const state = new AdminState({ api, host: host({ active: false, hasPassword: true }) });
    const result = state.run(() => api.createAccount({ name: 'Kovács Erzsébet' }));
    await tick();
    await tick();
    expect(state.asking).toBe(true);
    state.cancel();
    await expect(result).rejects.toBeInstanceOf(Cancelled);
    expect(state.asking).toBe(false);
    expect(sent).toEqual(['POST /api/admin/accounts']);
  });

  it('keeps asking after a wrong password, saying how long to wait', async () => {
    const { api } = server({
      'GET /api/admin/settings': [
        stepUpRequired,
        { status: 200, body: { contact: { name: '', phone: '' } } },
      ],
      'POST /api/admin/stepup': [
        {
          status: 403,
          body: { error: { code: 'wrong-password', retryAfter: 2 } },
          headers: { 'Retry-After': '2' },
        },
        { status: 429, body: { error: { code: 'too-many-attempts', retryAfter: 1 } } },
        open(),
      ],
    });
    let now = 5_000_000;
    const state = new AdminState({
      api,
      host: host({ active: false, hasPassword: true }),
      now: () => now,
    });
    const result = state.run(() => api.settings());
    await tick();
    await tick();
    expect(await state.enter('rossz')).toMatchObject({
      code: 'wrong-password',
      values: { retryAfter: 2 },
    });
    expect(state.asking).toBe(true);
    expect(state.waitLeft()).toBe(2);
    now += 2000;
    expect(state.waitLeft()).toBe(0);
    expect((await state.enter('rossz'))?.code).toBe('too-many-attempts');
    now += 1000;
    expect(await state.enter('lila tehén repül az égen')).toBeNull();
    expect(state.retryAt).toBe(0);
    expect(await result).toEqual({ contact: { name: '', phone: '' } });
  });

  it('sends no password while the wait after a wrong one runs', async () => {
    const { api, sent } = server({
      'POST /api/admin/stepup': [
        { status: 403, body: { error: { code: 'wrong-password', retryAfter: 4 } } },
        open(),
      ],
    });
    let now = 9_000_000;
    const state = new AdminState({
      api,
      host: host({ active: false, hasPassword: true }),
      now: () => now,
    });
    expect((await state.enter('rossz'))?.code).toBe('wrong-password');
    now += 1500;
    expect(state.waitLeft()).toBe(3);
    // Pressed again during the wait: the same words, nothing sent.
    expect((await state.enter('lila tehén repül az égen'))?.code).toBe('wrong-password');
    expect(sent).toEqual(['POST /api/admin/stepup']);
    now += 2500;
    expect(await state.enter('lila tehén repül az égen')).toBeNull();
    expect(sent).toEqual(['POST /api/admin/stepup', 'POST /api/admin/stepup']);
  });

  it('lets other refusals through, and a 401 ends the session', async () => {
    const { api } = server({
      'POST /api/admin/accounts/a0000000002/role': [
        { status: 409, body: { error: { code: 'last-admin' } } },
      ],
      'GET /api/admin/accounts': [{ status: 401, body: { error: { code: 'not-signed-in' } } }],
    });
    const h = host({ active: true, remaining: 600, hasPassword: true });
    const state = new AdminState({ api, host: h });
    await expect(state.run(() => api.setRole('a0000000002', 'viewer'))).rejects.toMatchObject({
      code: 'last-admin',
    });
    expect(state.asking).toBe(false);
    await expect(state.run(() => api.accounts())).rejects.toMatchObject({ status: 401 });
    expect(h.ended()).toBe(1);
  });

  it('counts down by its own clock and closes the window when the time is up', () => {
    let now = 1_000_000;
    const { api } = server({});
    const h = host({ active: true, remaining: 1500, hasPassword: true });
    const state = new AdminState({ api, host: h, now: () => now });
    expect(state.open).toBe(true);
    expect(state.remaining).toBe(1500);
    now += 1000 * 60 * 10;
    state.tick();
    expect(state.remaining).toBe(900);
    now += 1000 * 900;
    state.tick();
    expect(state.open).toBe(false);
    expect(h.me?.stepUp.active).toBe(false);
  });

  it('locks: the window closes on this device', async () => {
    const { api, sent } = server({
      'POST /api/admin/stepup/end': [{ status: 200, body: { active: false, hasPassword: true } }],
    });
    const h = host({ active: true, remaining: 1500, hasPassword: true });
    const state = new AdminState({ api, host: h });
    expect(await state.lock()).toBeNull();
    expect(state.open).toBe(false);
    expect(sent).toEqual(['POST /api/admin/stepup/end']);
  });

  it('keeps an invite link in memory only, and forgets it', () => {
    const { api } = server({});
    const state = new AdminState({
      api,
      host: host({ active: true, remaining: 60, hasPassword: true }),
    });
    state.showInvite(
      { id: 'a0000000002', name: 'Kovács Erzsébet', lang: 'hu', role: 'editor' },
      { link: 'https://csaladfa.example.org/join#secret', expires: '2027-01-12T09:00:00Z' },
    );
    expect(state.invite?.link).toBe('https://csaladfa.example.org/join#secret');
    expect(state.invite?.role).toBe('editor');
    state.dispose();
    expect(state.invite).toBeNull();
    state.showInvite({ id: 'a0000000002', name: 'x', lang: 'en', role: 'viewer' }, undefined);
    expect(state.invite).toBeNull();
  });

  it('hands words over to the next page once', () => {
    const state = new AdminState({
      api: server({}).api,
      host: host({ active: false, hasPassword: true }),
    });
    state.say(['Mentve.']);
    expect(state.take()).toEqual(['Mentve.']);
    expect(state.take()).toEqual([]);
  });
});

describe('admin addresses', () => {
  it('reads every page of the admin area from its address and writes it back', () => {
    const pages = [
      ['/admin', { kind: 'home' }],
      ['/admin/password', { kind: 'password' }],
      ['/admin/accounts', { kind: 'accounts' }],
      ['/admin/accounts/new', { kind: 'accountNew' }],
      ['/admin/accounts/a829fb78160', { kind: 'account', id: 'a829fb78160' }],
      ['/admin/accounts/a829fb78160/edit', { kind: 'accountEdit', id: 'a829fb78160' }],
      ['/admin/accounts/a829fb78160/role', { kind: 'accountRole', id: 'a829fb78160' }],
      ['/admin/accounts/a829fb78160/invite', { kind: 'accountInvite', id: 'a829fb78160' }],
      ['/admin/notices', { kind: 'notices' }],
      ['/admin/settings', { kind: 'settings' }],
      ['/admin/import', { kind: 'import' }],
      ['/admin/history', { kind: 'history' }],
      ['/admin/history/revert', { kind: 'revert' }],
      ['/admin/history/snapshots', { kind: 'snapshots' }],
      ['/admin/history/audit', { kind: 'audit' }],
      ['/admin/trash', { kind: 'trash' }],
      ['/admin/storage', { kind: 'storage' }],
      ['/admin/backup', { kind: 'backup' }],
      ['/admin/repair', { kind: 'repair' }],
    ] as const;
    for (const [path, page] of pages) {
      const route = parseRoute(path);
      expect(route.name).toBe('admin');
      if (route.name !== 'admin') continue;
      expect(adminPage(route.path), path).toEqual(page);
      expect(routePath({ name: 'admin', path: adminPath(adminPage(route.path)) })).toBe(path);
    }
  });

  it('turns anything else under /admin into "not found", never into another page', () => {
    for (const path of [
      '/admin/nothing',
      '/admin/accounts/Kovács',
      '/admin/accounts/a829fb78160/delete',
      '/admin/accounts/new/x',
      '/admin/notices/3',
      '/admin/history/x',
      '/admin/history/revert/a829fb78160',
      '/admin/trash/9f2c',
    ]) {
      const route = parseRoute(path);
      expect(route.name === 'admin' ? adminPage(route.path) : { kind: 'missing' }, path).toEqual({
        kind: 'missing',
      });
    }
  });

  it('leads each page up to the one above it', () => {
    expect(parentPage({ kind: 'home' })).toBeNull();
    expect(parentPage({ kind: 'accountNew' })).toEqual({ kind: 'accounts' });
    expect(parentPage({ kind: 'accountRole', id: 'a1234567890' })).toEqual({
      kind: 'account',
      id: 'a1234567890',
    });
    expect(parentPage({ kind: 'notices' })).toEqual({ kind: 'home' });
    expect(parentPage({ kind: 'revert' })).toEqual({ kind: 'history' });
    expect(parentPage({ kind: 'snapshots' })).toEqual({ kind: 'history' });
    expect(parentPage({ kind: 'audit' })).toEqual({ kind: 'history' });
    expect(parentPage({ kind: 'repair' })).toEqual({ kind: 'home' });
  });

  it('lists the sections of the home, every one with its page', () => {
    expect(SECTIONS.map((section) => [section.key, section.page !== null])).toEqual([
      ['accounts', true],
      ['notices', true],
      ['settings', true],
      ['password', true],
      ['import', true],
      ['history', true],
      ['trash', true],
      ['storage', true],
      ['backup', true],
    ]);
  });
});
