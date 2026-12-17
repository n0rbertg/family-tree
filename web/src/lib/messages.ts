// From the API's error codes to the texts the page shows. The server sends
// codes and no prose (docs/API.md); a code without a text of its own gets the
// general "that did not work" message.
import { ApiError } from './api';
import { format, t, type Lang, type MessageKey } from './i18n';

/** What an action of the page reports when it did not work. */
export interface Failure {
  /** The API's code, 'network' or 'internal'. */
  code: string;
  /** The numbers that came with the code (`min`, `max`, `retryAfter`). */
  values: Readonly<Record<string, number>>;
  /** `field` of an `invalid-input`: which field the server refused. */
  field?: string;
}

export function failure(code: string, error?: unknown): Failure {
  const values: Record<string, number> = {};
  let field: string | undefined;
  if (error instanceof ApiError) {
    for (const [name, value] of Object.entries(error.fields)) {
      if (typeof value === 'number') values[name] = value;
    }
    if (typeof error.fields.field === 'string') field = error.fields.field;
  }
  return field === undefined ? { code, values } : { code, values, field };
}

const TEXTS: Readonly<Record<string, MessageKey>> = {
  network: 'error.network',
  unavailable: 'error.network',
  'rate-limited': 'error.rate',
  'too-many-attempts': 'error.rate',
  'wrong-password': 'error.wrongPassword',
  'password-too-short': 'error.passwordShort',
  'password-too-long': 'error.passwordLong',
  'password-weak': 'error.passwordWeak',
  'invalid-input': 'error.input',
  'fresh-link-required': 'error.freshLink',
};

/** The message for a failure, in the given language. */
export function failureText(lang: Lang, fail: Failure): string {
  const key = TEXTS[fail.code];
  return key === undefined ? t(lang, 'error.generic') : format(lang, key, fail.values);
}

/**
 * What a change of the tree that did not go through says (Mentés, a
 * deletion). Every code a family member can meet while editing has its own
 * sentence, which says what happened and what to do; all of them say that
 * what was typed is still there where that is so. `stale-revision` is said
 * by the form itself, with what changed meanwhile.
 */
const CHANGE_TEXTS: Readonly<Record<string, MessageKey>> = {
  network: 'change.error.network',
  unavailable: 'change.error.network',
  internal: 'change.error.generic',
  'stale-revision': 'change.error.stale',
  'needs-admin': 'change.error.needsAdmin',
  'storage-full': 'change.error.storageFull',
  'rate-limited': 'change.error.rate',
  forbidden: 'change.error.forbidden',
  'not-found': 'change.error.notFound',
  'invalid-input': 'change.error.input',
  'not-yours': 'delete.error.notYours',
  'step-up-required': 'delete.error.stepUp',
  'wrong-password': 'error.wrongPassword',
  'too-many-attempts': 'error.rate',
  'not-signed-in': 'change.error.signedOut',
  'body-too-large': 'change.error.input',
  // Not the server's: see SENT_BEFORE in lib/change.svelte.ts.
  'sent-before': 'change.error.sentBefore',
};

/**
 * No answer came (no connection, a 502 of nginx, a failure of the server):
 * the change may have been made all the same. Sending it again is safe
 * (Changes.change), so these are the failures "Próbálja újra" is for.
 */
const UNCERTAIN = new Set(['network', 'unavailable', 'internal']);

export function isUncertain(code: string): boolean {
  return UNCERTAIN.has(code);
}

/** Pressing the same button again a little later can help: the button says "Próbálja újra". */
export function isRetryable(code: string): boolean {
  return UNCERTAIN.has(code) || code === 'rate-limited';
}

export function changeFailureText(lang: Lang, fail: Failure): string {
  if (fail.code === 'rate-limited' && (fail.values.retryAfter ?? 0) > 0) {
    return format(lang, 'change.error.rateWait', { n: Math.ceil(fail.values.retryAfter ?? 1) });
  }
  const key = CHANGE_TEXTS[fail.code] ?? 'change.error.generic';
  return format(lang, key, fail.values);
}

/**
 * What adding a relative that did not go through says (docs/API.md, the
 * relatives table): the refusals of the relationship rules, each with what
 * to do next; anything else as any other change.
 */
const ADD_TEXTS: Readonly<Record<string, MessageKey>> = {
  cycle: 'add.error.cycle',
  'already-linked': 'add.error.alreadyLinked',
  'not-linked': 'add.error.notLinked',
  'family-full': 'add.error.familyFull',
  'choose-family': 'add.error.chooseFamily',
  'both-have-parents': 'add.error.bothHaveParents',
};

export function addFailureText(lang: Lang, fail: Failure): string {
  const key = ADD_TEXTS[fail.code];
  return key === undefined ? changeFailureText(lang, fail) : t(lang, key);
}

/** Removing a relationship or setting a marriage that did not go through. */
const RELATION_TEXTS: Readonly<Record<string, MessageKey>> = {
  'not-linked': 'rel.error.notLinked',
  'not-found': 'rel.error.notLinked',
};

export function relationFailureText(lang: Lang, fail: Failure): string {
  const key = RELATION_TEXTS[fail.code];
  return key === undefined ? changeFailureText(lang, fail) : t(lang, key);
}

/** What an undo that did not go through says. */
const UNDO_TEXTS: Readonly<Record<string, MessageKey>> = {
  'nothing-to-undo': 'undo.error.nothing',
  'not-yours': 'undo.error.nothing',
  'undo-conflict': 'undo.error.conflict',
  cycle: 'undo.error.cycle',
  'photo-gone': 'undo.error.photoGone',
};

export function undoFailureText(lang: Lang, fail: Failure): string {
  const key = UNDO_TEXTS[fail.code];
  return key === undefined ? changeFailureText(lang, fail) : t(lang, key);
}
