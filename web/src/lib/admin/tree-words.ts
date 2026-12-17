// What the second half of the admin area says, in words: sizes and
// durations, the tree's history as sentences ("Kovács Zoltán gyermeket vett
// fel: Kovács Bendegúz"), why a change could not be taken back, what an
// import found and mended, the audit log's events, the trash's reasons, the
// snapshots' causes, the backup's state, and every refusal of these routes.
// Every code the server can send has its own sentence here
// (lib/admin/tree-words.test.ts, and internal/httpd/admin_tree_texts_test.go
// for the server's own lists); a code never reaches the screen.
import { ApiError } from '../api';
import { formatDate, formatMoment } from '../dates';
import { format, t, type Lang, type MessageKey } from '../i18n';
import './messages';
import type { Failure } from '../messages';
import type {
  AuditEntry,
  BackupStatus,
  HistoryEntry,
  SnapshotInfo,
  TreeProblem,
  TreeRepair,
} from './api';
import { adminFailureText, agoText, waitWords } from './words';

// --- numbers ---------------------------------------------------------------------

const LOCALE: Record<Lang, string> = { hu: 'hu-HU', en: 'en-GB' };

function number(value: number, lang: Lang, digits = 0): string {
  return new Intl.NumberFormat(LOCALE[lang], {
    maximumFractionDigits: digits,
    minimumFractionDigits: 0,
  }).format(value);
}

const KIB = 1024;
const MIB = KIB * 1024;
const GIB = MIB * 1024;

/** A size in bytes, as people say it: "812 kB", "1,2 MB", "1,5 GB". */
export function bytesText(bytes: number, lang: Lang): string {
  const n = Math.max(0, bytes);
  if (n < KIB) return format(lang, 'admin.bytes.b', { n: number(n, lang) });
  if (n < MIB) return format(lang, 'admin.bytes.kb', { n: number(Math.round(n / KIB), lang) });
  if (n < GIB) {
    const mb = n / MIB;
    return format(lang, 'admin.bytes.mb', { n: number(mb, lang, mb < 10 ? 1 : 0) });
  }
  return format(lang, 'admin.bytes.gb', { n: number(n / GIB, lang, 1) });
}

/** A count with its word ("1 nap", "3 days"). */
type Unit = 'day' | 'hour' | 'minute';
const UNITS: Record<Unit, [MessageKey, MessageKey]> = {
  day: ['admin.count.days.one', 'admin.count.days'],
  hour: ['admin.count.hours.one', 'admin.count.hours'],
  minute: ['admin.count.minutes.one', 'admin.count.minutes'],
};

function unit(lang: Lang, which: Unit, n: number): string {
  const [one, many] = UNITS[which];
  return format(lang, n === 1 ? one : many, { n });
}

/** How long something has been going, in at most two words: "3 nap 4 óra", "12 perc". */
export function durationText(seconds: number, lang: Lang): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return t(lang, 'admin.duration.short');
  const minutes = Math.floor(s / 60);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  if (days > 0) {
    const rest = hours % 24;
    return rest > 0
      ? `${unit(lang, 'day', days)} ${unit(lang, 'hour', rest)}`
      : unit(lang, 'day', days);
  }
  if (hours > 0) {
    const rest = minutes % 60;
    return rest > 0
      ? `${unit(lang, 'hour', hours)} ${unit(lang, 'minute', rest)}`
      : unit(lang, 'hour', hours);
  }
  return unit(lang, 'minute', minutes);
}

/** A day of the calendar: "2027. január 12.". */
export function dayText(iso: string, lang: Lang): string {
  const moment = new Date(iso);
  if (Number.isNaN(moment.getTime())) return '';
  return formatDate(
    {
      qualifier: 'exact',
      y: moment.getFullYear(),
      m: moment.getMonth() + 1,
      d: moment.getDate(),
    },
    lang,
  );
}

/** A moment: "ma 10:42", "tegnap 18:05", "3 napja", or the date with the time. */
export function whenText(iso: string, lang: Lang, now: Date = new Date()): string {
  return agoText(iso, lang, now);
}

/** A moment with its date always written out: "ma 10:42", "2026. december 12. 9:00". */
export function momentText(iso: string, lang: Lang, now: Date = new Date()): string {
  return formatMoment(iso, lang, now);
}

/** Names in a row: "A", "A és B", "A, B és C". */
export function namesText(names: readonly string[], lang: Lang): string {
  if (names.length === 0) return '';
  if (names.length === 1) return names[0]!;
  const and = t(lang, 'admin.and');
  return `${names.slice(0, -1).join(', ')} ${and} ${names[names.length - 1]!}`;
}

// --- the tree's history -------------------------------------------------------------

/** The operations of the tree's changes (internal/tree: ops.go, media.go). */
export const HISTORY_OPS = [
  'add-person',
  'add-parent',
  'add-spouse',
  'add-child',
  'add-sibling',
  'edit-person',
  'remove-relationship',
  'delete-person',
  'set-marriage',
  'add-photo',
  'set-main-photo',
  'order-photos',
  'remove-photo',
] as const;

/** The kinds of the history's entries (docs/API.md, "History and revert"). */
export const HISTORY_KINDS = [
  'change',
  'start',
  'undo',
  'revert',
  'import',
  'restore',
  'repair',
  'external',
] as const;

/** Who made a change: the account's name, the command line, or nobody (outside the application). */
export function actorText(account: string, name: string, lang: Lang): string {
  if (account === 'cli') return t(lang, 'admin.who.cli');
  if (account === 'server') return t(lang, 'admin.who.server');
  if (account === '') return t(lang, 'admin.who.outside');
  return name.trim() || t(lang, 'admin.who.gone');
}

/** The name of a person of the tree now; a word for one who is no longer in it. */
export type NameOf = (id: string) => string | null;

function personText(id: string | undefined, nameOf: NameOf, lang: Lang): string {
  if (id === undefined || id === '') return t(lang, 'admin.history.somebody');
  return nameOf(id) ?? t(lang, 'admin.history.gonePerson');
}

/** The people an entry touched, by name, those still in the tree first. */
function peopleText(entry: HistoryEntry, nameOf: NameOf, lang: Lang): string {
  const ids = entry.person
    ? [entry.person, ...entry.people.filter((id) => id !== entry.person)]
    : entry.people;
  const known = ids.map((id) => nameOf(id)).filter((name): name is string => name !== null);
  const gone = ids.length - known.length;
  const shown = known.slice(0, 4);
  const more = known.length - shown.length + gone;
  if (shown.length === 0) {
    return gone > 0 ? t(lang, 'admin.history.gonePerson') : t(lang, 'admin.history.somebody');
  }
  const list = namesText(shown, lang);
  return more > 0 ? format(lang, 'admin.history.andMore', { names: list, n: more }) : list;
}

/** A snapshot's moment, from its name ("20261213T090000.000Z-forced-import.ged.gz"). */
export function snapshotTime(name: string): string | null {
  const match = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})\.(\d{3})Z/.exec(name);
  if (!match) return null;
  const [, y, mo, d, h, mi, s, ms] = match;
  return `${y}-${mo}-${d}T${h}:${mi}:${s}.${ms}Z`;
}

/**
 * One entry of the history as a sentence: who did what, to whom.
 * "Kovács Zoltán gyermeket vett fel: Kovács Bendegúz".
 */
export function historyText(
  entry: HistoryEntry,
  nameOf: NameOf,
  lang: Lang,
  now = new Date(),
): string {
  const who = actorText(entry.account, entry.name, lang);
  switch (entry.kind) {
    case 'start':
      return format(lang, 'admin.history.start', {
        who,
        name: personText(entry.person ?? entry.people[0], nameOf, lang),
      });
    case 'undo':
      return format(lang, 'admin.history.undo', { who, names: peopleText(entry, nameOf, lang) });
    case 'revert':
      return format(lang, 'admin.history.revert', { who, names: peopleText(entry, nameOf, lang) });
    case 'import':
      return format(lang, 'admin.history.import', { who });
    case 'restore': {
      const time = entry.note ? snapshotTime(entry.note) : null;
      return time === null
        ? format(lang, 'admin.history.restore.plain', { who })
        : format(lang, 'admin.history.restore', { who, when: momentText(time, lang, now) });
    }
    case 'repair':
      return format(lang, 'admin.history.repair', { who });
    case 'external':
      return t(lang, 'admin.history.external');
    default:
      break;
  }
  const op = entry.op ?? '';
  switch (op) {
    case 'add-person':
    case 'add-parent':
    case 'add-spouse':
    case 'add-child':
    case 'add-sibling':
    case 'edit-person':
    case 'add-photo':
    case 'set-main-photo':
    case 'order-photos':
    case 'remove-photo':
      return format(lang, `admin.history.op.${op}` as MessageKey, {
        who,
        name: personText(entry.person ?? entry.people[0], nameOf, lang),
      });
    case 'delete-person':
      return format(lang, 'admin.history.op.delete-person', { who });
    case 'remove-relationship':
    case 'set-marriage':
      return format(lang, `admin.history.op.${op}` as MessageKey, {
        who,
        names: peopleText(entry, nameOf, lang),
      });
    default:
      return format(lang, 'admin.history.op.other', { who });
  }
}

/** A short word for a change in a list of what a revert takes back. */
export function changeShortText(op: string, lang: Lang): string {
  return (HISTORY_OPS as readonly string[]).includes(op)
    ? t(lang, `admin.op.${op}` as MessageKey)
    : t(lang, 'admin.op.other');
}

// --- revert -----------------------------------------------------------------------

/** Why a change is not taken back by a revert (docs/API.md, "History and revert"). */
export const SKIP_REASONS = ['conflict', 'cycle', 'invalid', 'replaced', 'photo-gone'] as const;

export function skipReasonText(reason: string, lang: Lang): string {
  return (SKIP_REASONS as readonly string[]).includes(reason)
    ? t(lang, `admin.revert.skip.${reason}` as MessageKey)
    : t(lang, 'admin.revert.skip.other');
}

// --- import -----------------------------------------------------------------------

/** What an import can mend (internal/gedcom/repair.go and internal/tree/repair.go). */
export const REPAIR_CODES = [
  // the file
  'charset',
  'bom',
  'line-endings',
  'unicode-form',
  'head-char',
  'long-lines',
  'charset-mismatch',
  'invalid-bytes',
  'split-chars',
  'control-chars',
  'leading-space',
  'blank-lines',
  'spacing',
  'no-level',
  'level-jump',
  'duplicate-xref',
  'missing-head',
  'head-moved',
  'extra-head',
  'missing-trailer',
  'after-trailer',
  'extra-trailer',
  'trailing-text',
  // the tree
  'uid-added',
  'uid-renewed',
  'dangling-link-removed',
  'duplicate-link-removed',
  'extra-partner-removed',
  'link-completed',
  'one-sided-link-removed',
] as const;

/** One repair as a sentence with how often: "312 személy kapott azonosítót." */
export function repairText(repair: TreeRepair, lang: Lang): string {
  const key = (REPAIR_CODES as readonly string[]).includes(repair.code)
    ? (`admin.mend.${repair.code}` as MessageKey)
    : 'admin.mend.other';
  return format(lang, key, { n: number(repair.count, lang) });
}

/** The findings of the tree's validation (internal/tree/validate.go). */
export const PROBLEM_CODES = [
  'dangling-link',
  'one-sided-link',
  'duplicate-link',
  'too-many-partners',
  'ancestor-cycle',
  'missing-uid',
  'duplicate-uid',
  'more-problems',
] as const;

/** One finding as a sentence, naming the first people concerned where they are in the tree. */
export function problemText(problem: TreeProblem, lang: Lang, nameOf?: NameOf): string {
  const key = (PROBLEM_CODES as readonly string[]).includes(problem.code)
    ? (`admin.problem.${problem.code}` as MessageKey)
    : 'admin.problem.other';
  const sentence = t(lang, key);
  const names = (problem.records ?? [])
    .slice(0, 3)
    .map((id) => nameOf?.(id) ?? null)
    .filter((name): name is string => name !== null);
  return names.length === 0
    ? sentence
    : `${sentence} ${format(lang, 'admin.problem.who', { names: namesText(names, lang) })}`;
}

/** Why tree.ged is not accepted as it is (`tree.loadProblem` of the status). */
export const LOAD_PROBLEMS = ['not-canonical', 'gedcom-version', 'uids', 'unreadable'] as const;

export function loadProblemText(code: string, lang: Lang): string {
  if (code === '') return '';
  return (LOAD_PROBLEMS as readonly string[]).includes(code)
    ? t(lang, `admin.loadProblem.${code}` as MessageKey)
    : t(lang, 'admin.loadProblem.other');
}

/** The refusals of an import's analysis and confirmation (docs/API.md, "Import"). */
export const IMPORT_CODES = [
  'import-gedcom7',
  'import-not-gedcom',
  'import-charset',
  'import-syntax',
  'import-zip',
  'import-invalid-tree',
  'import-too-large',
  'import-token',
  'import-merge-not-supported',
  'import-busy',
  'body-incomplete',
  'storage-full',
  'stale-revision',
] as const;

/** The codes of the routes that change the tree as a whole, with their own sentences. */
const TREE_FAILURES: Readonly<Record<string, MessageKey>> = {
  'import-gedcom7': 'admin.import.error.gedcom7',
  'import-not-gedcom': 'admin.import.error.not-gedcom',
  'import-charset': 'admin.import.error.charset',
  'import-syntax': 'admin.import.error.syntax',
  'import-zip': 'admin.import.error.zip',
  'import-invalid-tree': 'admin.import.error.invalid-tree',
  'import-token': 'admin.import.error.token',
  // The API never asks to merge today (docs/API.md, "Import"); should a
  // later page or client ask, the refusal is still said in words.
  'import-merge-not-supported': 'admin.import.error.merge-not-supported',
  'body-incomplete': 'admin.import.error.incomplete',
  'storage-full': 'admin.tree.error.storageFull',
  'stale-revision': 'admin.tree.error.stale',
  'needs-admin': 'admin.tree.error.needsAdmin',
  'snapshot-invalid': 'admin.snapshots.error.invalid',
  'repair-failed': 'admin.repair.error.failed',
  'unsupported-media-type': 'admin.import.error.not-gedcom',
};

/** Codes whose sentence is the tree's own (for the tests). */
export const TREE_FAILURE_CODES = [
  ...Object.keys(TREE_FAILURES),
  'import-busy',
  'import-too-large',
];

/**
 * What a refused action on the tree as a whole says, with what to do next:
 * the import's refusals, the wait of import-busy, the limits of
 * import-too-large; anything else as the rest of the admin area says it.
 */
export function treeFailureText(lang: Lang, fail: Failure): string {
  if (fail.code === 'import-busy') {
    return format(lang, 'admin.tree.error.busy', {
      wait: waitWords(fail.values.retryAfter ?? 5, lang),
    });
  }
  if (fail.code === 'import-too-large') {
    return format(lang, 'admin.import.error.too-large', {
      gedcom: bytesText(fail.values.maxGedcom ?? 20 * MIB, lang),
      zip: bytesText(fail.values.maxZip ?? 32 * MIB, lang),
    });
  }
  if (fail.code === 'not-found' && fail.field === 'snapshot') {
    return t(lang, 'admin.snapshots.error.gone');
  }
  if (fail.code === 'not-found' && fail.field === 'photo') {
    return t(lang, 'admin.trash.error.gone');
  }
  const key = TREE_FAILURES[fail.code];
  return key === undefined ? adminFailureText(lang, fail) : t(lang, key);
}

/** "A fájl GRAMPS 5.1.6 programból való, GEDCOM 5.5.1 formátumban." */
export function sourceText(
  source: { system: string; version: string; product: string; gedcom: string },
  lang: Lang,
): string {
  const program = [source.product || source.system, source.version].filter(Boolean).join(' ');
  if (program === '' && source.gedcom === '') return t(lang, 'admin.import.source.none');
  if (program === '') return format(lang, 'admin.import.source.gedcom', { gedcom: source.gedcom });
  if (source.gedcom === '') return format(lang, 'admin.import.source.program', { program });
  return format(lang, 'admin.import.source', { program, gedcom: source.gedcom });
}

// --- snapshots --------------------------------------------------------------------

export const SNAPSHOT_REASONS = [
  'import',
  'restore',
  'revert',
  'repair',
  'bulk',
  'manual',
] as const;

/** Why a snapshot was kept: "Napi mentés", "Importálás előtt", … */
export function snapshotCause(snapshot: Pick<SnapshotInfo, 'kind' | 'reason'>, lang: Lang): string {
  if (snapshot.kind === 'daily') return t(lang, 'admin.snapshots.cause.daily');
  const reason = snapshot.reason ?? '';
  return (SNAPSHOT_REASONS as readonly string[]).includes(reason)
    ? t(lang, `admin.snapshots.cause.${reason}` as MessageKey)
    : t(lang, 'admin.snapshots.cause.other');
}

// --- the trash --------------------------------------------------------------------

/** Why purge kept a photo (internal/tree/trash.go). */
export const KEPT_REASONS = ['snapshot', 'undo', 'in-tree', 'not-in-trash', 'failed'] as const;

export function keptText(kept: { reason: string; snapshots?: number }, lang: Lang): string {
  if (kept.reason === 'snapshot') {
    return format(lang, 'admin.trash.kept.snapshot', { n: kept.snapshots ?? 1 });
  }
  return (KEPT_REASONS as readonly string[]).includes(kept.reason)
    ? t(lang, `admin.trash.kept.${kept.reason}` as MessageKey)
    : t(lang, 'admin.trash.kept.other');
}

// --- storage ----------------------------------------------------------------------

/** The folders of the storage meter, in the order shown. */
export const FOLDERS = [
  'media',
  'trash',
  'cache',
  'snapshots',
  'imports',
  'journal',
  'tree',
  'state',
  'logs',
] as const;

export function folderName(folder: string, lang: Lang): string {
  return (FOLDERS as readonly string[]).includes(folder)
    ? t(lang, `admin.storage.folder.${folder}` as MessageKey)
    : t(lang, 'admin.storage.folder.other');
}

/** "812 MB / 1,5 GB (54%)" in words. */
export function usageText(used: number, cap: number, lang: Lang): string {
  if (cap <= 0) return format(lang, 'admin.storage.usedOnly', { used: bytesText(used, lang) });
  return format(lang, 'admin.storage.usage', {
    used: bytesText(used, lang),
    cap: bytesText(cap, lang),
    percent: number(Math.min(100, (used / cap) * 100), lang, used / cap < 0.1 ? 1 : 0),
  });
}

// --- backup -----------------------------------------------------------------------

/** Where a failed backup stopped (`backup.last.stage`, docs/API.md, "The site's status"). */
export const BACKUP_STAGES = [
  'start',
  'disk-space',
  'bundle',
  'bundle-check',
  'photos',
  'pruning',
  'image',
  'offsite',
  'record',
  'unknown',
] as const;

export function backupStageText(stage: string, lang: Lang): string {
  const known = (BACKUP_STAGES as readonly string[]).includes(stage) ? stage : 'unknown';
  return t(lang, `admin.backup.stage.${known}` as MessageKey);
}

/** The backup's state in sentences, in the order the page shows them. */
export function backupLines(
  backup: BackupStatus | null | undefined,
  lang: Lang,
  now: Date,
): string[] {
  if (!backup) return [t(lang, 'admin.backup.none')];
  const lines: string[] = [];
  if (backup.lastOk) {
    lines.push(format(lang, 'admin.backup.lastOk', { when: whenText(backup.lastOk, lang, now) }));
  } else if (backup.expected) {
    lines.push(t(lang, 'admin.backup.neverOk'));
  } else {
    lines.push(t(lang, 'admin.backup.notYet'));
  }
  const last = backup.last;
  if (last && last.outcome === 'failed') {
    lines.push(format(lang, 'admin.backup.lastFailed', { when: whenText(last.time, lang, now) }));
    if (last.stage !== undefined) lines.push(backupStageText(last.stage, lang));
  } else if (
    last &&
    last.outcome === 'ok' &&
    last.bundles !== undefined &&
    last.photos !== undefined &&
    last.bundleBytes !== undefined
  ) {
    lines.push(
      format(lang, 'admin.backup.lastCounts', {
        bundles: last.bundles,
        photos: last.photos,
        size: bytesText(last.bundleBytes, lang),
      }),
    );
  }
  const offsite = last?.offsite ?? '';
  if (offsite === 'ok' && backup.lastOffsiteOk) {
    lines.push(
      format(lang, 'admin.backup.offsite.ok', { when: whenText(backup.lastOffsiteOk, lang, now) }),
    );
  } else if (offsite === 'failed' || backup.offsiteFailing) {
    lines.push(t(lang, 'admin.backup.offsite.failed'));
  } else if (backup.lastOffsiteOk) {
    lines.push(
      format(lang, 'admin.backup.offsite.ok', { when: whenText(backup.lastOffsiteOk, lang, now) }),
    );
  } else {
    lines.push(t(lang, 'admin.backup.offsite.none'));
  }
  if (backup.overdue) {
    lines.push(t(lang, 'admin.alert.backup-overdue'));
  } else if (backup.due) {
    lines.push(format(lang, 'admin.backup.due', { when: momentText(backup.due, lang, now) }));
  }
  if (backup.unreadable) lines.push(t(lang, 'admin.backup.unreadable'));
  return lines;
}

// --- the audit log ----------------------------------------------------------------

/** The events of the audit log (docs/API.md, "The audit log"). */
export const AUDIT_EVENTS = [
  'bootstrap',
  'recovery-invite',
  'sign-in',
  'join',
  'sign-out',
  'session-end',
  'sign-out-all',
  'account-create',
  'account-update',
  'role-change',
  'account-disable',
  'account-enable',
  'invite-create',
  'invite-end',
  'step-up',
  'password-set',
  'password-clear',
  'audit-gap',
  'contact-set',
  'notices-read',
  'tree-start',
  'tree-import',
  'tree-restore',
  'tree-revert',
  'tree-repair',
  'tree-export',
  'snapshot-create',
  'trash-restore',
  'trash-purge',
  'media-sweep',
  'api-refused',
  'csrf-refused',
  'rate-limited',
] as const;

/** What happened, as a short sentence. */
export function auditEventText(event: string, lang: Lang): string {
  return (AUDIT_EVENTS as readonly string[]).includes(event)
    ? t(lang, `admin.audit.event.${event}` as MessageKey)
    : t(lang, 'admin.audit.event.other');
}

/** Refused or failed, in a word; '' for an ordinary entry. */
export function auditOutcomeText(outcome: string, lang: Lang): string {
  switch (outcome) {
    case 'refused':
      return t(lang, 'admin.audit.outcome.refused');
    case 'failed':
      return t(lang, 'admin.audit.outcome.failed');
    default:
      return '';
  }
}

/** Who did it ("Kovács Géza", "a parancssor", "valaki, aki nem volt bejelentkezve"). */
export function auditActorText(
  entry: AuditEntry,
  nameOf: (account: string) => string | null,
  lang: Lang,
): string {
  if (entry.actor === undefined || entry.actor === '') return t(lang, 'admin.who.anonymous');
  if (entry.actor === 'cli' || entry.actor === 'server') return actorText(entry.actor, '', lang);
  return nameOf(entry.actor) ?? t(lang, 'admin.who.gone');
}

/** How many items, for a short line: "3 fénykép". */
export function photosText(n: number, lang: Lang): string {
  return format(lang, n === 1 ? 'admin.count.photos.one' : 'admin.count.photos', { n });
}

/** The `problems` of a refusal (import-invalid-tree, repair-failed), if it has them. */
export function problemsOf(error: unknown): TreeProblem[] {
  if (!(error instanceof ApiError) || !Array.isArray(error.fields.problems)) return [];
  return (error.fields.problems as unknown[]).filter(
    (problem): problem is TreeProblem =>
      typeof problem === 'object' &&
      problem !== null &&
      typeof (problem as { code?: unknown }).code === 'string',
  );
}
