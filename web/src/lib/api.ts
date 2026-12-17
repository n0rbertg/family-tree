// The page's side of the API (docs/API.md). Every answer is JSON; a refusal is
// `{"error":{"code":…}}` and becomes an ApiError that carries the code, which
// the page translates. Nothing here builds a URL from a name, a token or a
// search text: those travel in bodies only.
import type { Lang } from './i18n';
import type { ViewModel } from './tree/model';

export type Role = 'viewer' | 'editor' | 'admin';
export type TextSize = 'normal' | 'large';

export interface StepUp {
  /** The admin window is open on this device. */
  active: boolean;
  until?: string;
  remaining?: number;
  /** false: an administrator must set an admin password first. */
  hasPassword: boolean;
  /**
   * This device may set the account's first admin password: it signed in
   * with the invitation issued for that, less than a day ago. Absent on
   * every other device, which needs a new invitation to do so.
   */
  canSetPassword?: boolean;
}

/** `GET /api/me`: who is signed in on this device. */
export interface Me {
  account: { id: string; name: string; role: Role; lang: Lang; textSize: TextSize };
  /** The person in the tree this account is (an id such as "I1"), or null. */
  person: string | null;
  device: { id: string; label: string; created: string; lastSeen: string };
  stepUp: StepUp;
  tree: { state: 'ready' | 'empty' | 'needs-admin'; rev: number };
  /** Administrators only. */
  unreadNotices?: number;
}

/** `GET /api/public`: all the site says to somebody who is not signed in. */
export interface PublicInfo {
  initialised: boolean;
  lang: Lang;
  langs: Lang[];
}

export interface Contact {
  name: string;
  phone: string;
}

/** `POST /api/join`: the answer to a press of the join button. */
export type JoinAnswer =
  | { outcome: 'ok'; me: Me }
  | { outcome: 'expired' | 'device-limit'; name: string; contact?: Contact }
  | { outcome: 'disabled' | 'unknown' };

/**
 * The facts of a person as the API takes them (docs/API.md, "Dates and
 * facts"). Every field is optional: in an edit an absent field stays as it
 * is; "" removes a text, `{}` a date.
 */
export interface Facts {
  /** At most 60 characters. */
  given?: string;
  /** At most 60 characters; a person needs a given name or a surname. */
  surname?: string;
  /** Free text, at most 120 characters. */
  marriedName?: string;
  sex?: 'M' | 'F' | 'U';
  birth?: ApiDate;
  death?: ApiDate;
  /** true without a death date: died, date unknown; false: living (the death goes). */
  deceased?: boolean;
  /** At most 120 characters. */
  birthPlace?: string;
  deathPlace?: string;
  /** At most 32,768 characters, with line breaks. */
  note?: string;
}

/** The body of `POST /api/people/{id}/relatives`. */
export interface RelativeRequest {
  rev: number;
  /** The page's own id for this request: sending it again does not add twice (docs/API.md). */
  request?: string;
  relation: 'father' | 'mother' | 'spouse' | 'child' | 'sibling';
  /** A new person … */
  new?: Facts;
  /** … or somebody who is in the tree. Exactly one of the two. */
  existing?: string;
  family?: string;
  otherParent?: string;
  otherParentUnknown?: boolean;
}

/** What a change of the tree touched, in the shape of `GET /api/tree` (docs/API.md, "Change"). */
export interface ChangedRecords {
  persons: unknown[];
  families: unknown[];
  deletedPersons: string[];
  deletedFamilies: string[];
}

/** The answer to every change of the tree (docs/API.md, "The tree, revisions and undo"). */
export interface Change {
  /** The tree's revision now. */
  rev: number;
  /** The undo handle; 0: nothing was changed. */
  seq: number;
  person?: string;
  family?: string;
  /** null: somebody else changed the tree in the same instant; fetch it again. */
  changed?: ChangedRecords | null;
  /** Only in the answer to an undo: the seq taken back. */
  undone?: number;
  linked?: boolean;
}

/** A date as the API sends it: `{}` when not known, `{text}` for a form it does not edit. */
export interface ApiDate {
  qualifier?: 'exact' | 'about' | 'before' | 'after';
  y?: number;
  m?: number;
  d?: number;
  text?: string;
}

/** `GET /api/people/{id}`: everything about one person (the part the pages read). */
export interface PersonDetails {
  rev: number;
  person: {
    id: string;
    /** The permanent id (_UID): an import may give the same `id` to somebody else. */
    uid?: string;
    given: string;
    surname: string;
    marriedName: string;
    sex: 'M' | 'F' | 'U';
    birth: ApiDate;
    birthPlace: string;
    death: ApiDate;
    deathPlace: string;
    deceased: boolean;
    note: string;
    photos: { id: string; main: boolean }[];
    famc: string[];
    fams: string[];
  };
  /** The families the person is a partner in, with the marriage. */
  families?: {
    id: string;
    /** The other partner; null in a single-parent family. */
    partner: string | null;
    children: string[];
    married: boolean;
    marriage: ApiDate;
  }[];
  /** Who changed this person last; null if nobody has since the tree was imported. */
  lastChange?: LastChange | null;
  /** The caller may delete this person (a hint for the button; the route decides). */
  canDelete?: boolean;
}

/** "Utolsó módosítás: Ön, ma 10:42" (`GET /api/people/{id}`, `lastChange`). */
export interface LastChange {
  /** The handle of POST /api/undo. */
  seq: number;
  /** When, in UTC (RFC 3339). */
  time: string;
  /** The account that made it; "cli" for the command line. */
  account: string;
  /** Its name; '' for an account that is gone. */
  name: string;
  /** The caller made it. */
  mine: boolean;
  kind: string;
  op?: string;
  /** The caller may take it back now. */
  canUndo: boolean;
  /** What the change was about, sent only with `canUndo`: for the question before the undo. */
  subject?: ChangeSubject;
}

/** What a change was about (docs/API.md, `lastChange.subject`). */
export interface ChangeSubject {
  /** The person it added, linked, edited, unlinked or deleted. */
  person?: string;
  /** It added `person` to the tree. */
  created?: boolean;
  /** The name of a deleted `person`, as it was. */
  given?: string;
  surname?: string;
  /** The family a link came out of, or whose marriage was set: its members before the change. */
  family?: { id: string; partners: string[]; children: string[] };
}

/** `GET /api/people/{id}/photos`: the person's photos in their order, the main one first. */
export interface PersonPhotos {
  rev: number;
  photos: { id: string; main: boolean }[];
}

/** `GET /api/tree`: the tree, or "unchanged" when the ETag sent still holds. */
export type TreeAnswer = { changed: false } | { changed: true; model: ViewModel; etag: string };

/** `GET /api/about`. */
export interface About {
  version: string;
  people: number;
  photos: number;
}

/** A refusal of the server, or an answer that is not the API's (nginx's own error pages). */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    /** The API's kebab-case code; 'unavailable' when the answer was not the API's. */
    readonly code: string,
    /** The fields beside `code` (`retryAfter`, `min`, `field` …). */
    readonly fields: Readonly<Record<string, unknown>> = {},
  ) {
    super(`${status} ${code}`);
    this.name = 'ApiError';
  }

  /** A numeric field of the error, or undefined. */
  number(field: string): number | undefined {
    const value = this.fields[field];
    return typeof value === 'number' ? value : undefined;
  }
}

/** The request never got an answer: no connection, or it was cut. */
export class NetworkError extends Error {
  constructor() {
    super('network');
    this.name = 'NetworkError';
  }
}

/**
 * The code of an error for the page's messages: the API's own, 'network'
 * when there was no answer, and 'internal' for anything else (a bug of the
 * page, which is also written to the console so that it is not lost).
 */
export function errorCode(error: unknown): string {
  if (error instanceof ApiError) return error.code;
  if (error instanceof NetworkError) return 'network';
  console.error(error);
  return 'internal';
}

type Fetch = typeof fetch;

/** Turns a response into the API's answer or throws the ApiError it stands for. */
export async function readAnswer<T>(response: Response): Promise<T> {
  const json = (response.headers.get('Content-Type') ?? '').startsWith('application/json');
  let body: unknown;
  if (json) {
    try {
      body = await response.json();
    } catch {
      throw new NetworkError();
    }
  }
  if (response.ok && json) return body as T;
  const error =
    typeof body === 'object' && body !== null ? (body as { error?: unknown }).error : undefined;
  if (typeof error === 'object' && error !== null) {
    const { code, ...fields } = error as Record<string, unknown>;
    if (typeof code === 'string') throw new ApiError(response.status, code, fields);
  }
  // Not the application's answer: nginx's "the site is restarting" page, its
  // own rate limit on the join route, a body it finds too large.
  throw new ApiError(response.status, response.status === 429 ? 'rate-limited' : 'unavailable');
}

async function call<T>(doFetch: Fetch, path: string, init: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await doFetch(path, { ...init, credentials: 'same-origin', cache: 'no-store' });
  } catch {
    throw new NetworkError();
  }
  return readAnswer<T>(response);
}

/** A body with the request id, when there is one. */
function withRequest(body: Record<string, unknown>, request: string | undefined): object {
  return request === undefined ? body : { ...body, request };
}

/** The API with a given fetch (the tests pass their own). */
export function createApi(doFetch: Fetch) {
  const get = <T>(path: string) => call<T>(doFetch, path, { method: 'GET' });
  // Exactly what the server's cross-site check asks of a request that
  // changes something: this content type, this header, one JSON object.
  const post = <T>(path: string, body: object = {}) =>
    call<T>(doFetch, path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-FT-Request': '1' },
      body: JSON.stringify(body),
    });
  /** The tree with an ETag of our own copy: 304 means that copy is current. */
  async function tree(etag: string): Promise<TreeAnswer> {
    let response: Response;
    try {
      response = await doFetch('/api/tree', {
        method: 'GET',
        credentials: 'same-origin',
        cache: 'no-store',
        ...(etag === '' ? {} : { headers: { 'If-None-Match': etag } }),
      });
    } catch {
      throw new NetworkError();
    }
    if (response.status === 304 && etag !== '') return { changed: false };
    const model = await readAnswer<ViewModel>(response);
    return { changed: true, model, etag: response.headers.get('ETag') ?? '' };
  }

  return {
    publicInfo: () => get<PublicInfo>('/api/public'),
    join: (token: string) => post<JoinAnswer>('/api/join', { token }),
    me: () => get<Me>('/api/me'),
    setPreferences: (preferences: { lang?: Lang; textSize?: TextSize }) =>
      post<Me>('/api/me', preferences),
    signOut: () => post<{ ok: boolean }>('/api/signout'),
    stepUp: (password: string) => post<StepUp>('/api/admin/stepup', { password }),
    setFirstPassword: (password: string) =>
      post<StepUp>('/api/admin/stepup/password', { new: password }),
    startTree: (facts: Facts) => post<Change>('/api/tree/start', { facts }),
    tree,
    // Ids are the only thing that travels in a path (docs/API.md); they are
    // escaped all the same.
    person: (id: string) => get<PersonDetails>(`/api/people/${encodeURIComponent(id)}`),
    about: () => get<About>('/api/about'),
    /**
     * A person's own facts (`rev`: the revision the form was read at).
     * `request`, here and below: the page's own id for the request, so that
     * sending it again after a lost answer does not change twice (docs/API.md,
     * "The tree, revisions and undo"); see Changes.change.
     */
    editPerson: (id: string, rev: number, facts: Facts, request?: string) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}`, withRequest({ rev, facts }, request)),
    deletePerson: (id: string, rev: number, request?: string) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/delete`, withRequest({ rev }, request)),
    /** Takes back the caller's own latest change (`seq` from its answer or `lastChange`). */
    undo: (seq: number) => post<Change>('/api/undo', { seq }),
    /** A relative for the person `id`: a new person or an existing one (docs/API.md, the relatives table). */
    addRelative: (id: string, body: RelativeRequest) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/relatives`, body),
    /** `person` leaves the family `familyId`; nobody is deleted. */
    removeRelationship: (familyId: string, rev: number, person: string, request?: string) =>
      post<Change>(
        `/api/families/${encodeURIComponent(familyId)}/remove`,
        withRequest({ rev, person }, request),
      ),
    /** Whether, and when, the partners of a family married. */
    setMarriage: (
      familyId: string,
      rev: number,
      married: boolean,
      date?: ApiDate,
      request?: string,
    ) =>
      post<Change>(
        `/api/families/${encodeURIComponent(familyId)}`,
        withRequest(
          married && date !== undefined ? { rev, married, date } : { rev, married },
          request,
        ),
      ),
    // A person's photos (docs/API.md, "Photos"). The upload itself is not
    // here: it is sent by lib/photos/upload.ts, which reports its progress.
    /** The person's photos in their order, the main one first. */
    personPhotos: (id: string) => get<PersonPhotos>(`/api/people/${encodeURIComponent(id)}/photos`),
    /** Gives the person a photo the server keeps already (one whose attachment failed). */
    attachPhoto: (id: string, rev: number, photo: string) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/photos`, { rev, photo }),
    /** Makes one of the person's photos the main one: it moves to the front. */
    setMainPhoto: (id: string, rev: number, photo: string) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/photos/main`, { rev, photo }),
    /** The photo is no longer the person's (the remover's undo brings it back). */
    removePhoto: (id: string, rev: number, photo: string) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/photos/remove`, { rev, photo }),
    /** The person's photos in a new order, each once; the first becomes the main one. */
    orderPhotos: (id: string, rev: number, photos: string[]) =>
      post<Change>(`/api/people/${encodeURIComponent(id)}/photos/order`, { rev, photos }),
  };
}

export type Api = ReturnType<typeof createApi>;

/** The API of the page this script runs in. */
export const api: Api = createApi((input, init) => fetch(input, init));
