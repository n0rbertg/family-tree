import { describe, expect, it, vi } from 'vitest';
import { ApiError, NetworkError, type TreeAnswer } from '../api';
import type { ViewModel } from './model';
import { REFRESH_MS, TreeStore, type TreeStoreEnv } from './store.svelte';

const model = (rev: number): ViewModel => ({
  rev,
  persons: [
    {
      id: 'I1',
      uid: 'u1',
      names: [{ type: 'birth', given: 'Ábel', surname: 'Vadas' }],
      sex: 'M',
      birthYear: 1950,
      deathYear: null,
      deceased: false,
      photo: null,
      famc: [],
      fams: [],
    },
  ],
  families: [],
});

/** A server that answers GET /api/tree from a list, and a tab with a clock. */
function world(answers: (TreeAnswer | Error)[]) {
  const etags: string[] = [];
  let timer: (() => void) | null = null;
  let onVisible: (() => void) | null = null;
  let visible = true;
  const signedOut = vi.fn();
  const checks = vi.fn();
  const env: TreeStoreEnv = {
    api: {
      tree: async (etag) => {
        etags.push(etag);
        const answer = answers.shift();
        if (answer === undefined) throw new Error('the test did not expect another request');
        if (answer instanceof Error) throw answer;
        return answer;
      },
    },
    onSignedOut: signedOut,
    onCheck: checks,
    setInterval: (run, ms) => {
      expect(ms).toBe(REFRESH_MS);
      timer = run;
      return 1;
    },
    clearInterval: () => {
      timer = null;
    },
    visible: () => visible,
    onVisible: (run) => {
      onVisible = run;
      return () => {
        onVisible = null;
      };
    },
  };
  return {
    store: new TreeStore(env),
    etags,
    signedOut,
    checks,
    tick: () => timer?.(),
    show: () => onVisible?.(),
    hide: () => {
      visible = false;
    },
    get running() {
      return timer !== null;
    },
  };
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

describe('the copy of the tree', () => {
  it('loads once on start, then asks with its ETag and keeps the copy on 304', async () => {
    const w = world([{ changed: true, model: model(3), etag: '"a"' }, { changed: false }]);
    w.store.start();
    expect(w.store.status).toBe('loading');
    await settle();
    expect(w.store.status).toBe('ready');
    expect(w.store.rev).toBe(3);
    const first = w.store.index;
    w.show();
    await settle();
    expect(w.etags).toEqual(['', '"a"']);
    expect(w.store.index).toBe(first);
  });

  it('asks again on the interval only while the tab is visible', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      { changed: true, model: model(4), etag: '"b"' },
    ]);
    w.store.start();
    await settle();
    w.tick();
    await settle();
    expect(w.store.rev).toBe(4);
    w.hide();
    w.tick();
    await settle();
    expect(w.etags).toHaveLength(2);
  });

  it('has the state of the tree checked whenever it asks again by itself, and not before the first load', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      { changed: false },
      { changed: false },
    ]);
    w.store.start();
    await settle();
    expect(w.checks).toHaveBeenCalledTimes(0);
    w.show();
    await settle();
    expect(w.checks).toHaveBeenCalledTimes(1);
    w.tick();
    await settle();
    expect(w.checks).toHaveBeenCalledTimes(2);
    w.hide();
    w.tick();
    expect(w.checks).toHaveBeenCalledTimes(2);
  });

  it('asks again when an answer names a newer revision, and not for an older one', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      { changed: true, model: model(5), etag: '"b"' },
    ]);
    w.store.start();
    await settle();
    w.store.noteRev(3);
    w.store.noteRev(2);
    await settle();
    expect(w.etags).toHaveLength(1);
    w.store.noteRev(5);
    await settle();
    expect(w.store.rev).toBe(5);
  });

  it('folds requests that come while one is under way into one more', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      { changed: true, model: model(4), etag: '"b"' },
    ]);
    const first = w.store.refresh();
    void w.store.refresh();
    void w.store.refresh();
    await first;
    await settle();
    expect(w.etags).toEqual(['', '"a"']);
    expect(w.store.rev).toBe(4);
  });

  it('resolves a refresh asked for while one is under way only after the request that follows it', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      { changed: true, model: model(4), etag: '"b"' },
    ]);
    void w.store.refresh(); // a background refresh (the tab came back)
    // A 409 says the tree moved: the copy it waits for is fetched after that.
    await w.store.refresh();
    expect(w.store.rev).toBe(4);
    expect(w.etags).toEqual(['', '"a"']);
  });

  it('says why the first load failed, and keeps a copy it has when a refresh fails', async () => {
    const w = world([
      new ApiError(502, 'unavailable'),
      { changed: true, model: model(3), etag: '"a"' },
      new NetworkError(),
    ]);
    w.store.start();
    await settle();
    expect(w.store.status).toBe('failed');
    expect(w.store.failure).toBe('unavailable');
    await w.store.refresh();
    expect(w.store.status).toBe('ready');
    expect(w.store.stale).toBe(false);
    await w.store.refresh();
    expect(w.store.status).toBe('ready');
    expect(w.store.rev).toBe(3);
    // The copy stays, and the page can say that it may be out of date.
    expect(w.store.stale).toBe(true);
  });

  it('is no longer stale once a refresh works again, even with nothing new (304)', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      new ApiError(502, 'unavailable'),
      { changed: false },
    ]);
    w.store.start();
    await settle();
    await w.store.refresh();
    expect(w.store.stale).toBe(true);
    await w.store.refresh();
    expect(w.store.stale).toBe(false);
    expect(w.store.rev).toBe(3);
    w.store.reset();
    expect(w.store.stale).toBe(false);
  });

  it('forgets the copy and says so when the session has ended', async () => {
    const w = world([
      { changed: true, model: model(3), etag: '"a"' },
      new ApiError(401, 'not-signed-in'),
    ]);
    w.store.start();
    await settle();
    await w.store.refresh();
    expect(w.signedOut).toHaveBeenCalledOnce();
    expect(w.store.index).toBeNull();
    expect(w.store.status).toBe('idle');
    expect(w.running).toBe(false);
  });
});

describe('patching the copy with the answer to a change (apply)', () => {
  const zita = {
    id: 'I2',
    uid: 'u2',
    names: [{ type: 'birth', given: 'Zita', surname: 'Vadas' }],
    sex: 'F',
    birthYear: 1980,
    deathYear: null,
    deceased: false,
    photo: null,
    famc: ['F1'],
    fams: [],
  };
  const family = { id: 'F1', partners: ['I1', null], children: ['I2'], marrYear: null };
  /** A store that has loaded the tree at `rev`; `later` are the trees of the next requests. */
  const loaded = async (rev: number, later: ViewModel[] = []) => {
    const w = world(
      [model(rev), ...later].map((tree): TreeAnswer => ({
        changed: true,
        model: tree,
        etag: '"a"',
      })),
    );
    w.store.start();
    await settle();
    return w;
  };

  it('replaces and adds people and families by id and takes the new revision, without a request', async () => {
    const w = await loaded(4);
    const renamed = {
      ...model(4).persons[0],
      names: [{ type: 'birth', given: 'Ábel', surname: 'Vadasi' }],
      fams: ['F1'],
    };
    w.store.apply({
      rev: 5,
      seq: 9,
      changed: {
        persons: [renamed, zita],
        families: [family],
        deletedPersons: [],
        deletedFamilies: [],
      },
    });
    expect(w.store.rev).toBe(5);
    expect(w.store.index?.persons.get('I1')?.names[0]?.surname).toBe('Vadasi');
    expect(w.store.index?.persons.get('I2')?.famc).toEqual(['F1']);
    expect(w.store.index?.families.get('F1')?.children).toEqual(['I2']);
    expect(w.etags).toEqual(['']);
  });

  it('removes deleted people and families, and the references to them', async () => {
    const w = await loaded(4);
    w.store.apply({
      rev: 5,
      seq: 1,
      changed: { persons: [zita], families: [family], deletedPersons: [], deletedFamilies: [] },
    });
    w.store.apply({
      rev: 6,
      seq: 2,
      changed: { persons: [], families: [], deletedPersons: ['I2'], deletedFamilies: ['F1'] },
    });
    expect(w.store.rev).toBe(6);
    expect(w.store.index?.persons.has('I2')).toBe(false);
    expect(w.store.index?.families.size).toBe(0);
  });

  it('asks for the whole tree when the answer has no changed records', async () => {
    const w = await loaded(4, [model(6)]);
    w.store.apply({ rev: 6, seq: 3, changed: null });
    await settle();
    expect(w.etags).toEqual(['', '"a"']);
    expect(w.store.rev).toBe(6);
  });

  it('patches and then asks again when revisions were skipped (somebody else changed between)', async () => {
    const w = await loaded(4, [model(7)]);
    w.store.apply({
      rev: 7,
      seq: 3,
      changed: { persons: [zita], families: [family], deletedPersons: [], deletedFamilies: [] },
    });
    expect(w.store.index?.persons.has('I2')).toBe(true);
    await settle();
    expect(w.etags).toHaveLength(2);
  });

  it('changes nothing for seq 0 or a change the copy already has', async () => {
    const w = await loaded(4);
    const before = w.store.index;
    w.store.apply({
      rev: 4,
      seq: 0,
      changed: { persons: [], families: [], deletedPersons: [], deletedFamilies: [] },
    });
    w.store.apply({
      rev: 3,
      seq: 5,
      changed: { persons: [zita], families: [], deletedPersons: [], deletedFamilies: [] },
    });
    expect(w.store.index).toBe(before);
  });

  it('does not take an answer of the server that is older than a patched copy', async () => {
    const w = await loaded(4, [model(4)]);
    // A refresh is under way when the change's answer comes in.
    const refreshed = w.store.refresh();
    w.store.apply({
      rev: 5,
      seq: 1,
      changed: { persons: [zita], families: [], deletedPersons: [], deletedFamilies: [] },
    });
    await refreshed;
    expect(w.store.rev).toBe(5);
    expect(w.store.index?.persons.has('I2')).toBe(true);
  });
});
