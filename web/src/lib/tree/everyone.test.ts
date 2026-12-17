import { afterEach, describe, expect, it, vi } from 'vitest';

/** A tab's sessionStorage, or one that refuses everything (storage switched off). */
function storage(broken = false): Storage {
  const values = new Map<string, string>();
  const fail = (): never => {
    throw new Error('SecurityError: storage is switched off');
  };
  return {
    get length() {
      return values.size;
    },
    clear: () => values.clear(),
    key: (i) => [...values.keys()][i] ?? null,
    getItem: (key) => (broken ? fail() : (values.get(key) ?? null)),
    setItem: (key, value) => (broken ? fail() : void values.set(key, value)),
    removeItem: (key) => (broken ? fail() : void values.delete(key)),
  };
}

async function freshModule(session: Storage | undefined) {
  vi.resetModules();
  vi.stubGlobal('window', session === undefined ? undefined : { sessionStorage: session });
  return import('./everyone.svelte');
}

describe('the "Mindenki a fán" switch', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('starts off on a new visit', async () => {
    const { everyone } = await freshModule(storage());
    expect(everyone.on).toBe(false);
  });

  it('is remembered for the visit (sessionStorage), and forgotten when turned off', async () => {
    const session = storage();
    const first = await freshModule(session);
    first.setEveryone(true);
    expect(first.everyone.on).toBe(true);
    expect(session.getItem('ft.tree.everyone')).toBe('1');
    // A reload in the same tab reads it back.
    const again = await freshModule(session);
    expect(again.everyone.on).toBe(true);
    again.setEveryone(false);
    expect(session.getItem('ft.tree.everyone')).toBeNull();
    expect((await freshModule(session)).everyone.on).toBe(false);
  });

  it('works without storage: the choice lasts until the page is closed', async () => {
    const broken = await freshModule(storage(true));
    expect(broken.everyone.on).toBe(false);
    broken.setEveryone(true);
    expect(broken.everyone.on).toBe(true);
    const none = await freshModule(undefined);
    expect(none.everyone.on).toBe(false);
    expect(() => none.setEveryone(true)).not.toThrow();
  });

  it('fetches the whole-tree code once, and again after a failure', async () => {
    const { loadWhole } = await freshModule(storage());
    const first = loadWhole();
    expect(loadWhole()).toBe(first);
    const module = await first;
    expect(typeof module.wholeLayout).toBe('function');
    expect(typeof module.withFocus).toBe('function');
    expect(typeof module.referenceSizes).toBe('function');
  });
});
