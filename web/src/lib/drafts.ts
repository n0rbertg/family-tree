// Unsaved text of a form, kept in this browser, so that unsaved text
// survives reloads, sign-in and failed saves.
//
// - Where: localStorage, so that it outlives a reload, a closed tab and a
//   sign-in in another tab (an invitation opened from a message often comes
//   up in a new one). Nothing leaves the browser.
// - Which: one draft per account, browser tab, form and person
//   (`ft.draft.<account>.<tab>.<form>.<person>`), with the person as the
//   form was read (`base`): a draft made against an older state of the
//   person is offered, not applied without asking (lib/edit, EditScreen).
//   Each tab keeps its own (the tab's id lives in sessionStorage, which a
//   reload keeps), so that two tabs on the same person never write over or
//   remove each other's text: when one of them saves, the other's text is
//   still there after a reload. A tab without a draft of its own takes over
//   the newest one of another tab (an invitation opened in a new tab finds
//   the text typed in the old one) and keeps it on under its own key.
// - Until when: a successful save or an explicit "discard" removes it; so
//   does signing out on purpose (About, "Kilépés"), which removes every
//   draft of the account. When another account signs in on this browser
//   (a shared computer), the drafts of every other account are removed
//   before anything is shown, so that nobody meets another's half-typed
//   text. A session that merely ended (401) keeps them: the same person
//   signs in again and finds the text. A draft untouched for 30 days goes
//   as well.
// - What else: the change a form sent whose answer may not have come
//   (lib/change.svelte.ts, `Changes.resume`): its revision, request id and
//   the exact body, kept beside the draft under the same account, tab and
//   person (`ft.draft.<account>.<tab>.sent-<change>.<person>`), so that after a
//   reload, in a new tab or after the next sign-in "Próbálja újra" sends the
//   same request again and the server answers it from the first sending. It
//   lives and goes by the same rules as a draft (expiry, the account's own
//   sign-out, another account signing in, another tab's taken over), and is
//   removed when its change has had an answer or is dropped on purpose.
export const DRAFT_PREFIX = 'ft.draft.';
export const DRAFT_DAYS = 30;
const DAY_MS = 24 * 60 * 60 * 1000;

/** The part of the Web Storage API the drafts use (the tests give a stand-in). */
export type DraftStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem' | 'key' | 'length'>;

export interface Draft<T> {
  /** The person as the form was read when the draft began. */
  base: T;
  /** What was typed. */
  fields: T;
  /** When it was last written (ms since 1970). */
  saved: number;
}

const safe = (part: string): boolean => /^[A-Za-z0-9_-]+$/.test(part);

/** A change kept beside the drafts (see `saveSent`): what it is is the change layer's business. */
interface SentRecord {
  sent: unknown;
  saved: number;
}

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;

const isDraftRecord = (value: Record<string, unknown>): boolean =>
  isObject(value.base) && isObject(value.fields);

const isSentRecord = (value: Record<string, unknown>): boolean => isObject(value.sent);

/**
 * Where a change of the change layer is kept: its key ("add:I28:child",
 * "edit:I5": what it does, whom it is about, the rest) as the form and the
 * person of a draft ("sent-add-child", "I28"). null: a key that cannot be
 * kept (then it lasts as long as the page).
 */
function sentPlace(change: string): { form: string; person: string } | null {
  const [what, person, ...rest] = change.split(':');
  if (what === undefined || person === undefined) return null;
  const form = ['sent', what, ...rest].join('-');
  return safe(form) && safe(person) ? { form, person } : null;
}

export class Drafts {
  readonly #storage: DraftStorage | null;
  readonly #now: () => number;
  readonly #tab: string | null;
  /** Own key → the key of another tab's draft that this tab took over. */
  readonly #adopted = new Map<string, string>();

  /** `tab`: this browser tab's id (null: one draft per form for the whole browser). */
  constructor(
    storage: DraftStorage | null,
    now: () => number = Date.now,
    tab: string | null = null,
  ) {
    this.#storage = storage;
    this.#now = now;
    this.#tab = tab !== null && safe(tab) ? tab : null;
  }

  #key(account: string, form: string, person: string): string | null {
    if (!safe(account) || !safe(form) || !safe(person)) return null;
    return this.#tab === null
      ? `${DRAFT_PREFIX}${account}.${form}.${person}`
      : `${DRAFT_PREFIX}${account}.${this.#tab}.${form}.${person}`;
  }

  /** Keeps what was typed. A storage that is full or switched off keeps nothing, silently. */
  save<T>(account: string, form: string, person: string, base: T, fields: T): void {
    const draft: Draft<T> = { base, fields, saved: this.#now() };
    this.#write(this.#key(account, form, person), draft);
  }

  /**
   * The draft of this form, if there is one that can be read and is not too
   * old: this tab's own, else the newest of another tab of this browser.
   */
  load<T>(account: string, form: string, person: string): Draft<T> | null {
    return this.#find(account, form, person, isDraftRecord) as Draft<T> | null;
  }

  /** The draft is saved or dropped on purpose: this tab's, and the one it took over. */
  discard(account: string, form: string, person: string): void {
    this.#drop(this.#key(account, form, person));
  }

  /**
   * Keeps a change that is on its way or got no answer (`change` is the
   * change layer's key for it, `sent` what the change layer needs to send it
   * again), beside the drafts and by their rules.
   */
  saveSent(account: string, change: string, sent: object): void {
    const place = sentPlace(change);
    if (place === null) return;
    const record: SentRecord = { sent, saved: this.#now() };
    this.#write(this.#key(account, place.form, place.person), record);
  }

  /** A change kept with saveSent (this tab's, else the newest of another tab), or null. */
  loadSent(account: string, change: string): unknown {
    const place = sentPlace(change);
    if (place === null) return null;
    const record = this.#find(account, place.form, place.person, isSentRecord) as SentRecord | null;
    return record === null ? null : record.sent;
  }

  /** The change had its answer, or was dropped on purpose. */
  dropSent(account: string, change: string): void {
    const place = sentPlace(change);
    if (place === null) return;
    this.#drop(this.#key(account, place.form, place.person));
  }

  /** Signing out on purpose: every draft of the account goes. */
  forget(account: string): void {
    this.#sweep((owner) => owner === account);
  }

  /** An account signed in: the drafts of every other account go (a shared computer). */
  keepOnly(account: string): void {
    this.#sweep((owner) => owner !== account);
  }

  #write(key: string | null, record: object): void {
    if (key === null || this.#storage === null) return;
    try {
      this.#storage.setItem(key, JSON.stringify(record));
    } catch {
      // full or switched off: the form still holds the text while it is open
      return;
    }
    // A record taken over from another tab now lives on under this tab's key.
    const adopted = this.#adopted.get(key);
    if (adopted !== undefined) {
      this.#remove(adopted);
      this.#adopted.delete(key);
    }
  }

  #find(
    account: string,
    form: string,
    person: string,
    valid: (record: Record<string, unknown>) => boolean,
  ): object | null {
    const key = this.#key(account, form, person);
    if (key === null || this.#storage === null) return null;
    this.#adopted.delete(key);
    const own = this.#read(key, valid);
    if (own !== null) return own;
    let newest: { key: string; record: { saved: number } } | null = null;
    for (const other of this.#keys()) {
      if (other === key) continue;
      const parts = other.slice(DRAFT_PREFIX.length).split('.');
      const ours =
        parts[0] === account &&
        (parts.length === 3 || parts.length === 4) &&
        parts[parts.length - 2] === form &&
        parts[parts.length - 1] === person;
      if (!ours) continue;
      const record = this.#read(other, valid);
      if (record !== null && (newest === null || record.saved > newest.record.saved)) {
        newest = { key: other, record };
      }
    }
    if (newest === null) return null;
    this.#adopted.set(key, newest.key);
    return newest.record;
  }

  #drop(key: string | null): void {
    if (key === null) return;
    this.#remove(key);
    const adopted = this.#adopted.get(key);
    if (adopted !== undefined) {
      this.#remove(adopted);
      this.#adopted.delete(key);
    }
  }

  #read(
    key: string,
    valid: (record: Record<string, unknown>) => boolean,
  ): { saved: number } | null {
    let raw: string | null;
    try {
      raw = this.#storage?.getItem(key) ?? null;
    } catch {
      return null;
    }
    if (raw === null) return null;
    try {
      const record = JSON.parse(raw) as unknown;
      if (
        isObject(record) &&
        typeof record.saved === 'number' &&
        this.#now() - record.saved <= DRAFT_DAYS * DAY_MS
      ) {
        if (valid(record)) return record as { saved: number };
        // The other kind of record (a draft, a change): not this one's to remove.
        if (isDraftRecord(record) || isSentRecord(record)) return null;
      }
    } catch {
      // unreadable: removed below
    }
    this.#remove(key);
    return null;
  }

  /** Every draft key of this browser. */
  #keys(): string[] {
    if (this.#storage === null) return [];
    const keys: string[] = [];
    try {
      for (let i = 0; i < this.#storage.length; i++) {
        const key = this.#storage.key(i);
        if (key !== null && key.startsWith(DRAFT_PREFIX)) keys.push(key);
      }
    } catch {
      return [];
    }
    return keys;
  }

  #sweep(drop: (owner: string) => boolean): void {
    const doomed = this.#keys().filter((key) =>
      drop(key.slice(DRAFT_PREFIX.length).split('.')[0] ?? ''),
    );
    for (const key of doomed) this.#remove(key);
  }

  #remove(key: string): void {
    try {
      this.#storage?.removeItem(key);
    } catch {
      // switched off: nothing was kept either
    }
  }
}

/**
 * The changes of the change layer kept by one account in this browser
 * (lib/change.svelte.ts, `KeptChanges`).
 */
export function keptChanges(drafts: Drafts, account: string) {
  return {
    save: (key: string, sent: object): void => drafts.saveSent(account, key, sent),
    load: (key: string): unknown => drafts.loadSent(account, key),
    drop: (key: string): void => drafts.dropSent(account, key),
  };
}

/** The drafts of this browser; none when the browser keeps nothing. */
export function browserDrafts(): Drafts {
  return new Drafts(localStorageOrNull(), Date.now, tabId());
}

function localStorageOrNull(): DraftStorage | null {
  try {
    return window.localStorage;
  } catch {
    return null; // switched off: drafts last as long as the form is open
  }
}

const TAB_KEY = 'ft.tab';

/** This tab's id, kept in sessionStorage (a reload keeps it, a new tab gets its own); null without it. */
function tabId(): string | null {
  try {
    const kept = window.sessionStorage.getItem(TAB_KEY);
    if (kept !== null && /^[a-z0-9]{6,16}$/.test(kept)) return kept;
    const made = Math.random().toString(36).slice(2, 12).padEnd(6, '0');
    window.sessionStorage.setItem(TAB_KEY, made);
    return made;
  } catch {
    return null;
  }
}
