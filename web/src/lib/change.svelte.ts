// The one way every change of the tree goes (docs/API.md, "The tree,
// revisions and undo" and "Changing the tree"). A form hands `run` the
// request (which carries the `rev` the form was read at); this layer
//
//   - lets one change be under way at a time: a second press of Mentés
//     while the first is being sent does nothing;
//   - patches the page's copy of the tree with the answer's `changed`
//     (TreeStore.apply), or fetches the tree when the answer says to;
//   - keeps the last change saved on this page for the "Mentve ·
//     Visszavonás" bar, which stays until the next save;
//   - turns every refusal into a Failure the form can put into words, and
//     does what each one needs on the page's side:
//       409 stale-revision  the tree is fetched again before the form is
//                           told, so that it can say what changed and the
//                           next press goes against the new revision;
//       401                 the session-ended path of the app (the address
//                           is remembered for after the next sign-in; the
//                           form's draft is kept by the form);
//       503 needs-admin     the tree is marked read-only for every screen;
//       404                 the person is gone: the copy is fetched again;
//       507, 429, a network failure, 502 and the like: words only;
//   - makes sending a change again safe (`change`): a change whose answer did
//     not come (no connection, a 502 from nginx) may have been made all the
//     same, so the next press sends exactly the same request again, with the
//     same revision and the same request id, and the server answers it from
//     the first sending instead of making it twice (docs/API.md, "The tree,
//     revisions and undo"). The server knows a request by its id alone, so
//     the same id never goes with other contents: a form keeps its fields
//     as they were sent while such a change is open (`isOpen`), and should
//     other contents come all the same, the open change is settled first
//     and the newer contents are not sent under its id;
//   - keeps such a change beyond the page when its form asks for it
//     (`resume`: adding a relative, editing a person): written into this
//     browser before it is sent (lib/drafts.ts, beside the form's draft),
//     removed once it has had an answer that settles it or is dropped on
//     purpose. A reload, a new tab or the next sign-in after the session
//     ended gets it back, so that the form comes back locked with "Próbálja
//     újra", which sends the same request again. Signing out (`reset`) clears
//     only what the page holds: the kept change waits for the same account,
//     and goes with the drafts when another account signs in;
//   - says what an undo did, wherever it was pressed: "Visszavonva." on the
//     bar, also when it was pressed on the "Utolsó módosítás" line; a refused
//     undo stays on the bar with its reason, and the copy of the tree is
//     fetched again so that the page shows the change that came between.
//
// The text typed into a form is never in here: a failure leaves the form as
// it was (and its draft in place), so that nothing is lost.
import { ApiError, errorCode, type Change } from './api';
import { failure, isUncertain, type Failure } from './messages';
import type { ChangeFacts } from './undo-confirm';

/**
 * What a change was, for the words of the bar: a person's own data
 * ("Mentve: X adatai."), their relationships, a relative added or an existing
 * person linked, a person deleted.
 */
export type SavedKind =
  | 'saved'
  | 'relations'
  | 'deleted'
  | 'added'
  | 'linked'
  // A person's photos: one added, their order or main photo, one removed.
  | 'photo'
  | 'photos'
  | 'photoRemoved';

/** The revision and the request id a change is sent with (see Changes.change). */
export interface Attempt {
  rev: number;
  request: string;
}

/** A change whose answer did not come, as it was sent. */
interface OpenChange {
  /** What was sent besides the revision and the request id (as JSON). */
  body: string;
  send: (attempt: Attempt) => Promise<Change>;
  kind: SavedKind;
  name: string;
  returnTo: string | undefined;
  facts: ChangeFacts | undefined;
}

/** A change as it is kept in this browser (lib/drafts.ts): enough to send it again as it was. */
export interface KeptChange {
  rev: number;
  request: string;
  /** The body besides the revision and the request id, as JSON. */
  body: string;
  kind: SavedKind;
  name: string;
  returnTo?: string | undefined;
}

/** Where the changes of the account signed in are kept beyond the page (lib/drafts.ts, `keptChanges`). */
export interface KeptChanges {
  save(key: string, kept: KeptChange): void;
  load(key: string): unknown;
  drop(key: string): void;
}

const KINDS: readonly SavedKind[] = [
  'saved',
  'relations',
  'deleted',
  'added',
  'linked',
  'photo',
  'photos',
  'photoRemoved',
];

function isKeptChange(value: unknown): value is KeptChange {
  if (typeof value !== 'object' || value === null) return false;
  const kept = value as Record<string, unknown>;
  return (
    typeof kept.rev === 'number' &&
    Number.isInteger(kept.rev) &&
    kept.rev >= 0 &&
    typeof kept.request === 'string' &&
    /^[A-Za-z0-9_-]{1,64}$/.test(kept.request) &&
    typeof kept.body === 'string' &&
    isRecord(parseBody(kept.body)) &&
    KINDS.includes(kept.kind as SavedKind) &&
    typeof kept.name === 'string' &&
    (kept.returnTo === undefined || typeof kept.returnTo === 'string')
  );
}

/** A JSON object (not null, not a list): the only shape a change's body has. */
function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function parseBody(json: string): unknown {
  if (json === '') return undefined;
  try {
    return JSON.parse(json) as unknown;
  } catch {
    return undefined;
  }
}

/**
 * Answers that say nothing about whether an earlier sending of the same
 * request was made: they come before the server looks the request id up
 * (the session ended, the account may not change the tree now, the edit
 * limit, the admin password window). After one of them a change that was
 * open stays open, and one that was not stays closed.
 */
const BEFORE_THE_ID = new Set([
  'not-signed-in',
  'rate-limited',
  'forbidden',
  'step-up-required',
  'not-yours',
  'cross-origin',
  'request-header-missing',
]);

/** After this answer the change may still have been made, or the answer does not tell. */
function leavesOpen(code: string): boolean {
  return isUncertain(code) || BEFORE_THE_ID.has(code);
}

/**
 * Not a code of the server: a change whose answer had been lost was sent
 * again and went through, while the form already held newer contents,
 * which are not saved yet.
 */
export const SENT_BEFORE = 'sent-before';

/** Undo refusals that pressing again cannot mend. */
const FINAL_UNDO = new Set(['nothing-to-undo', 'undo-conflict', 'cycle', 'photo-gone']);

/** A fresh id for a request (docs/API.md: 1–64 of A–Z a–z 0–9 - _). */
export function newRequestId(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

/** The bar under the top bar after a save: "Mentve." and its undo. */
export interface Saved {
  /** The undo handle of the change. */
  seq: number;
  kind: SavedKind;
  /** The name of the person it was about (for "Törölve: …"). */
  name: string;
  /** Taken back with its "Visszavonás". */
  undone: boolean;
  /**
   * The undo was refused: the reason is said on the bar. With `final` it
   * cannot be taken back any more and the button is gone.
   */
  failure?: Failure | null | undefined;
  final?: boolean | undefined;
  /**
   * The bar was put up by an undo pressed on the "Utolsó módosítás" line
   * (no save of this page): it says only what that undo did.
   */
  line?: boolean | undefined;
  /**
   * Who the tree is centred on again when the change is taken back while
   * the screen shows somebody the undo removes (a relative just added).
   */
  returnTo?: string | undefined;
  /**
   * The change in ids, when the words of `kind` would not say exactly what
   * an undo brings back (a relationship removed, a marriage set, which photo
   * operation it was): for the question before the undo
   * (lib/undo-confirm.ts).
   */
  facts?: ChangeFacts | undefined;
}

export type Outcome = { ok: true; change: Change } | { ok: false; failure: Failure };

export interface ChangeEnv {
  /** The page's copy of the tree. */
  store: { apply(change: Change): void; refresh(): Promise<void> };
  /** The session has ended (401). */
  onSignedOut(): void;
  /** The tree is read-only until an administrator repairs it (503 needs-admin). */
  onReadOnly(): void;
  /** `POST /api/undo`. */
  undo(seq: number): Promise<Change>;
  /**
   * Where the changes of the account signed in now are kept beyond the
   * page; null or absent: nobody is signed in, or the browser keeps nothing.
   */
  kept?: () => KeptChanges | null;
}

export class Changes {
  /** A change (or an undo) is on its way to the server. */
  busy = $state(false);
  /** The last change saved on this page; null before the first and after signing out. */
  saved = $state<Saved | null>(null);
  /**
   * Changes whose answer did not come, by the caller's key: they are sent
   * again exactly so (same revision, same request id).
   */
  open = $state<Record<string, Attempt>>({});
  /** Counts the undos that went through, so that a screen can move the focus to what they say. */
  undos = $state(0);
  /** What each open change sent, by the same key as `open`. */
  #sent: Partial<Record<string, OpenChange>> = {};
  /** The keys whose changes are kept beyond the page (`resume`). */
  #kept: Partial<Record<string, true>> = {};
  /** Counts the sign-outs: an answer that comes after one does not reopen anything on the page. */
  #session = 0;
  readonly #env: ChangeEnv;

  constructor(env: ChangeEnv) {
    this.#env = env;
  }

  /**
   * Sends one change. null: another one is under way, and this press did
   * nothing. `kind` and `name` are for the bar.
   */
  async run(
    send: () => Promise<Change>,
    kind: SavedKind = 'saved',
    name = '',
    returnTo?: string,
    facts?: ChangeFacts,
  ): Promise<Outcome | null> {
    if (this.busy) return null;
    this.busy = true;
    try {
      const change = await send();
      this.#env.store.apply(change);
      // An answer without the records (a request sent again, answered
      // from its first sending; somebody else's change in the same
      // instant): the form is told once the copy has them, so that the
      // screen it goes to shows the person it added.
      if (change.seq > 0 && !change.changed) await this.#env.store.refresh();
      if (change.seq > 0) {
        this.saved = { seq: change.seq, kind, name, undone: false, returnTo, facts };
      }
      return { ok: true, change };
    } catch (error) {
      return { ok: false, failure: await this.#refused(error) };
    } finally {
      this.busy = false;
    }
  }

  /**
   * Sends one change in a way that can be repeated safely. `key` names the
   * change for the caller (the form and what it is about); `rev` is the
   * revision the caller would send; `body` is what `send` sends besides the
   * revision and the request id. While an earlier sending of the same key
   * has no answer (no connection, 502), its revision and request id are used
   * again whatever `rev` says now: the server then either makes the change
   * (it never arrived) or answers it from the first sending (it did). After
   * any answer the next sending is a new request.
   *
   * The server knows a request by its id alone, so other contents are never
   * sent under an open id (the form should not have allowed them: it keeps
   * its fields while `isOpen`). Should they come all the same, the open
   * change is sent again as it was first: if it goes through, the answer is
   * the failure SENT_BEFORE (the newer contents are not saved; the bar shows
   * the change that was); if it is refused, it was never made, and the newer
   * contents are sent as a new change.
   */
  async change(
    key: string,
    rev: number,
    body: unknown,
    send: (attempt: Attempt) => Promise<Change>,
    kind: SavedKind = 'saved',
    name = '',
    returnTo?: string,
    facts?: ChangeFacts,
  ): Promise<Outcome | null> {
    if (this.busy) return null;
    const json = JSON.stringify(body) ?? '';
    const earlier = this.#sent[key];
    const attempt = this.open[key];
    if (attempt !== undefined && earlier !== undefined && earlier.body !== json) {
      const settled = await this.#send(key, attempt, earlier);
      if (settled === null) return null;
      if (settled.ok) return { ok: false, failure: { code: SENT_BEFORE, values: {} } };
      if (leavesOpen(settled.failure.code)) return settled;
    }
    const sending: OpenChange = { body: json, send, kind, name, returnTo, facts };
    return this.#send(key, this.open[key] ?? { rev, request: newRequestId() }, sending);
  }

  /**
   * Sends `attempt`; it is open afterwards if no answer came, and stays as
   * it was after an answer that does not tell (`leavesOpen`). A change of a
   * kept key is written into this browser before it goes, for the account
   * signed in at that moment.
   */
  async #send(key: string, attempt: Attempt, sending: OpenChange): Promise<Outcome | null> {
    if (this.busy) return null;
    const session = this.#session;
    const wasOpen = key in this.open;
    const kept = this.#kept[key] ? (this.#env.kept?.() ?? null) : null;
    kept?.save(key, {
      ...attempt,
      body: sending.body,
      kind: sending.kind,
      name: sending.name,
      returnTo: sending.returnTo,
    });
    const outcome = await this.run(
      () => sending.send(attempt),
      sending.kind,
      sending.name,
      sending.returnTo,
      sending.facts,
    );
    if (outcome === null) return null;
    const code = outcome.ok ? null : outcome.failure.code;
    if (code !== null && isUncertain(code)) {
      // The page holds it only for whoever was signed in when it went.
      if (session === this.#session) {
        this.open[key] = attempt;
        this.#sent[key] = sending;
      }
    } else if (code !== null && BEFORE_THE_ID.has(code)) {
      if (!wasOpen) kept?.drop(key);
    } else {
      if (session === this.#session) {
        delete this.open[key];
        delete this.#sent[key];
      }
      kept?.drop(key);
    }
    return outcome;
  }

  /**
   * A form that keeps its change beyond the page starts with this: from
   * now on a change of `key` is written into this browser before it is
   * sent, and one that was kept (after a reload, in another tab, before the
   * session ended) is open again on the page, to be sent again as it was
   * with `retry` (the request built from the body kept, by `resend`). The
   * answer is the body of the open change, so that the form can show what
   * was sent; null when none is open.
   *
   * `accept` says whether a kept body is one this form can show and send
   * again (a record of an older version of the app, or one changed by hand,
   * may not be): one it refuses is dropped, and the form opens free.
   */
  resume<B>(
    key: string,
    resend: (attempt: Attempt, body: B) => Promise<Change>,
    accept: (body: unknown) => body is B = isRecord as (body: unknown) => body is B,
  ): { body: B } | null {
    this.#kept[key] = true;
    const open = this.#sent[key];
    if (key in this.open && open !== undefined) {
      const body = parseBody(open.body);
      return accept(body) ? { body } : null;
    }
    const kept = this.#env.kept?.() ?? null;
    const found = kept?.load(key) ?? null;
    if (found === null) return null;
    const body = isKeptChange(found) ? parseBody(found.body) : undefined;
    if (!isKeptChange(found) || !accept(body)) {
      kept?.drop(key);
      return null;
    }
    this.open[key] = { rev: found.rev, request: found.request };
    this.#sent[key] = {
      body: found.body,
      send: (attempt) => resend(attempt, body),
      kind: found.kind,
      name: found.name,
      returnTo: found.returnTo,
      // Only the changes of the relations and photo screens carry facts, and they are not kept.
      facts: undefined,
    };
    return { body };
  }

  /**
   * "Próbálja újra" of a form whose change is open: it is sent again exactly
   * as it was first sent (same revision, request id and body), whatever the
   * form would build from the tree now; null when nothing of `key` is open,
   * or another change is under way.
   */
  async retry(key: string): Promise<Outcome | null> {
    const attempt = this.open[key];
    const sent = this.#sent[key];
    if (attempt === undefined || sent === undefined) return null;
    return this.#send(key, attempt, sent);
  }

  /**
   * The form of an open change was left with its contents dropped on
   * purpose: it is not sent again. It may have been made, so the copy of
   * the tree is fetched again to show whether it was.
   */
  forget(key: string): void {
    if (this.#kept[key]) this.#env.kept?.()?.drop(key);
    if (!(key in this.open)) return;
    delete this.open[key];
    delete this.#sent[key];
    void this.#env.store.refresh();
  }

  /** An earlier sending of `key` got no answer: the next press sends it again as it was. */
  isOpen(key: string): boolean {
    return key in this.open;
  }

  /**
   * Takes back one of the caller's own changes (`seq`: from the bar, or
   * from the person's `lastChange`). "There is nothing to undo any more"
   * comes back as the failure `nothing-to-undo`, whichever of the server's
   * two codes said it.
   */
  async undo(seq: number, name = ''): Promise<Outcome | null> {
    if (this.busy) return null;
    this.busy = true;
    try {
      const change = await this.#env.undo(seq);
      this.#env.store.apply(change);
      const undone = change.undone ?? seq;
      if (this.saved !== null && this.saved.seq === undone) {
        this.saved = { ...this.saved, undone: true, failure: null };
      } else {
        // Pressed on the "Utolsó módosítás" line (after a reload, on another
        // device): the bar says what was done all the same.
        this.saved = { seq: undone, kind: 'saved', name, undone: true, line: true };
      }
      this.undos += 1;
      return { ok: true, change };
    } catch (error) {
      const refused = await this.#refused(error);
      const code = refused.code === 'not-yours' ? 'nothing-to-undo' : refused.code;
      const fail = { ...refused, code };
      const final = FINAL_UNDO.has(code);
      if (this.saved !== null && this.saved.seq === seq) {
        // The bar stays and says why; the button goes when pressing again cannot help.
        this.saved = { ...this.saved, failure: fail, final: final || this.saved.final };
      } else {
        // Pressed on the "Utolsó módosítás" line, which may go with the
        // fresh copy: the reason is said where it stays.
        this.saved = {
          seq,
          kind: 'saved',
          name,
          undone: false,
          failure: fail,
          final: true,
          line: true,
        };
      }
      // Something came between: the page shows it (and the "Utolsó
      // módosítás" line its own state) from a fresh copy of the tree.
      if (final) void this.#env.store.refresh();
      return { ok: false, failure: fail };
    } finally {
      this.busy = false;
    }
  }

  /**
   * Signing out, or another account: the bar belongs to the account that
   * saved, and the page forgets the open changes. Those kept in this browser
   * stay for the same account's next sign-in (lib/drafts.ts says when they go).
   */
  reset(): void {
    this.#session += 1;
    this.saved = null;
    this.open = {};
    this.#sent = {};
  }

  async #refused(error: unknown): Promise<Failure> {
    if (error instanceof ApiError) {
      if (error.status === 401) {
        this.#env.onSignedOut();
        return failure('not-signed-in', error);
      }
      switch (error.code) {
        case 'stale-revision':
          // The tree is current again before the form says so: what it
          // shows next, and the next press, are against the new revision.
          await this.#env.store.refresh();
          break;
        case 'needs-admin':
          this.#env.onReadOnly();
          break;
        case 'not-found':
          void this.#env.store.refresh();
          break;
      }
    }
    return failure(errorCode(error), error);
  }
}
