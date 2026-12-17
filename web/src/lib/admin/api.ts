// The administrators' part of the API (docs/API.md, "Administration": the
// admin password, Accounts, Notices, Settings, the site's status). Answers
// are read by lib/api.ts's `readAnswer`, so a refusal is an ApiError with
// its code exactly as everywhere else. Only ids travel in a path; names,
// passwords and settings go in the body.
//
// An invite link is in the answer of four routes (a new account, a new
// invite, making somebody an administrator, removing another
// administrator's password). It is shown once and kept in memory only
// (lib/admin/admin.svelte.ts): never in the address, the history, storage or
// a log.
import {
  NetworkError,
  readAnswer,
  type Change,
  type Role,
  type StepUp,
  type TextSize,
} from '../api';
import type { Lang } from '../i18n';

export type InviteState = 'unused' | 'open' | 'spent' | 'expired' | 'ended';

/** The newest invite of an account, without its secret. */
export interface InviteInfo {
  id: string;
  account: string;
  state: InviteState;
  created: string;
  createdBy: string;
  /** unused: 30 days after created; open: 24 hours after firstUsed; absent otherwise. */
  expires?: string;
  firstUsed?: string;
  /** Devices signed in with it (at most 3). */
  uses: number;
  ended?: string;
}

/** An account as the administrators see it. */
export interface AdminAccount {
  id: string;
  name: string;
  role: Role;
  lang: Lang;
  textSize: TextSize;
  /** The linked person; null for none. */
  person: string | null;
  /** The linked person is no longer in the tree. */
  personMissing?: boolean;
  disabled: boolean;
  created: string;
  createdBy: string;
  state: 'never-opened' | 'signed-in' | 'signed-out';
  /** Devices signed in now. */
  devices: number;
  firstSignIn?: string;
  lastSeen?: string;
  invite: InviteInfo | null;
  hasPassword: boolean;
}

export interface AdminDevice {
  id: string;
  /** "Chrome · Android", as the server makes it from the browser's own description. */
  label: string;
  created: string;
  lastSeen: string;
  /** The device this request comes from. */
  current?: boolean;
}

/** The link of an invite, in the one answer that carries it. */
export interface IssuedInvite {
  link: string;
  expires: string;
}

export interface AccountAnswer {
  account: AdminAccount;
  invite?: IssuedInvite;
  /** Devices signed out by making the account an administrator, or by removing its password. */
  signedOut?: number;
}

export interface NewAccountRequest {
  name: string;
  role?: Role;
  lang?: Lang;
  textSize?: TextSize;
  person?: string;
}

export interface AccountChange {
  name?: string;
  lang?: Lang;
  textSize?: TextSize;
  /** "" removes the link. */
  person?: string;
}

export type NoticeKind =
  'new-device' | 'device-limit' | 'password-set' | 'wrong-password' | 'unrecorded-change';

export interface Notice {
  id: number;
  time: string;
  kind: NoticeKind | string;
  account?: string;
  /** The device's label. */
  device?: string;
  /** The device id, for the sign-out route. */
  session?: string;
  /** The account's name now; '' when it is gone or the notice names none. */
  name?: string;
  /** new-device: the label of the device it took the place of. */
  replaced?: string;
  /** new-device: the invite the device signed in with. */
  invite?: string;
  /** new-device: the number of sign-ins with that invite the notice stands for, when more than one. */
  count?: number;
  read?: string;
  readBy?: string;
}

export interface Settings {
  contact: { name: string; phone: string };
}

/** A finding of the tree's validation: by code, with the first records concerned. */
export interface TreeProblem {
  code: string;
  severity: 'error' | 'warning' | string;
  records: string[];
}

/** One kind of repair of an import or of the repair route, with how often. */
export interface TreeRepair {
  /** "file": the text (character set, line ends, damaged lines); "tree": links and _UIDs. */
  stage: 'file' | 'tree' | string;
  code: string;
  count: number;
  /** A plain conversion rather than damage. */
  info?: boolean;
}

/** The backup record (`familytree backup status`), as the status reports it. */
export interface BackupStatus {
  expected: boolean;
  expectedSince?: string;
  firstOk?: string;
  lastOk?: string;
  lastOffsiteOk?: string;
  last?: {
    time: string;
    outcome: 'ok' | 'failed' | string;
    offsite?: string;
    /** Where a failed run stopped: a code, never the host's words. */
    stage?: string;
    /** A good run: bundles kept on the host, photos, the newest bundle's size. */
    bundles?: number;
    photos?: number;
    bundleBytes?: number;
  };
  lastBundle?: { time: string; rev: number; files: number; bytes: number; state: string };
  overdue: boolean;
  due?: string;
  offsiteFailing?: boolean;
  unreadable?: boolean;
}

/** `GET /api/admin/status` (docs/API.md, "The site's status"). */
export interface AdminStatus {
  alerts: string[];
  tree?: {
    state: 'ready' | 'empty' | 'needs-admin' | string;
    rev: number;
    writable: boolean;
    people: number;
    families: number;
    /** Why tree.ged is not accepted as it is; "" when it is. */
    loadProblem: string;
    problems: TreeProblem[];
    journalBadLines: number;
    journalSetAside: number;
    pendingMedia: number;
    snapshotsDropped: number;
  };
  accounts?: {
    unavailable: boolean;
    damaged: string[];
    dropped: number;
    unsaved: boolean;
    saveErrors: number;
    auditErrors: number;
    auditPending: number;
  };
  backup?: BackupStatus | null;
  storageFull?: boolean;
  version?: string;
  /** When this server process started, and the server's clock now. */
  started?: string;
  now?: string;
}

/** `POST /api/admin/import`: what the file holds and what would happen. */
export interface ImportPlan {
  token: string;
  expires: string;
  format: 'gedcom' | 'zip' | string;
  size: number;
  sha256: string;
  charset: string;
  source: { system: string; version: string; product: string; gedcom: string };
  people: number;
  families: number;
  other: Record<string, number>;
  photos: { referenced: number; inFile: number; stored: number; missing: number };
  repairs: TreeRepair[];
  warnings: TreeProblem[];
  replaces: { people: number; families: number; rev: number };
}

/** The answer of an action that replaced the whole tree (import, restore, repair). */
export interface Replaced {
  rev: number;
  seq: number;
  /** The tree as it was just before: restoring it takes the action back. */
  snapshot: string;
  state: 'ready' | 'empty' | 'needs-admin' | string;
  people: number;
  families: number;
}

export interface Repaired extends Replaced {
  repairs: TreeRepair[];
}

/** One entry of the tree's history (`GET /api/admin/history`). */
export interface HistoryEntry {
  seq: number;
  time: string;
  /** An account id, "cli", or "" (the file was changed outside the application). */
  account: string;
  /** The account's name now; "" when it is gone or there is none. */
  name: string;
  kind: string;
  op?: string;
  rev: number;
  people: string[];
  families: string[];
  undoneBy?: number;
  undoes?: number;
  /** What the operation created, linked, edited or deleted. */
  person?: string;
  family?: string;
  snapshot?: string;
  bulk?: boolean;
  /** A restore: the snapshot it went back to. */
  note?: string;
}

export interface HistoryQuery {
  account?: string;
  record?: string;
  before?: number;
  limit?: number;
}

/** `POST /api/admin/history/revert`, dry run or real. */
export interface RevertAnswer {
  dryRun: boolean;
  rev: number;
  /** The changes taken back (that would be), newest first. */
  reverted: number[];
  skipped: { seq: number; op: string; reason: string }[];
  snapshot: string;
}

export interface SnapshotInfo {
  name: string;
  time: string;
  kind: 'daily' | 'forced' | string;
  reason?: string;
  size: number;
}

export interface TrashedPhoto {
  id: string;
  trashed: string;
  size: number;
  purgeFrom: string;
  snapshots: number;
  released: {
    seq: number;
    time: string;
    account: string;
    name: string;
    kind: string;
    op?: string;
    people: string[];
  } | null;
}

export interface PurgeAnswer {
  purged: string[];
  kept: { id: string; reason: string; snapshots?: number }[];
}

export interface StorageAnswer {
  quota: number;
  used: number;
  diskFree: number;
  minFree: number;
  folders: Record<string, { used: number; cap: number }>;
  counts: {
    people: number;
    families: number;
    photos: number;
    photosReferenced: number;
    trash: number;
    accounts: number;
    snapshots: number;
  };
}

/** One entry of the audit log (`GET /api/admin/audit`). */
export interface AuditEntry {
  seq: number;
  time: string;
  event: string;
  outcome: 'ok' | 'refused' | 'failed' | string;
  /** An account id, "cli", "server", or absent (nobody signed in). */
  actor?: string;
  session?: string;
  device?: string;
  target?: string;
  detail?: Record<string, string>;
}

export interface AuditQuery {
  account?: string;
  event?: string;
  before?: number;
  limit?: number;
}

/** A query string of ids and numbers only (never a name). */
function query(values: Record<string, string | number | undefined>): string {
  const parts = Object.entries(values)
    .filter(
      (entry): entry is [string, string | number] => entry[1] !== undefined && entry[1] !== '',
    )
    .map(([name, value]) => `${name}=${encodeURIComponent(String(value))}`);
  return parts.length === 0 ? '' : `?${parts.join('&')}`;
}

type Fetch = typeof fetch;

async function call<T>(doFetch: Fetch, path: string, init: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await doFetch(path, { ...init, credentials: 'same-origin', cache: 'no-store' });
  } catch {
    throw new NetworkError();
  }
  return readAnswer<T>(response);
}

const account = (id: string): string => `/api/admin/accounts/${encodeURIComponent(id)}`;

export function createAdminApi(doFetch: Fetch) {
  const get = <T>(path: string) => call<T>(doFetch, path, { method: 'GET' });
  const post = <T>(path: string, body: object = {}) =>
    call<T>(doFetch, path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-FT-Request': '1' },
      body: JSON.stringify(body),
    });

  return {
    // The admin password.
    stepUp: () => get<StepUp>('/api/admin/stepup'),
    enter: (password: string) => post<StepUp>('/api/admin/stepup', { password }),
    /** Sets the first password (`current` absent) or changes it. */
    setPassword: (next: string, current?: string) =>
      post<StepUp>(
        '/api/admin/stepup/password',
        current === undefined ? { new: next } : { current, new: next },
      ),
    lock: () => post<StepUp>('/api/admin/stepup/end'),

    // Accounts.
    accounts: () => get<{ accounts: AdminAccount[] }>('/api/admin/accounts'),
    account: (id: string) => get<{ account: AdminAccount; devices: AdminDevice[] }>(account(id)),
    createAccount: (request: NewAccountRequest) =>
      post<AccountAnswer>('/api/admin/accounts', request),
    changeAccount: (id: string, change: AccountChange) => post<AccountAnswer>(account(id), change),
    setRole: (id: string, role: Role) => post<AccountAnswer>(`${account(id)}/role`, { role }),
    disable: (id: string) => post<AccountAnswer>(`${account(id)}/disable`),
    enable: (id: string) => post<AccountAnswer>(`${account(id)}/enable`),
    invite: (id: string) => post<AccountAnswer>(`${account(id)}/invite`),
    endInvite: (id: string) =>
      post<{ ended: boolean; account: AdminAccount }>(`${account(id)}/invite/end`),
    signOutDevice: (id: string, device: string) =>
      post<{ ok: boolean; inviteEnded: boolean }>(
        `${account(id)}/devices/${encodeURIComponent(device)}/signout`,
      ),
    clearPassword: (id: string) => post<AccountAnswer>(`${account(id)}/password/clear`),

    // Notices, settings, status.
    notices: () => get<{ notices: Notice[]; unread: number }>('/api/admin/notices'),
    markRead: (which: { ids: number[] } | { all: true }) =>
      post<{ marked: number; unread: number }>('/api/admin/notices/read', which),
    settings: () => get<Settings>('/api/admin/settings'),
    saveSettings: (settings: Settings) => post<Settings>('/api/admin/settings', settings),
    status: () => get<AdminStatus>('/api/admin/status'),

    // The tree as a whole (docs/API.md, "The tree as a whole"). The import
    // itself (the file as the body) is sent by lib/admin/importer.ts, which
    // reports its progress.
    confirmImport: (token: string) => post<Replaced>('/api/admin/import/confirm', { token }),
    cancelImport: (token: string) =>
      post<{ cancelled: boolean }>('/api/admin/import/confirm', { token, cancel: true }),
    history: (q: HistoryQuery = {}) =>
      get<{ entries: HistoryEntry[] }>(
        `/api/admin/history${query({ account: q.account, record: q.record, before: q.before, limit: q.limit })}`,
      ),
    revertDryRun: (account: string, since: string) =>
      post<RevertAnswer>('/api/admin/history/revert', { account, since, dryRun: true }),
    revert: (account: string, since: string, rev: number) =>
      post<RevertAnswer>('/api/admin/history/revert', { account, since, rev }),
    snapshots: () => get<{ snapshots: SnapshotInfo[] }>('/api/admin/snapshots'),
    takeSnapshot: () => post<{ snapshot: SnapshotInfo }>('/api/admin/snapshots'),
    restore: (snapshot: string) => post<Replaced>('/api/admin/snapshots/restore', { snapshot }),
    repair: () => post<Repaired>('/api/admin/repair'),
    trash: () => get<{ photos: TrashedPhoto[] }>('/api/admin/trash'),
    restoreFromTrash: (rev: number, photo: string, person: string) =>
      post<Change>('/api/admin/trash/restore', { rev, photo, person }),
    purge: (which: { photos: string[] } | { all: true }) =>
      post<PurgeAnswer>('/api/admin/trash/purge', which),
    sweep: () => post<{ trashed: string[]; pending: number }>('/api/admin/media/sweep'),
    storage: () => get<StorageAnswer>('/api/admin/storage'),
    audit: (q: AuditQuery = {}) =>
      get<{ entries: AuditEntry[] }>(
        `/api/admin/audit${query({ account: q.account, event: q.event, before: q.before, limit: q.limit })}`,
      ),
  };
}

export type AdminApi = ReturnType<typeof createAdminApi>;

/** The administrators' API of the page this script runs in. */
export const adminApi: AdminApi = createAdminApi((input, init) => fetch(input, init));
