// The page's copy of the tree (docs/API.md, "The tree, revisions and undo"):
// `GET /api/tree` once, kept here, and asked again only when it may have
// changed. Asking costs the server next to nothing while nothing changed:
// the ETag of the copy goes along and the answer is a bodiless 304.
//
// When it is asked again:
//   - when the tab becomes visible again (somebody may have edited meanwhile);
//   - every few minutes while the tab is visible;
//   - when an answer of the API carries a revision newer than the copy's
//     (`noteRev`: `GET /api/me` and `POST /api/me` carry `tree.rev`, and
//     every change of the tree answers with its new `rev`).
// A failed refresh keeps the copy that is shown, and says so (`stale`): the
// family should not take an old copy for the current one while the server
// is away. The first load shows what went wrong instead.

import { ApiError, errorCode, type Api, type Change } from '../api';
import { adaptViewModel, mergeChange } from './adapter';
import type { TreeIndex } from './model';

export type TreeStatus = 'idle' | 'loading' | 'ready' | 'failed';

/** How often the copy is checked while the tab is visible. */
export const REFRESH_MS = 3 * 60 * 1000;

export interface TreeStoreEnv {
  api: Pick<Api, 'tree'>;
  /** The session has ended (401): the page goes back to its signed-out screens. */
  onSignedOut(): void;
  /** Timers and the tab's visibility; the tests give stand-ins. */
  setInterval(run: () => void, ms: number): unknown;
  clearInterval(handle: unknown): void;
  visible(): boolean;
  onVisible(run: () => void): () => void;
  /**
   * At the same moments as the tree (the tab shown again, the interval):
   * the page asks how the tree and the account are (`GET /api/me`: the
   * tree's state, read-only or not, is not part of the tree itself).
   */
  onCheck?(): void;
}

export function browserTreeEnv(
  api: Pick<Api, 'tree'>,
  onSignedOut: () => void,
  onCheck?: () => void,
): TreeStoreEnv {
  return {
    api,
    onSignedOut,
    ...(onCheck === undefined ? {} : { onCheck }),
    setInterval: (run, ms) => window.setInterval(run, ms),
    clearInterval: (handle) => window.clearInterval(handle as number),
    visible: () => document.visibilityState === 'visible',
    onVisible(run) {
      const listener = (): void => {
        if (document.visibilityState === 'visible') run();
      };
      document.addEventListener('visibilitychange', listener);
      return () => document.removeEventListener('visibilitychange', listener);
    },
  };
}

export class TreeStore {
  /** The tree as last fetched; null before the first answer. */
  index = $state.raw<TreeIndex | null>(null);
  status = $state<TreeStatus>('idle');
  /** Why the first load failed: an API code, 'network' or 'internal'. */
  failure = $state<string | null>(null);
  /** The copy is shown, but the last try to bring it up to date failed. */
  stale = $state(false);

  #etag = '';
  #pending: Promise<void> | null = null;
  #again: Promise<void> | null = null;
  #stops: (() => void)[] = [];
  readonly #env: TreeStoreEnv;

  constructor(env: TreeStoreEnv) {
    this.#env = env;
  }

  /** The revision of the copy; -1 before the first answer. */
  get rev(): number {
    return this.index?.rev ?? -1;
  }

  /** Loads the tree (once) and keeps it current while the page lives. */
  start(): void {
    if (this.#stops.length > 0) return;
    const timer = this.#env.setInterval(() => {
      if (!this.#env.visible()) return;
      this.#env.onCheck?.();
      void this.refresh();
    }, REFRESH_MS);
    this.#stops.push(() => this.#env.clearInterval(timer));
    this.#stops.push(
      this.#env.onVisible(() => {
        this.#env.onCheck?.();
        void this.refresh();
      }),
    );
    if (this.index === null) void this.refresh();
  }

  stop(): void {
    for (const stop of this.#stops.splice(0)) stop();
  }

  /** Forgets the copy (signing out): the next start loads afresh. */
  reset(): void {
    this.stop();
    this.index = null;
    this.status = 'idle';
    this.failure = null;
    this.stale = false;
    this.#etag = '';
  }

  /** An answer of the API said which revision the tree is at now. */
  noteRev(rev: number): void {
    if (this.index !== null && rev > this.index.rev) void this.refresh();
  }

  /**
   * Brings the copy up to date with the answer to a change of the tree
   * (docs/API.md, "Change"), without asking for the whole tree: every
   * person and family in `changed` replaces the one of the same id (or is
   * added), the deleted ones go, and the copy takes the change's revision
   * (adapter.ts, `mergeChange`).
   *
   * The whole tree is asked for instead when the answer says to
   * (`changed: null`: somebody else changed the tree in the same instant),
   * and after patching when revisions were skipped (the change was made on
   * a newer revision than the copy's: somebody else's change lies between).
   */
  apply(change: Change): void {
    const index = this.index;
    if (index === null) return;
    // seq 0 changed nothing; a copy already at or past the change has it.
    if (change.seq === 0 || change.rev <= index.rev) return;
    const changed = change.changed;
    if (!changed) {
      void this.refresh();
      return;
    }
    const { index: next, dropped } = mergeChange(index, changed, change.rev);
    if (dropped > 0) console.warn(`tree: ${dropped} entries of a change were left out`);
    const skipped = change.rev !== index.rev + 1;
    this.index = next;
    if (skipped) void this.refresh();
  }

  /**
   * Asks the server for the tree; resolves when the copy is current. Calls
   * that come while one is under way are folded into one more request after
   * it, and resolve when that one is done: a caller that has just learnt the
   * tree moved (409 stale-revision) gets a copy fetched after it learnt it,
   * not the answer to a request that left before.
   */
  refresh(): Promise<void> {
    if (this.#pending) {
      this.#again ??= this.#pending.then(() => {
        this.#again = null;
        return this.refresh();
      });
      return this.#again;
    }
    this.#pending = this.#fetch().finally(() => {
      this.#pending = null;
    });
    return this.#pending;
  }

  async #fetch(): Promise<void> {
    const first = this.index === null;
    if (first) this.status = 'loading';
    try {
      const answer = await this.#env.api.tree(this.#etag);
      if (answer.changed) {
        const { index, dropped } = adaptViewModel(answer.model);
        if (dropped > 0) console.warn(`tree: ${dropped} entries of the answer were left out`);
        // An answer that left the server before a change this page has
        // already patched in (apply) is older than the copy: it is not
        // taken, and the next refresh asks again.
        if (this.index === null || index.rev >= this.index.rev) {
          this.index = index;
          this.#etag = answer.etag;
        }
      }
      this.status = 'ready';
      this.failure = null;
      this.stale = false;
    } catch (error) {
      if (error instanceof ApiError && error.status === 401) {
        this.reset();
        this.#env.onSignedOut();
        return;
      }
      const code = error instanceof TypeError ? 'internal' : errorCode(error);
      if (this.index === null) {
        this.status = 'failed';
        this.failure = code;
      } else {
        this.stale = true;
      }
    }
  }
}
