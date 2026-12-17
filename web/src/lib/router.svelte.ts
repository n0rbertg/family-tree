// Every screen of the signed-in site has an address, so that the browser's
// Back button, a bookmark and a reload all land where the family expects
// (every person and every form has a URL).
//
//   /                 Kezdőlap: the tree centred on the account's own person
//   /tree/<id>        the tree centred on somebody else
//   /person/<id>      the person's own page (on a phone: the full sheet)
//   /search           Keresés
//   /about            the About page (version, counts, signing out)
//   /join             the invite page (lib/arrival.ts takes the token out)
//   /person/<id>/edit the form "Adatok módosítása" of a person
//   /person/<id>/add  "Rokon hozzáadása": who is to be added
//   /person/<id>/add/<relation>  the form for a father, mother, spouse,
//                     child or sibling of the person
//   /person/<id>/relations  "Kapcsolatok módosítása": marriages, removing
//                     a relationship
//   /person/<id>/photo  "Fénykép hozzáadása"
//   /person/<id>/photos/<photo>  one of the person's photos, large, with
//                     the previous and next one (and, for an account that
//                     may edit: main photo, order, removing)
//
//   /admin[/…]        the admin area, for administrators (lib/admin/pages.ts
//                     reads the rest of the address)
//
// A form belongs to a person, so its address starts with the person's.
//
// Only ids travel in an address, never a name or a search text (the server's
// error log keeps request lines, and nginx's cannot be told not to).
//
// The History API does the rest. Each entry the app pushes carries how deep
// into the app it is (`ftDepth`), so that the app's own "Előző" button can
// tell a step back inside the app (history.back()) from leaving the site,
// which it never does: at the first page of a visit it goes to Kezdőlap.

export type Route =
  | { name: 'home' }
  | { name: 'tree'; id: string }
  | { name: 'person'; id: string }
  | { name: 'edit'; id: string }
  | { name: 'add'; id: string; relation: AddRelation | null }
  | { name: 'relations'; id: string }
  | { name: 'photoAdd'; id: string }
  | { name: 'photoView'; id: string; photo: string }
  | { name: 'search' }
  | { name: 'about' }
  | { name: 'join' }
  /** The admin area: `path` is what follows /admin ('' for its home, 'accounts/a12…'). */
  | { name: 'admin'; path: string }
  | { name: 'missing'; path: string };

/** Who can be added to a person (lib/add/relations.ts). */
export type AddRelation = 'father' | 'mother' | 'spouse' | 'child' | 'sibling';
const ADD_RELATIONS: readonly string[] = ['father', 'mother', 'spouse', 'child', 'sibling'];

/** Longest id taken from an address; the server's ids are a letter and a few digits. */
const MAX_ID = 64;

function readId(segment: string | undefined): string | null {
  if (segment === undefined || segment === '') return null;
  let id: string;
  try {
    id = decodeURIComponent(segment);
  } catch {
    return null;
  }
  return id.length <= MAX_ID && /^[\p{L}\p{N}_-]+$/u.test(id) ? id : null;
}

/** The screen an address stands for. */
export function parseRoute(pathname: string): Route {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, '') : pathname;
  if (path === '' || path === '/') return { name: 'home' };
  const segments = path.split('/').slice(1);
  const [first, second, ...rest] = segments;
  if (rest.length === 0) {
    if (second === undefined) {
      if (first === 'search') return { name: 'search' };
      if (first === 'about') return { name: 'about' };
      if (first === 'join') return { name: 'join' };
    } else if (first === 'tree' || first === 'person') {
      const id = readId(second);
      if (id !== null) return { name: first, id };
    }
  } else if (first === 'person') {
    const id = readId(second);
    const [third, fourth, ...more] = rest;
    if (id !== null && more.length === 0) {
      if (fourth === undefined && third === 'edit') return { name: 'edit', id };
      if (fourth === undefined && third === 'relations') return { name: 'relations', id };
      if (fourth === undefined && third === 'photo') return { name: 'photoAdd', id };
      if (third === 'photos' && fourth !== undefined && /^[0-9a-f]{64}$/.test(fourth)) {
        return { name: 'photoView', id, photo: fourth };
      }
      if (third === 'add') {
        if (fourth === undefined) return { name: 'add', id, relation: null };
        if (ADD_RELATIONS.includes(fourth)) {
          return { name: 'add', id, relation: fourth as AddRelation };
        }
      }
    }
  }
  if (first === 'admin' && segments.slice(1).every((segment) => readId(segment) === segment)) {
    return { name: 'admin', path: segments.slice(1).join('/') };
  }
  return { name: 'missing', path };
}

/** The address of a screen. */
export function routePath(route: Route): string {
  switch (route.name) {
    case 'home':
      return '/';
    case 'tree':
    case 'person':
      return `/${route.name}/${encodeURIComponent(route.id)}`;
    case 'edit':
      return `/person/${encodeURIComponent(route.id)}/edit`;
    case 'relations':
      return `/person/${encodeURIComponent(route.id)}/relations`;
    case 'photoAdd':
      return `/person/${encodeURIComponent(route.id)}/photo`;
    case 'photoView':
      return `/person/${encodeURIComponent(route.id)}/photos/${route.photo}`;
    case 'add':
      return `/person/${encodeURIComponent(route.id)}/add${route.relation === null ? '' : `/${route.relation}`}`;
    case 'search':
    case 'about':
    case 'join':
      return `/${route.name}`;
    case 'admin':
      return route.path === '' ? '/admin' : `/admin/${route.path}`;
    case 'missing':
      return route.path;
  }
}

export function sameRoute(a: Route, b: Route): boolean {
  return routePath(a) === routePath(b);
}

/** What the router needs of the browser; the tests give it stand-ins. */
export interface Navigation {
  readonly pathname: string;
  /** history.state of the current entry. */
  readonly state: unknown;
  push(state: object, path: string): void;
  replace(state: object, path: string): void;
  back(): void;
  /** Calls `listener` on every step through the history (popstate); returns how to stop. */
  listen(listener: () => void): () => void;
}

export function browserNavigation(): Navigation {
  return {
    get pathname() {
      return window.location.pathname;
    },
    get state() {
      return window.history.state as unknown;
    },
    push: (state, path) => window.history.pushState(state, '', path),
    replace: (state, path) => window.history.replaceState(state, '', path),
    back: () => window.history.back(),
    listen(listener) {
      window.addEventListener('popstate', listener);
      return () => window.removeEventListener('popstate', listener);
    },
  };
}

function depthOf(state: unknown): number {
  if (typeof state !== 'object' || state === null) return 0;
  const depth = (state as { ftDepth?: unknown }).ftDepth;
  return typeof depth === 'number' && Number.isInteger(depth) && depth >= 0 ? depth : 0;
}

export class Router {
  /** The screen the address stands for. */
  route = $state<Route>({ name: 'home' });
  /** How many of the app's own steps lie behind this entry of the history. */
  depth = $state(0);
  readonly #nav: Navigation;
  #stop: (() => void) | null = null;

  constructor(nav: Navigation) {
    this.#nav = nav;
    this.#read();
  }

  /** Follows the browser's Back and Forward buttons from now on. */
  start(): void {
    if (this.#stop) return;
    this.#stop = this.#nav.listen(() => this.#read());
  }

  stop(): void {
    this.#stop?.();
    this.#stop = null;
  }

  /** Whether "Előző" steps back inside the app (otherwise it goes to Kezdőlap). */
  get canGoBack(): boolean {
    return this.depth > 0 || this.route.name !== 'home';
  }

  /** Opens a screen: a new entry of the history, unless it is the screen shown already. */
  go(route: Route): void {
    if (sameRoute(route, this.route)) return;
    const depth = this.depth + 1;
    this.#nav.push({ ftDepth: depth, ftFrom: routePath(this.route) }, routePath(route));
    this.route = route;
    this.depth = depth;
  }

  /** Shows a screen in place of the current one (no new entry). */
  replace(route: Route): void {
    const from = this.previous;
    this.#nav.replace(
      from === null ? { ftDepth: this.depth } : { ftDepth: this.depth, ftFrom: from },
      routePath(route),
    );
    this.route = route;
  }

  /**
   * The address of the app's own entry just before this one, when the app
   * made this entry (`go`); null otherwise. "Bezárás" of a phone's sheet
   * steps back to it when it is the tree the sheet was opened from.
   */
  get previous(): string | null {
    if (this.depth === 0) return null;
    const state = this.#nav.state;
    if (typeof state !== 'object' || state === null) return null;
    const from = (state as { ftFrom?: unknown }).ftFrom;
    return typeof from === 'string' ? from : null;
  }

  /**
   * Keeps a value with the current entry of the history, so that it comes
   * back when the browser returns to this entry (Back, Forward, a reload):
   * what Keresés had typed and how far its list was scrolled. The value
   * must survive structured cloning (plain data).
   */
  remember(key: string, value: unknown): void {
    const state = this.#nav.state;
    const own =
      typeof state === 'object' && state !== null ? (state as Record<string, unknown>) : {};
    this.#nav.replace({ ...own, ftDepth: this.depth, [key]: value }, routePath(this.route));
  }

  /** What `remember` kept with the current entry under `key`, if anything. */
  recall(key: string): unknown {
    const state = this.#nav.state;
    if (typeof state !== 'object' || state === null || key === 'ftDepth' || key === 'ftFrom') {
      return undefined;
    }
    return (state as Record<string, unknown>)[key];
  }

  /**
   * The app's "Előző": one step back inside the app; at the first page of a
   * visit, Kezdőlap instead of leaving the site.
   */
  back(): void {
    if (this.depth > 0) {
      this.#nav.back();
    } else if (this.route.name !== 'home') {
      this.go({ name: 'home' });
    }
  }

  #read(): void {
    this.route = parseRoute(this.#nav.pathname);
    this.depth = depthOf(this.#nav.state);
  }
}
