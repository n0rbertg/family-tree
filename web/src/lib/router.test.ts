import { describe, expect, it } from 'vitest';
import { Router, parseRoute, routePath, type Navigation, type Route } from './router.svelte';

/** A tab's history: entries with their state, and the one shown. */
function tab(start: string) {
  const entries: { path: string; state: unknown }[] = [{ path: start, state: null }];
  let at = 0;
  const listeners = new Set<() => void>();
  const nav: Navigation = {
    get pathname() {
      return entries[at]?.path ?? '/';
    },
    get state() {
      return entries[at]?.state ?? null;
    },
    push(state, path) {
      entries.splice(at + 1, entries.length, { path, state });
      at += 1;
    },
    replace(state, path) {
      entries[at] = { path, state };
    },
    back() {
      if (at === 0) return;
      at -= 1;
      for (const listener of listeners) listener();
    },
    listen(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  return {
    nav,
    entries,
    get at() {
      return at;
    },
    /** The browser's own Forward button. */
    forward() {
      if (at + 1 >= entries.length) return;
      at += 1;
      for (const listener of listeners) listener();
    },
  };
}

describe('addresses', () => {
  it('reads every screen from its address', () => {
    expect(parseRoute('/')).toEqual({ name: 'home' });
    expect(parseRoute('/tree/I12')).toEqual({ name: 'tree', id: 'I12' });
    expect(parseRoute('/person/I7')).toEqual({ name: 'person', id: 'I7' });
    expect(parseRoute('/person/I7/')).toEqual({ name: 'person', id: 'I7' });
    expect(parseRoute('/search')).toEqual({ name: 'search' });
    expect(parseRoute('/about')).toEqual({ name: 'about' });
    expect(parseRoute('/join')).toEqual({ name: 'join' });
  });

  it('reads the form of a person from its address', () => {
    expect(parseRoute('/person/I7/edit')).toEqual({ name: 'edit', id: 'I7' });
    expect(parseRoute('/person/I7/edit/')).toEqual({ name: 'edit', id: 'I7' });
    expect(routePath({ name: 'edit', id: 'I7' })).toBe('/person/I7/edit');
  });

  it('reads "Rokon hozzáadása" and "Kapcsolatok módosítása" from their addresses', () => {
    expect(parseRoute('/person/I7/add')).toEqual({ name: 'add', id: 'I7', relation: null });
    expect(parseRoute('/person/I7/add/father')).toEqual({
      name: 'add',
      id: 'I7',
      relation: 'father',
    });
    expect(parseRoute('/person/I7/add/sibling/')).toEqual({
      name: 'add',
      id: 'I7',
      relation: 'sibling',
    });
    expect(parseRoute('/person/I7/relations')).toEqual({ name: 'relations', id: 'I7' });
    expect(routePath({ name: 'add', id: 'I7', relation: 'child' })).toBe('/person/I7/add/child');
    expect(routePath({ name: 'add', id: 'I7', relation: null })).toBe('/person/I7/add');
    expect(parseRoute('/person/I7/add/cousin')).toEqual({
      name: 'missing',
      path: '/person/I7/add/cousin',
    });
    expect(parseRoute('/person/I7/add/father/x')).toEqual({
      name: 'missing',
      path: '/person/I7/add/father/x',
    });
    expect(parseRoute('/person/I7/relations/x')).toEqual({
      name: 'missing',
      path: '/person/I7/relations/x',
    });
  });

  it('calls anything else missing', () => {
    expect(parseRoute('/nothing')).toEqual({ name: 'missing', path: '/nothing' });
    expect(parseRoute('/person')).toEqual({ name: 'missing', path: '/person' });
    expect(parseRoute('/tree/I7/edit')).toEqual({ name: 'missing', path: '/tree/I7/edit' });
    expect(parseRoute('/person/I7/delete')).toEqual({ name: 'missing', path: '/person/I7/delete' });
    expect(parseRoute('/person/a b/edit')).toEqual({ name: 'missing', path: '/person/a b/edit' });
    expect(parseRoute('/tree/%E0%A4%A')).toEqual({ name: 'missing', path: '/tree/%E0%A4%A' });
    expect(parseRoute('/tree/a b')).toEqual({ name: 'missing', path: '/tree/a b' });
  });

  it('writes the address of every screen, and reads it back the same', () => {
    const routes: Route[] = [
      { name: 'home' },
      { name: 'tree', id: 'I12' },
      { name: 'person', id: 'I7' },
      { name: 'edit', id: 'I7' },
      { name: 'add', id: 'I7', relation: null },
      { name: 'add', id: 'I7', relation: 'mother' },
      { name: 'relations', id: 'I7' },
      { name: 'search' },
      { name: 'about' },
    ];
    for (const route of routes) expect(parseRoute(routePath(route))).toEqual(route);
    expect(routePath({ name: 'tree', id: 'I12' })).toBe('/tree/I12');
  });
});

describe('the router', () => {
  it('starts on the screen of the address it was opened with', () => {
    const router = new Router(tab('/person/I5').nav);
    expect(router.route).toEqual({ name: 'person', id: 'I5' });
    expect(router.depth).toBe(0);
    expect(router.canGoBack).toBe(true);
  });

  it('pushes one entry per screen, and none for the screen already shown', () => {
    const t = tab('/');
    const router = new Router(t.nav);
    router.go({ name: 'tree', id: 'I3' });
    router.go({ name: 'tree', id: 'I3' });
    router.go({ name: 'person', id: 'I3' });
    expect(t.entries.map((e) => e.path)).toEqual(['/', '/tree/I3', '/person/I3']);
    expect(router.depth).toBe(2);
  });

  it('follows the browser Back and Forward buttons', () => {
    const t = tab('/');
    const router = new Router(t.nav);
    router.start();
    router.go({ name: 'tree', id: 'I3' });
    router.go({ name: 'search' });
    t.nav.back();
    expect(router.route).toEqual({ name: 'tree', id: 'I3' });
    expect(router.depth).toBe(1);
    t.forward();
    expect(router.route).toEqual({ name: 'search' });
    router.stop();
    t.nav.back();
    expect(router.route).toEqual({ name: 'search' });
  });

  it('steps back inside the app with "Előző", and never off the site', () => {
    const t = tab('/tree/I9');
    const router = new Router(t.nav);
    router.start();
    // The first page of the visit: "Előző" goes to Kezdőlap instead of leaving.
    router.back();
    expect(router.route).toEqual({ name: 'home' });
    expect(t.entries).toHaveLength(2);
    // Now there is a step inside the app to go back.
    router.back();
    expect(router.route).toEqual({ name: 'tree', id: 'I9' });
    expect(t.at).toBe(0);
  });

  it('has nowhere to go back to at Kezdőlap at the start of a visit', () => {
    const router = new Router(tab('/').nav);
    expect(router.canGoBack).toBe(false);
    router.back();
    expect(router.route).toEqual({ name: 'home' });
  });

  it('keeps its depth over a reload (the state of the history entry)', () => {
    const t = tab('/');
    const first = new Router(t.nav);
    first.go({ name: 'tree', id: 'I3' });
    first.go({ name: 'person', id: 'I3' });
    const reloaded = new Router(t.nav);
    expect(reloaded.route).toEqual({ name: 'person', id: 'I3' });
    expect(reloaded.depth).toBe(2);
  });

  it("knows the app's own entry before this one, also after Back and a reload", () => {
    const t = tab('/');
    const router = new Router(t.nav);
    router.start();
    expect(router.previous).toBeNull();
    router.go({ name: 'tree', id: 'I6' });
    router.go({ name: 'person', id: 'I6' });
    expect(router.previous).toBe('/tree/I6');
    router.go({ name: 'person', id: 'I1' });
    expect(router.previous).toBe('/person/I6');
    // What a screen remembers does not lose it.
    router.remember('ftSearch', { q: '' });
    expect(router.previous).toBe('/person/I6');
    expect(router.recall('ftFrom')).toBeUndefined();
    t.nav.back();
    expect(router.previous).toBe('/tree/I6');
    expect(new Router(t.nav).previous).toBe('/tree/I6');
  });

  it('replaces the address without a new entry', () => {
    const t = tab('/join');
    const router = new Router(t.nav);
    router.replace({ name: 'tree', id: 'I4' });
    expect(t.entries).toEqual([{ path: '/tree/I4', state: { ftDepth: 0 } }]);
    expect(router.route).toEqual({ name: 'tree', id: 'I4' });
  });

  it('keeps what a screen remembers with its own entry, and gives it back after Back', () => {
    const t = tab('/');
    const router = new Router(t.nav);
    router.start();
    router.go({ name: 'search' });
    expect(router.recall('ftSearch')).toBeUndefined();
    router.remember('ftSearch', { q: 'kovacs', top: 120 });
    router.remember('ftSearch', { q: 'kovacs istvan', top: 480 });
    router.go({ name: 'tree', id: 'I3' });
    expect(router.recall('ftSearch')).toBeUndefined();
    t.nav.back();
    expect(router.route).toEqual({ name: 'search' });
    expect(router.recall('ftSearch')).toEqual({ q: 'kovacs istvan', top: 480 });
    // The depth stays what it was; no new entry was made.
    expect(router.depth).toBe(1);
    expect(t.entries.map((e) => e.path)).toEqual(['/', '/search', '/tree/I3']);
    expect(router.recall('ftDepth')).toBeUndefined();
  });
});
