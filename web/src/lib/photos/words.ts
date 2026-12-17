// What the photo screens say (docs/API.md, the errors of "POST
// /api/media/upload", handled inside the app rather than on an error page).
// Every refusal a family member can meet gets its own sentence
// that says what happened and what to do next, and the screen offers the
// one thing that helps:
//
//   choose  the picture itself is refused: choose another one (or another
//           copy of it); sending it again cannot help
//   retry   "Próbálja újra" sends the same file again, without choosing it
//           again (or only attaches it, when the server has kept it)
//   auto    the server is busy or the account sent many photos in a short
//           time: the page waits as long as the server said and sends it
//           again by itself, saying so, a few times at most
//   wait    nothing to press now (too many photos nobody was given, the tree
//           is read-only, the account may not change the tree)
//   signin  the session ended: the chosen file cannot be kept over a new
//           sign-in, which the screen says kindly before it goes
import { ApiError, NetworkError } from '../api';
import type { MessageKey } from '../i18n';
import type { Refusal } from './sniff';

/** A failed upload or attachment, as the photo screen keeps it. */
export interface PhotoFailure {
  /** The API's code; 'network' when no answer came; 'internal' for a fault of the page. */
  code: string;
  /** HTTP status, when an answer came (nginx's own 413 has no code of the API). */
  status?: number;
  /** `photo-format`'s kind of file. */
  kind?: string;
  /** The server kept the photo but could not attach it: attach this id, do not send it again. */
  photo?: string;
  /** Seconds to wait (`retryAfter`). */
  retryAfter?: number;
  /** `field` of a refusal (`photo` on an attachment: no such stored photo). */
  field?: string;
}

export type Remedy = 'choose' | 'retry' | 'auto' | 'wait' | 'signin';

/** A refusal or failure as the photo screen keeps it. */
export function photoFailure(error: unknown): PhotoFailure {
  if (error instanceof NetworkError) return { code: 'network' };
  if (!(error instanceof ApiError)) {
    console.error(error);
    return { code: 'internal' };
  }
  const failure: PhotoFailure = { code: error.code, status: error.status };
  const { kind, photo, field } = error.fields;
  if (typeof kind === 'string') failure.kind = kind;
  if (typeof photo === 'string' && /^[0-9a-f]{64}$/.test(photo)) failure.photo = photo;
  if (typeof field === 'string') failure.field = field;
  const wait = error.number('retryAfter');
  if (wait !== undefined && wait > 0) failure.retryAfter = wait;
  return failure;
}

/** The page's own refusal before sending, in the same shape. */
export function refusalFailure(refusal: Refusal): PhotoFailure {
  return refusal.code === 'photo-format'
    ? { code: refusal.code, kind: refusal.kind }
    : { code: refusal.code };
}

/** The kinds of file `photo-format` names, each with its own sentence. */
type FormatKind = 'heif' | 'avif' | 'gif' | 'tiff' | 'bmp' | 'svg' | 'pdf' | 'unknown';
const KINDS: readonly FormatKind[] = [
  'heif',
  'avif',
  'gif',
  'tiff',
  'bmp',
  'svg',
  'pdf',
  'unknown',
];

/** Codes after which the page may send again by itself. */
const AUTO = new Set(['photo-busy', 'rate-limited']);
/** The longest wait the page sits out by itself; beyond it the family presses "Próbálja újra". */
export const AUTO_WAIT_MAX = 60;
/** How many times in a row the page sends again by itself. */
export const AUTO_TRIES = 3;
/** The wait when the server named none (nginx's own 429 says nothing). */
export const DEFAULT_WAIT = 5;

/** What the screen offers after the failure; `tries`: how many times it was sent again by itself already. */
export function remedy(failure: PhotoFailure, tries = 0): Remedy {
  switch (failure.code) {
    case 'photo-empty':
    case 'photo-too-large':
    case 'photo-format':
    case 'photo-unsupported':
    case 'photo-too-many-pixels':
    case 'photo-damaged':
      return 'choose';
    case 'not-signed-in':
      return 'signin';
    case 'photo-unattached':
    case 'forbidden':
    case 'needs-admin':
      // A photo the server keeps can be attached once an administrator has
      // put the tree right: "Próbálja újra" stays for then.
      return failure.photo !== undefined ? 'retry' : 'wait';
    case 'not-found':
      // The person was deleted meanwhile; an attachment whose stored photo
      // has gone sends the file again (the screen does that by itself).
      return failure.field === 'photo' ? 'retry' : 'wait';
    case 'invalid-input':
      return 'wait';
    default:
      if (failure.status === 413) return 'choose';
      if (AUTO.has(failure.code) && tries < AUTO_TRIES && waitOf(failure) <= AUTO_WAIT_MAX) {
        return 'auto';
      }
      return 'retry';
  }
}

/** Seconds to wait before sending again by itself. */
export function waitOf(failure: PhotoFailure): number {
  return Math.max(1, Math.ceil(failure.retryAfter ?? DEFAULT_WAIT));
}

/** The sentence for a failure: what happened and what to do next. */
export function failureKey(failure: PhotoFailure): MessageKey {
  switch (failure.code) {
    case 'photo-empty':
      return 'photo.error.empty';
    case 'photo-too-large':
      return 'photo.error.tooLarge';
    case 'photo-format': {
      const kind = KINDS.find((known) => known === failure.kind) ?? 'unknown';
      return `photo.error.${kind}`;
    }
    case 'photo-unsupported':
      return 'photo.error.unsupported';
    case 'photo-too-many-pixels':
      return 'photo.error.tooManyPixels';
    case 'photo-damaged':
      return 'photo.error.damaged';
    case 'photo-timeout':
    case 'photo-out-of-memory':
      return 'photo.error.timeout';
    case 'photo-busy':
      return 'photo.error.busy';
    case 'photo-unattached':
      return 'photo.error.unattached';
    case 'rate-limited':
      return 'photo.error.rate';
    case 'storage-full':
      return failure.photo !== undefined ? 'photo.error.notAttached' : 'photo.error.storageFull';
    case 'needs-admin':
      return failure.photo !== undefined ? 'photo.error.readOnlyKept' : 'photo.error.readOnly';
    case 'forbidden':
      return 'photo.error.forbidden';
    case 'not-found':
      return failure.field === 'photo' ? 'photo.error.notAttached' : 'photo.error.personGone';
    case 'not-signed-in':
      return 'photo.error.signedOut';
    case 'unavailable':
      // Not the API's answer: nginx's own page. 502–504 while the server
      // restarts (or is too slow to answer): wait, then send it again.
      if (failure.status === 413) return 'photo.error.tooLarge';
      if (failure.status !== undefined && failure.status >= 502 && failure.status <= 504) {
        return 'photo.error.restarting';
      }
      return 'photo.error.network';
    case 'network':
    case 'body-incomplete':
      return failure.status === 413 ? 'photo.error.tooLarge' : 'photo.error.network';
    default:
      if (failure.status === 413) return 'photo.error.tooLarge';
      return failure.photo !== undefined ? 'photo.error.notAttached' : 'photo.error.failed';
  }
}

/** What an upload in progress says ("Feltöltés… 40%", "A kép feldolgozása…"). */
export type Progress =
  | { stage: 'checking' | 'converting' | 'processing' | 'attaching' }
  | { stage: 'sending'; sent: number; total: number };

/** The share of the bytes sent, in whole percent: 0 to 100, never ahead of the browser. */
export function percent(sent: number, total: number): number {
  if (!(total > 0)) return 0;
  return Math.max(0, Math.min(100, Math.floor((sent / total) * 100)));
}

export function progressWords(progress: Progress): { key: MessageKey; values: { n?: number } } {
  switch (progress.stage) {
    case 'checking':
      return { key: 'photo.progress.checking', values: {} };
    case 'converting':
      return { key: 'photo.progress.converting', values: {} };
    case 'sending':
      return {
        key: 'photo.progress.sending',
        values: { n: percent(progress.sent, progress.total) },
      };
    case 'processing':
      return { key: 'photo.progress.processing', values: {} };
    case 'attaching':
      return { key: 'photo.progress.attaching', values: {} };
  }
}
