// What every page of the admin area gets from the frame (screens/admin/
// AdminFrame.svelte), through Svelte's context: the language, the admin
// state with its password prompt, the API, moving between pages, and the
// names of people in the tree. Plus the two patterns every page uses: load
// something, and carry out an action.
import { getContext, setContext } from 'svelte';
import { errorCode, type Change, type Me } from '../api';
import type { Lang } from '../i18n';
import { failure, type Failure } from '../messages';
import type { TreeIndex } from '../tree/model';
import { Cancelled, type AdminState } from './admin.svelte';
import type { AdminApi } from './api';
import type { AdminPage } from './pages';

export interface AdminContext {
  readonly lang: Lang;
  readonly me: Me;
  readonly state: AdminState;
  readonly api: AdminApi;
  /** The tree, for the names of the people accounts are linked to. */
  readonly index: TreeIndex;
  readonly phone: boolean;
  /** Opens a page (a new step of the history, or in place of this one). */
  go(page: AdminPage, how?: 'push' | 'replace'): void;
  /**
   * Leaves a form for `page` (saved or given up): one step back when the
   * form was opened from there, so that Back does not open it again; the
   * page in place of the form otherwise.
   */
  leave(page: AdminPage): void;
  /** The address of a page, for real links. */
  href(page: AdminPage): string;
  /** A person's name in the language of the page; null when not in the tree. */
  personName(id: string | null): string | null;
  /** The Kezdőlap of the site. */
  home(): void;
  /**
   * The tree was replaced or changed as a whole (an import, a restore, a
   * revert, a repair): the page's copy is fetched again, the tree's state
   * noted (read-only or not).
   */
  treeChanged(rev: number, state?: TreeState): void;
  /** One ordinary change of the tree, applied to the page's copy. */
  changed(change: Change): void;
  /**
   * An answer said the tree is at `rev` now (a 409 stale-revision: somebody
   * changed it meanwhile): the page's copy is fetched again when behind, so
   * the names and people the page offers are those of the tree as it is.
   */
  noteRev(rev: number): void;
}

/** The tree's state, as `GET /api/me` and the routes that replace the tree say it. */
export type TreeState = 'ready' | 'empty' | 'needs-admin';

/** A state the server sent, if it is one of the three. */
export function treeState(state: string | undefined): TreeState | undefined {
  return state === 'ready' || state === 'empty' || state === 'needs-admin' ? state : undefined;
}

const KEY = Symbol('admin');

export function setAdminContext(context: AdminContext): void {
  setContext(KEY, context);
}

export function adminContext(): AdminContext {
  const context = getContext<AdminContext | undefined>(KEY);
  if (context === undefined) throw new Error('an admin page outside the admin frame');
  return context;
}

/** The outcome of an action: done (with its answer), refused (why), or given up at the password prompt. */
export type Outcome<T> = { done: true; value: T } | { done: false; failure: Failure | null };

/**
 * Carries out an admin action through the password prompt. `failure` is null
 * when the prompt was given up ("Mégse"): nothing to say then.
 */
export async function attempt<T>(state: AdminState, action: () => Promise<T>): Promise<Outcome<T>> {
  try {
    return { done: true, value: await state.run(action) };
  } catch (error) {
    if (error instanceof Cancelled) return { done: false, failure: null };
    return { done: false, failure: failure(errorCode(error), error) };
  }
}

/** Something a page shows, read from the server through the password prompt. */
export class Loaded<T> {
  value = $state.raw<T | null>(null);
  /** Why it could not be read; null while it loads, after success, or when the prompt was given up. */
  failure = $state<Failure | null>(null);
  /** The password prompt was given up: the page offers to ask again. */
  cancelled = $state(false);
  loading = $state(false);
  readonly #state: AdminState;
  readonly #read: () => Promise<T>;

  constructor(state: AdminState, read: () => Promise<T>) {
    this.#state = state;
    this.#read = read;
  }

  async load(): Promise<void> {
    this.loading = true;
    this.failure = null;
    this.cancelled = false;
    const outcome = await attempt(this.#state, this.#read);
    this.loading = false;
    if (outcome.done) {
      this.value = outcome.value;
    } else if (outcome.failure === null) {
      this.cancelled = true;
    } else {
      this.failure = outcome.failure;
    }
  }

  /** Puts in what an action's answer says, without asking the server again. */
  set(value: T): void {
    this.value = value;
  }
}
