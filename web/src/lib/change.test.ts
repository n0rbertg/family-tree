import { describe, expect, it, vi } from 'vitest';
import { ApiError, NetworkError, type Change } from './api';
import { Changes, type Attempt } from './change.svelte';
import { Drafts, keptChanges, type DraftStorage } from './drafts';
import {
  addFailureText,
  changeFailureText,
  relationFailureText,
  undoFailureText,
} from './messages';

const change = (over: Partial<Change> = {}): Change => ({
  rev: 5,
  seq: 7,
  person: 'I5',
  changed: { persons: [], families: [], deletedPersons: [], deletedFamilies: [] },
  ...over,
});

function setup(undo: (seq: number) => Promise<Change> = async () => change({ undone: 7, seq: 8 })) {
  const applied: Change[] = [];
  const refreshes = { count: 0 };
  const env = {
    store: {
      apply: (answer: Change) => void applied.push(answer),
      refresh: vi.fn(async () => {
        refreshes.count += 1;
      }),
    },
    onSignedOut: vi.fn(),
    onReadOnly: vi.fn(),
    undo: vi.fn(undo),
  };
  return { changes: new Changes(env), env, applied, refreshes };
}

const refusal = (status: number, code: string, fields: Record<string, unknown> = {}) =>
  new ApiError(status, code, fields);

describe('the change layer', () => {
  it('patches the copy of the tree with the answer and keeps it for the "Mentve" bar', async () => {
    const { changes, applied } = setup();
    const outcome = await changes.run(async () => change(), 'saved', 'Kovács István');
    expect(outcome).toEqual({ ok: true, change: change() });
    expect(applied).toEqual([change()]);
    expect(changes.saved).toEqual({ seq: 7, kind: 'saved', name: 'Kovács István', undone: false });
    expect(changes.busy).toBe(false);
  });

  it('remembers whom to return to when a relative just added is taken back', async () => {
    const { changes } = setup();
    await changes.run(async () => change(), 'added', 'Vadas Ábel', 'I2');
    expect(changes.saved).toMatchObject({ kind: 'added', name: 'Vadas Ábel', returnTo: 'I2' });
    await changes.undo(7);
    expect(changes.saved).toMatchObject({ undone: true, returnTo: 'I2' });
  });

  it('keeps the bar of the last save when a change saved nothing (seq 0)', async () => {
    const { changes } = setup();
    await changes.run(async () => change());
    await changes.run(async () => change({ seq: 0 }));
    expect(changes.saved?.seq).toBe(7);
  });

  it('sends nothing for a second press while a change is under way', async () => {
    const { changes } = setup();
    let finish: (answer: Change) => void = () => {};
    const send = vi.fn(
      () =>
        new Promise<Change>((resolve) => {
          finish = resolve;
        }),
    );
    const first = changes.run(send);
    expect(changes.busy).toBe(true);
    expect(await changes.run(send)).toBeNull();
    expect(await changes.undo(7)).toBeNull();
    finish(change());
    expect((await first)?.ok).toBe(true);
    expect(send).toHaveBeenCalledTimes(1);
  });

  it('fetches the tree before it reports a stale revision', async () => {
    const { changes, refreshes } = setup();
    const outcome = await changes.run(async () => {
      throw refusal(409, 'stale-revision', { rev: 9 });
    });
    expect(outcome).toEqual({ ok: false, failure: { code: 'stale-revision', values: { rev: 9 } } });
    expect(refreshes.count).toBe(1);
    expect(changes.saved).toBeNull();
  });

  it('ends the session on 401', async () => {
    const { changes, env } = setup();
    const outcome = await changes.run(async () => {
      throw refusal(401, 'not-signed-in');
    });
    expect(outcome?.ok).toBe(false);
    expect(env.onSignedOut).toHaveBeenCalledOnce();
  });

  it('marks the tree read-only on 503 needs-admin', async () => {
    const { changes, env } = setup();
    await changes.run(async () => {
      throw refusal(503, 'needs-admin');
    });
    expect(env.onReadOnly).toHaveBeenCalledOnce();
  });

  it('carries the field the server refused, and the wait of a rate limit', async () => {
    const { changes } = setup();
    const invalid = await changes.run(async () => {
      throw refusal(400, 'invalid-input', { field: 'death' });
    });
    expect(invalid).toEqual({
      ok: false,
      failure: { code: 'invalid-input', values: {}, field: 'death' },
    });
    const limited = await changes.run(async () => {
      throw refusal(429, 'rate-limited', { retryAfter: 2 });
    });
    expect(limited).toEqual({
      ok: false,
      failure: { code: 'rate-limited', values: { retryAfter: 2 } },
    });
  });

  it('reports a network failure and the proxy\'s 502 as "nothing was lost"', async () => {
    const { changes } = setup();
    const offline = await changes.run(async () => {
      throw new NetworkError();
    });
    const restarting = await changes.run(async () => {
      throw refusal(502, 'unavailable');
    });
    for (const outcome of [offline, restarting]) {
      if (outcome === null || outcome.ok) throw new Error('expected a failure');
      // No answer is not "not saved": the words do not claim either.
      expect(changeFailureText('hu', outcome.failure)).toBe(
        'Nem jött válasz, ezért nem tudjuk biztosan, hogy elmentődött-e. Semmi sem veszett el. Próbálja újra: ha már elmentődött, nem kerül be kétszer.',
      );
    }
  });

  it('takes a change back and marks the bar as undone', async () => {
    const { changes, applied, env } = setup();
    await changes.run(async () => change());
    const outcome = await changes.undo(7);
    expect(outcome?.ok).toBe(true);
    expect(env.undo).toHaveBeenCalledWith(7);
    expect(applied).toHaveLength(2);
    expect(changes.saved?.undone).toBe(true);
  });

  it('says "nothing to undo any more" for not-yours and nothing-to-undo alike, on the bar that stays', async () => {
    for (const code of ['not-yours', 'nothing-to-undo']) {
      const { changes, refreshes } = setup(async () => {
        throw refusal(code === 'not-yours' ? 403 : 409, code);
      });
      await changes.run(async () => change());
      const outcome = await changes.undo(7);
      if (outcome === null || outcome.ok) throw new Error('expected a failure');
      expect(outcome.failure.code).toBe('nothing-to-undo');
      expect(undoFailureText('hu', outcome.failure)).toMatch(/^Ezt már nem lehet visszavonni/);
      // The bar stays, says why, and offers the button no more; the page
      // fetches the tree to show what came between.
      expect(changes.saved?.seq).toBe(7);
      expect(changes.saved?.failure?.code).toBe('nothing-to-undo');
      expect(changes.saved?.final).toBe(true);
      expect(changes.saved?.undone).toBe(false);
      expect(refreshes.count).toBe(1);
    }
  });

  it('keeps the button of the bar after an undo that got no answer', async () => {
    const { changes, refreshes } = setup(async () => {
      throw new NetworkError();
    });
    await changes.run(async () => change());
    await changes.undo(7);
    expect(changes.saved?.failure?.code).toBe('network');
    expect(changes.saved?.final).toBeFalsy();
    expect(refreshes.count).toBe(0);
  });

  it('says what an undo on the "Utolsó módosítás" line did, also without a bar', async () => {
    const { changes } = setup(async () => change({ undone: 3, seq: 9 }));
    const before = changes.undos;
    await changes.undo(3);
    expect(changes.saved).toMatchObject({ seq: 3, undone: true, line: true });
    expect(changes.undos).toBe(before + 1);

    const refused = setup(async () => {
      throw refusal(409, 'nothing-to-undo');
    });
    await refused.changes.undo(3);
    expect(refused.changes.saved).toMatchObject({
      seq: 3,
      line: true,
      final: true,
      failure: { code: 'nothing-to-undo' },
    });
  });

  it('sends a change whose answer was lost again exactly as it was, and a new one afresh', async () => {
    const { changes } = setup();
    const BODY = { new: { given: 'Ábel' } };
    const sent: { rev: number; request: string }[] = [];
    let fail: Error | null = new NetworkError();
    const send = async (at: { rev: number; request: string }) => {
      sent.push(at);
      if (fail) throw fail;
      return change();
    };
    const first = await changes.change('add:I5:child', 4, BODY, send, 'added', 'Vadas Ábel');
    expect(first?.ok).toBe(false);
    expect(changes.isOpen('add:I5:child')).toBe(true);
    // The tree moved meanwhile (a refresh): the same revision and id all the same.
    fail = refusal(502, 'unavailable');
    await changes.change('add:I5:child', 6, BODY, send, 'added', 'Vadas Ábel');
    fail = null;
    const third = await changes.change('add:I5:child', 6, BODY, send, 'added', 'Vadas Ábel');
    expect(third?.ok).toBe(true);
    expect(sent.map((at) => at.rev)).toEqual([4, 4, 4]);
    expect(new Set(sent.map((at) => at.request)).size).toBe(1);
    expect(sent[0]?.request).toMatch(/^[0-9a-f]{32}$/);
    expect(changes.isOpen('add:I5:child')).toBe(false);
    // Answered: the next change is a new request at the revision given.
    await changes.change('add:I5:child', 7, BODY, send);
    expect(sent[3]?.rev).toBe(7);
    expect(sent[3]?.request).not.toBe(sent[0]?.request);
    // A definite refusal closes it too.
    fail = refusal(409, 'stale-revision', { rev: 9 });
    await changes.change('edit:I5', 7, BODY, send);
    expect(changes.isOpen('edit:I5')).toBe(false);
  });

  it('never sends other contents under the id of a change whose answer was lost', async () => {
    const { changes } = setup();
    const sent: { rev: number; request: string; body: string }[] = [];
    let fail: Error | null = new NetworkError();
    const sender = (body: string) => async (at: { rev: number; request: string }) => {
      sent.push({ ...at, body });
      if (fail) throw fail;
      return change({ seq: 9 });
    };
    await changes.change('edit:I6', 4, { birthPlace: 'Szeged' }, sender('Szeged'), 'saved', 'A');
    expect(changes.isOpen('edit:I6')).toBe(true);
    // The first sending did arrive. Other contents come all the same: the
    // first is settled as it was sent, and the newer is not sent under its id.
    fail = null;
    const outcome = await changes.change(
      'edit:I6',
      5,
      { birthPlace: 'Pécs' },
      sender('Pécs'),
      'saved',
      'B',
    );
    expect(outcome).toEqual({ ok: false, failure: { code: 'sent-before', values: {} } });
    expect(sent.map((at) => at.body)).toEqual(['Szeged', 'Szeged']);
    expect(sent[1]?.request).toBe(sent[0]?.request);
    expect(changes.isOpen('edit:I6')).toBe(false);
    // The bar shows the change that was made.
    expect(changes.saved).toMatchObject({ seq: 9, name: 'A' });
    expect(changeFailureText('hu', { code: 'sent-before', values: {} })).toMatch(/nincs elmentve/);
  });

  it('sends the newer contents afresh when the open change is refused, and keeps it open on no answer', async () => {
    const { changes } = setup();
    const sent: { rev: number; request: string; body: string }[] = [];
    const fails: (Error | null)[] = [new NetworkError(), new NetworkError()];
    const sender = (body: string) => async (at: { rev: number; request: string }) => {
      sent.push({ ...at, body });
      const fail = fails.shift();
      if (fail) throw fail;
      return change();
    };
    await changes.change('marriage:F1', 4, { married: true }, sender('yes'));
    // No answer again while it is settled: nothing newer is sent, it stays open.
    const again = await changes.change('marriage:F1', 5, { married: false }, sender('no'));
    expect(again).toMatchObject({ ok: false, failure: { code: 'network' } });
    expect(sent.map((at) => at.body)).toEqual(['yes', 'yes']);
    expect(changes.isOpen('marriage:F1')).toBe(true);
    // Refused (it never arrived, and the tree moved on): the newer contents
    // go as a new request at the revision given now.
    fails.push(refusal(409, 'stale-revision', { rev: 6 }));
    const third = await changes.change('marriage:F1', 6, { married: false }, sender('no'));
    expect(third?.ok).toBe(true);
    expect(sent.map((at) => at.body)).toEqual(['yes', 'yes', 'yes', 'no']);
    expect(sent[3]?.rev).toBe(6);
    expect(sent[3]?.request).not.toBe(sent[0]?.request);
  });

  it('is open only after a sending without an answer, not while one is on its way', async () => {
    const { changes } = setup();
    let during: boolean | null = null;
    await changes.change('edit:I6', 4, { note: 'a' }, async () => {
      during = changes.isOpen('edit:I6');
      return change();
    });
    expect(during).toBe(false);
    await changes.change('edit:I6', 5, { note: 'b' }, async () => {
      throw new NetworkError();
    });
    await changes.change('edit:I6', 5, { note: 'b' }, async () => {
      during = changes.isOpen('edit:I6');
      return change();
    });
    // Sent again: still open while on its way (the form keeps its fields), closed by the answer.
    expect(during).toBe(true);
    expect(changes.isOpen('edit:I6')).toBe(false);
  });

  it('forgets an open change on purpose and fetches the tree to show whether it was made', async () => {
    const { changes, refreshes } = setup();
    await changes.change('add:I5:child', 4, {}, async () => {
      throw new NetworkError();
    });
    expect(changes.isOpen('add:I5:child')).toBe(true);
    changes.forget('add:I5:child');
    expect(changes.isOpen('add:I5:child')).toBe(false);
    expect(refreshes.count).toBe(1);
    changes.forget('add:I5:child');
    expect(refreshes.count).toBe(1);
  });

  it('has its own words for every refusal of an undo', async () => {
    for (const [code, words] of [
      ['undo-conflict', /valaki más is módosította/],
      ['cycle', /régi kapcsolatok/],
      ['photo-gone', /fénykép/],
    ] as const) {
      const { changes } = setup(async () => {
        throw refusal(409, code);
      });
      const outcome = await changes.undo(3);
      if (outcome === null || outcome.ok) throw new Error('expected a failure');
      expect(undoFailureText('hu', outcome.failure)).toMatch(words);
    }
  });

  it('forgets the bar when the account signs out', async () => {
    const { changes } = setup();
    await changes.run(async () => change());
    changes.reset();
    expect(changes.saved).toBeNull();
  });
});

// --- kept beyond the page ------------------------------------------------------------------

/** localStorage of a browser, in memory, shared by the "pages" of a test. */
function browserStorage(): DraftStorage & { map: Map<string, string> } {
  const map = new Map<string, string>();
  return {
    map,
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => void map.set(key, value),
    removeItem: (key) => void map.delete(key),
    key: (i) => [...map.keys()][i] ?? null,
    get length() {
      return map.size;
    },
  };
}

/** One page of the browser: its own Changes, the browser's storage, whoever is signed in. */
function page(storage: DraftStorage, who: { account: string | null }, tab = 't1') {
  const drafts = new Drafts(storage, () => 1000, tab);
  const refreshes = { count: 0 };
  const changes = new Changes({
    store: {
      apply: () => {},
      refresh: async () => {
        refreshes.count += 1;
      },
    },
    onSignedOut: vi.fn(),
    onReadOnly: vi.fn(),
    undo: vi.fn(async () => change()),
    kept: () => (who.account === null ? null : keptChanges(drafts, who.account)),
  });
  return { changes, drafts, refreshes };
}

const KEY = 'add:I28:child';
const ADD = { relation: 'child', new: { given: 'Bendegúz', surname: 'Kovács' } };
type Sent = Attempt & { body: unknown };

/** A server that remembers request ids, and whether the answers reach the page. */
function server() {
  const made = new Map<string, number>();
  const sent: Sent[] = [];
  let seq = 10;
  const state = { lose: false, refuse: null as Error | null };
  const send = async (at: Attempt, body: unknown): Promise<Change> => {
    sent.push({ ...at, body });
    if (state.refuse) throw state.refuse;
    let done = made.get(at.request);
    if (done === undefined) {
      seq += 1;
      done = seq;
      made.set(at.request, done);
    }
    if (state.lose) throw new NetworkError();
    return change({ seq: done });
  };
  return { made, sent, state, send };
}

describe('a change kept in this browser', () => {
  it('is written before it is sent and gone once it has its answer', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const { changes } = page(storage, who);
    const srv = server();
    changes.resume(KEY, srv.send);
    let during: string[] = [];
    await changes.change(KEY, 4, ADD, async (at) => {
      during = [...storage.map.keys()];
      return srv.send(at, ADD);
    });
    expect(during).toEqual(['ft.draft.a1.t1.sent-add-child.I28']);
    expect(storage.map.size).toBe(0);
    // Without `resume` a change lives in the page only.
    srv.state.lose = true;
    await changes.change('remove:F3:I7', 4, null, (at) => srv.send(at, null));
    expect(changes.isOpen('remove:F3:I7')).toBe(true);
    expect(storage.map.size).toBe(0);
  });

  it('comes back after a reload, locked, and is sent again as it was: made once', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const srv = server();
    const first = page(storage, who);
    first.changes.resume(KEY, srv.send);
    srv.state.lose = true;
    const lost = await first.changes.change(
      KEY,
      4,
      ADD,
      (at) => srv.send(at, ADD),
      'added',
      'Kovács Bendegúz',
      'I28',
    );
    expect(lost).toMatchObject({ ok: false, failure: { code: 'network' } });
    expect(srv.made.size).toBe(1);

    // The page is loaded again: a new Changes, the same browser.
    const second = page(storage, who);
    expect(second.changes.isOpen(KEY)).toBe(false);
    const back = second.changes.resume(KEY, srv.send);
    expect(back).toEqual({ body: ADD });
    expect(second.changes.isOpen(KEY)).toBe(true);
    srv.state.lose = false;
    // "Próbálja újra": the same body, revision and id, though the tree is at 9 by now.
    const again = await second.changes.change(KEY, 9, ADD, (at) => srv.send(at, ADD), 'added');
    expect(again?.ok).toBe(true);
    expect(srv.sent.map((at) => at.rev)).toEqual([4, 4]);
    expect(srv.sent[1]?.request).toBe(srv.sent[0]?.request);
    expect(srv.made.size).toBe(1);
    expect(second.changes.isOpen(KEY)).toBe(false);
    expect(storage.map.size).toBe(0);
    // The bar names what the first press made.
    expect(second.changes.saved).toMatchObject({ seq: 11, kind: 'added' });
  });

  it('is also there for a page loaded while the first was still on its way', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const first = page(storage, who);
    first.changes.resume(KEY, async () => change());
    // The page goes before any answer comes.
    void first.changes.change(KEY, 4, ADD, () => new Promise<Change>(() => {}));
    const second = page(storage, who);
    expect(second.changes.resume(KEY, async () => change())).toEqual({ body: ADD });
  });

  it('is kept when the session ends (reset) and its retry is answered 401, for the same account only', async () => {
    const storage = browserStorage();
    const who: { account: string | null } = { account: 'a1' };
    const srv = server();
    const { changes } = page(storage, who);
    changes.resume(KEY, srv.send);
    srv.state.lose = true;
    await changes.change(KEY, 4, ADD, (at) => srv.send(at, ADD));
    // "Próbálja újra" meets an ended session: the app signs out and resets.
    srv.state.lose = false;
    srv.state.refuse = refusal(401, 'not-signed-in');
    const signedOut = await changes.change(KEY, 4, ADD, (at) => srv.send(at, ADD));
    expect(signedOut).toMatchObject({ ok: false, failure: { code: 'not-signed-in' } });
    who.account = null;
    changes.reset();
    expect(changes.isOpen(KEY)).toBe(false);
    expect(storage.map.size).toBe(1);

    // Signed in again (a new link, the same account), in a new tab.
    who.account = 'a1';
    srv.state.refuse = null;
    const after = page(storage, who, 't2');
    expect(after.changes.resume(KEY, srv.send)).toEqual({ body: ADD });
    expect((await after.changes.change(KEY, 7, ADD, (at) => srv.send(at, ADD)))?.ok).toBe(true);
    expect(srv.made.size).toBe(1);
    expect(new Set(srv.sent.map((at) => at.request)).size).toBe(1);
    expect(storage.map.size).toBe(0);

    // Another account on this browser never sees it.
    const other = page(storage, { account: 'a1' });
    srv.state.lose = true;
    other.changes.resume(KEY, srv.send);
    await other.changes.change(KEY, 8, ADD, (at) => srv.send(at, ADD));
    expect(page(storage, { account: 'a2' }).changes.resume(KEY, srv.send)).toBeNull();
    other.drafts.keepOnly('a2');
    expect(page(storage, { account: 'a1' }).changes.resume(KEY, srv.send)).toBeNull();
  });

  it('is not kept when its first sending is refused before the server looked at it', async () => {
    const storage = browserStorage();
    const { changes } = page(storage, { account: 'a1' });
    changes.resume(KEY, async () => change());
    await changes.change(KEY, 4, ADD, async () => {
      throw refusal(401, 'not-signed-in');
    });
    expect(changes.isOpen(KEY)).toBe(false);
    expect(storage.map.size).toBe(0);
  });

  it('goes when it is dropped on purpose, and after a refusal that settles it', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const srv = server();
    const { changes, refreshes } = page(storage, who);
    changes.resume(KEY, srv.send);
    srv.state.lose = true;
    await changes.change(KEY, 4, ADD, (at) => srv.send(at, ADD));
    const second = page(storage, who);
    second.changes.resume(KEY, srv.send);
    second.changes.forget(KEY);
    expect(second.refreshes.count).toBe(1);
    expect(storage.map.size).toBe(0);
    expect(refreshes.count).toBe(0);

    // A definite refusal (it never arrived, the tree moved on) settles it too.
    const NOTE = { note: 'a' };
    changes.resume('edit:I6', srv.send);
    srv.state.lose = true;
    await changes.change('edit:I6', 4, NOTE, (at) => srv.send(at, NOTE));
    expect(storage.map.size).toBe(1);
    srv.state.refuse = refusal(409, 'stale-revision', { rev: 9 });
    await changes.change('edit:I6', 9, NOTE, (at) => srv.send(at, NOTE));
    expect(changes.isOpen('edit:I6')).toBe(false);
    expect(storage.map.size).toBe(0);
    expect(page(storage, who).changes.resume('edit:I6', srv.send)).toBeNull();
  });

  it('follows the rule for other contents after a reload too: the first is settled as it was sent', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const srv = server();
    const first = page(storage, who);
    first.changes.resume('edit:I6', srv.send);
    srv.state.lose = true;
    await first.changes.change('edit:I6', 4, { birthPlace: 'Szeged' }, (at) =>
      srv.send(at, { birthPlace: 'Szeged' }),
    );
    // Reloaded; the first did arrive. Other contents come all the same.
    srv.state.lose = false;
    const second = page(storage, who);
    second.changes.resume('edit:I6', srv.send);
    const newer = { birthPlace: 'Pécs' };
    const outcome = await second.changes.change('edit:I6', 5, newer, (at) => srv.send(at, newer));
    expect(outcome).toEqual({ ok: false, failure: { code: 'sent-before', values: {} } });
    expect(srv.sent.map((at) => at.body)).toEqual([
      { birthPlace: 'Szeged' },
      { birthPlace: 'Szeged' },
    ]);
    expect(srv.sent[1]?.request).toBe(srv.sent[0]?.request);
    expect(storage.map.size).toBe(0);
    // Pressed again: the newer contents go as a new request.
    await second.changes.change('edit:I6', 6, newer, (at) => srv.send(at, newer));
    expect(srv.sent[2]).toMatchObject({ rev: 6, body: newer });
    expect(srv.sent[2]?.request).not.toBe(srv.sent[0]?.request);
  });

  it('throws away a kept change that cannot be read', () => {
    const storage = browserStorage();
    storage.map.set(
      'ft.draft.a1.t1.sent-add-child.I28',
      JSON.stringify({ sent: { rev: 'x', request: 'r' }, saved: 1000 }),
    );
    const { changes } = page(storage, { account: 'a1' });
    expect(changes.resume(KEY, async () => change())).toBeNull();
    expect(storage.map.size).toBe(0);
  });

  it('throws away a kept change whose body is not an object, or not one the form accepts', () => {
    const write = (storage: ReturnType<typeof browserStorage>, body: string) =>
      storage.map.set(
        'ft.draft.a1.t1.sent-add-child.I28',
        JSON.stringify({
          sent: { rev: 1, request: 'abcdef', body, kind: 'added', name: 'X' },
          saved: 1000,
        }),
      );
    for (const body of ['x', 'null', '"str"', '[1]', '7', '']) {
      const storage = browserStorage();
      write(storage, body);
      const { changes } = page(storage, { account: 'a1' });
      expect(
        changes.resume(KEY, async () => change()),
        body,
      ).toBeNull();
      expect(changes.isOpen(KEY), body).toBe(false);
      expect(storage.map.size, body).toBe(0);
    }
    // An object, but not what the form sends: the form's own check refuses it.
    const storage = browserStorage();
    write(storage, '{"relation":"child"}');
    const { changes } = page(storage, { account: 'a1' });
    const accept = (body: unknown): body is typeof ADD =>
      typeof body === 'object' && body !== null && 'new' in body;
    expect(changes.resume(KEY, async () => change(), accept)).toBeNull();
    expect(changes.isOpen(KEY)).toBe(false);
    expect(storage.map.size).toBe(0);
  });

  it('is sent again by "retry" exactly as it was kept, whatever the form would build now', async () => {
    const storage = browserStorage();
    const who = { account: 'a1' };
    const srv = server();
    const first = page(storage, who);
    first.changes.resume(KEY, srv.send);
    srv.state.lose = true;
    const JOINED = { relation: 'spouse', new: { given: 'Ödön' }, family: 'F9' };
    await first.changes.change(KEY, 4, JOINED, (at) => srv.send(at, JOINED), 'added', 'Ödön');
    expect(srv.made.size).toBe(1);

    // Reloaded; the first was made, so F9 is no longer single-parent and the
    // form would now build another body. "Próbálja újra" sends the kept one.
    srv.state.lose = false;
    const second = page(storage, who);
    expect(second.changes.resume(KEY, srv.send)).toEqual({ body: JOINED });
    const again = await second.changes.retry(KEY);
    expect(again?.ok).toBe(true);
    expect(srv.sent.map((at) => at.body)).toEqual([JOINED, JOINED]);
    expect(srv.sent[1]).toMatchObject({ rev: 4, request: srv.sent[0]?.request });
    expect(srv.made.size).toBe(1);
    expect(second.changes.saved).toMatchObject({ seq: 11, kind: 'added', name: 'Ödön' });
    expect(second.changes.isOpen(KEY)).toBe(false);
    expect(storage.map.size).toBe(0);
    // Nothing open: retry sends nothing.
    expect(await second.changes.retry(KEY)).toBeNull();
    expect(srv.sent).toHaveLength(2);
  });

  it('stays open after a retry without an answer, and a retry on the page sends the same again', async () => {
    const storage = browserStorage();
    const srv = server();
    const { changes } = page(storage, { account: 'a1' });
    changes.resume(KEY, srv.send);
    srv.state.lose = true;
    await changes.change(KEY, 4, ADD, (at) => srv.send(at, ADD));
    expect((await changes.retry(KEY))?.ok).toBe(false);
    expect(changes.isOpen(KEY)).toBe(true);
    expect(storage.map.size).toBe(1);
    srv.state.lose = false;
    expect((await changes.retry(KEY))?.ok).toBe(true);
    expect(new Set(srv.sent.map((at) => at.request)).size).toBe(1);
    expect(srv.made.size).toBe(1);
  });
});

describe('the words of a refused change', () => {
  const say = (code: string, values: Record<string, number> = {}) =>
    changeFailureText('hu', { code, values });

  it('has a sentence for every code an editor can meet, none of which shows the code', () => {
    const codes = [
      'stale-revision',
      'needs-admin',
      'storage-full',
      'rate-limited',
      'forbidden',
      'not-found',
      'invalid-input',
      'not-yours',
      'step-up-required',
      'wrong-password',
      'network',
      'unavailable',
      'internal',
    ];
    const generic = say('something-new');
    for (const code of codes) {
      const text = say(code);
      expect(text, code).not.toContain(code);
      if (code !== 'internal') expect(text, code).not.toBe(generic);
    }
  });

  it('has its own sentence for every refusal of adding a relative', () => {
    const codes = [
      'cycle',
      'already-linked',
      'not-linked',
      'family-full',
      'choose-family',
      'both-have-parents',
    ];
    const texts = codes.map((code) => addFailureText('hu', { code, values: {} }));
    expect(new Set(texts).size).toBe(codes.length);
    for (const [i, code] of codes.entries()) {
      expect(texts[i], code).not.toContain(code);
      expect(texts[i], code).not.toBe(say('something-new'));
    }
    // The common refusals as for any change.
    expect(addFailureText('hu', { code: 'storage-full', values: {} })).toBe(say('storage-full'));
    expect(relationFailureText('en', { code: 'not-linked', values: {} })).toContain('meanwhile');
    expect(relationFailureText('hu', { code: 'network', values: {} })).toBe(say('network'));
  });

  it('says how long to wait when the server said it', () => {
    expect(say('rate-limited', { retryAfter: 2 })).toContain('Várjon 2 másodpercet');
    expect(say('storage-full')).toContain('Amit beírt, megmaradt');
  });
});
