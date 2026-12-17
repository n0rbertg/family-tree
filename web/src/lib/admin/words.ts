// What the admin area says, in words: roles and what changing one does,
// when somebody was last seen, the state of an invite, the notices and the
// site's warnings, how long to wait, and the message that goes with an
// invite link. Every code the server can send has its own sentence here
// (lib/admin/words.test.ts checks the lists of docs/API.md); a code never
// reaches the screen.
import type { Role } from '../api';
import { formatMoment } from '../dates';
import { format, t, type Lang, type MessageKey } from '../i18n';
import './messages';
import type { Failure } from '../messages';
import type { AdminAccount, InviteInfo, Notice } from './api';

export const ROLES: readonly Role[] = ['viewer', 'editor', 'admin'];

const ROLE_NAMES: Record<Role, MessageKey> = {
  viewer: 'admin.role.viewer',
  editor: 'admin.role.editor',
  admin: 'admin.role.admin',
};

const ROLE_LEADS: Record<Role, MessageKey> = {
  viewer: 'admin.role.viewer.lead',
  editor: 'admin.role.editor.lead',
  admin: 'admin.role.admin.lead',
};

/** "Megtekintő", "Szerkesztő", "Adminisztrátor". */
export function roleName(role: Role, lang: Lang): string {
  return t(lang, ROLE_NAMES[role]);
}

/** One sentence: what somebody with the role can do. */
export function roleLead(role: Role, lang: Lang): string {
  return t(lang, ROLE_LEADS[role]);
}

/**
 * What changing an account's role will do, said before it is confirmed
 * (docs/API.md, `POST /api/admin/accounts/{id}/role`): a promotion to
 * administrator signs every device out and gives a new invite; any other
 * change keeps the devices signed in, closes an open admin window when an
 * administrator is demoted, and holds from the next press.
 */
export function roleConsequences(
  account: Pick<AdminAccount, 'name' | 'role' | 'disabled' | 'hasPassword' | 'devices'>,
  next: Role,
  lang: Lang,
  self = false,
): string[] {
  if (next === account.role) return [t(lang, 'admin.role.same')];
  const name = account.name;
  const said: string[] = [];
  if (next === 'admin') {
    if (account.disabled) {
      said.push(format(lang, 'admin.role.toAdmin.disabled', { name }));
    } else {
      said.push(format(lang, 'admin.role.toAdmin.signOut', { name }));
      said.push(t(lang, 'admin.role.toAdmin.invite'));
    }
    said.push(
      t(
        lang,
        account.hasPassword ? 'admin.role.toAdmin.oldPassword' : 'admin.role.toAdmin.newPassword',
      ),
    );
  } else {
    said.push(format(lang, 'admin.role.stays', { name }));
    if (account.role === 'admin') said.push(t(lang, 'admin.role.fromAdmin'));
    if (self) said.push(t(lang, 'admin.role.self'));
  }
  return said;
}

/** A number with its word: "3 eszköz", "1 device", "2 devices". */
type Counted = 'device' | 'minute' | 'second' | 'notice';
const COUNTED: Record<Counted, [MessageKey, MessageKey]> = {
  device: ['admin.count.devices.one', 'admin.count.devices'],
  minute: ['admin.count.minutes.one', 'admin.count.minutes'],
  second: ['admin.count.seconds.one', 'admin.count.seconds'],
  notice: ['admin.count.unread.one', 'admin.count.unread'],
};

export function counted(lang: Lang, key: Counted, n: number): string {
  const keys = COUNTED;
  const [one, many] = keys[key];
  return format(lang, n === 1 ? one : many, { n });
}

/**
 * How long to wait, in words: seconds under a minute, else whole minutes
 * (rounded up, so that the wait is never shorter than said).
 */
export function waitWords(seconds: number, lang: Lang): string {
  const s = Math.max(1, Math.ceil(seconds));
  if (s < 60) return counted(lang, 'second', s);
  return counted(lang, 'minute', Math.ceil(s / 60));
}

/** The admin window's line: open for how long, or closed. */
export function windowText(open: boolean, remaining: number, lang: Lang): string {
  if (!open) return t(lang, 'admin.window.closed');
  if (remaining < 60) return t(lang, 'admin.window.lastMinute');
  const minutes = Math.floor(remaining / 60);
  return format(lang, minutes === 1 ? 'admin.window.open.one' : 'admin.window.open', {
    n: minutes,
  });
}

/**
 * A moment of the past in natural words: "az imént", "ma 10:42", "tegnap
 * 18:05", "3 napja", or the date. In the browser's own time zone.
 */
export function agoText(iso: string, lang: Lang, now: Date = new Date()): string {
  const moment = new Date(iso);
  if (Number.isNaN(moment.getTime())) return '';
  const minutes = (now.getTime() - moment.getTime()) / 60_000;
  if (minutes >= -5 && minutes < 15) return t(lang, 'admin.ago.now');
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const days = Math.ceil((startOfToday - moment.getTime()) / 86_400_000);
  if (days >= 2 && days < 7) return format(lang, 'admin.ago.days', { n: days });
  return formatMoment(iso, lang, now);
}

/** "Utoljára itt járt: ma 10:42", or that the invite was never opened. */
export function lastSeenText(
  account: Pick<AdminAccount, 'state' | 'lastSeen'>,
  lang: Lang,
  now: Date = new Date(),
): string {
  if (account.state === 'never-opened' || account.lastSeen === undefined) {
    return t(lang, 'admin.account.neverOpened');
  }
  return format(lang, 'admin.account.lastSeen', { when: agoText(account.lastSeen, lang, now) });
}

/** Where an account stands: signed in on how many devices, signed out, disabled. */
export function accountStateText(
  account: Pick<AdminAccount, 'state' | 'devices' | 'disabled'>,
  lang: Lang,
): string {
  if (account.disabled) return t(lang, 'admin.account.disabled');
  switch (account.state) {
    case 'never-opened':
      return t(lang, 'admin.account.state.never');
    case 'signed-out':
      return t(lang, 'admin.account.state.out');
    default:
      return format(lang, 'admin.account.state.in', {
        devices: counted(lang, 'device', account.devices),
      });
  }
}

/**
 * How long an invite works goes by the account's role (docs/API.md): an
 * administrator's link waits 30 days for its first use and then signs in 3
 * devices within 24 hours; an editor's or a viewer's (a family link) works
 * for 180 days from the moment it is made, on several devices.
 */
function familyLink(role: Role): boolean {
  return role !== 'admin';
}

/** The newest invite of an account, in words. */
export function inviteText(
  invite: InviteInfo | null,
  role: Role,
  lang: Lang,
  now: Date = new Date(),
): string {
  if (invite === null) return t(lang, 'admin.invite.none');
  const date = invite.expires === undefined ? '' : formatMoment(invite.expires, lang, now);
  const until = familyLink(role)
    ? format(lang, 'admin.invite.family', { date })
    : format(
        lang,
        invite.state === 'open' ? 'admin.invite.open.until' : 'admin.invite.unused.until',
        {
          date,
        },
      );
  switch (invite.state) {
    case 'unused':
      return `${t(lang, 'admin.invite.unused')} ${until}`;
    case 'open':
      // A family link's uses count every opening by a browser that keeps
      // no cookie, so they are sign-ins, not devices.
      return `${
        familyLink(role)
          ? format(lang, 'admin.invite.open.family', { n: invite.uses })
          : format(lang, 'admin.invite.open', { devices: counted(lang, 'device', invite.uses) })
      } ${until}`;
    case 'spent':
      return t(lang, 'admin.invite.spent');
    case 'expired':
      return t(lang, 'admin.invite.expired');
    default:
      return t(lang, 'admin.invite.ended');
  }
}

/** Whether the invite can still be ended ("Meghívó visszavonása"). */
export function inviteWorks(invite: InviteInfo | null): boolean {
  return invite !== null && (invite.state === 'unused' || invite.state === 'open');
}

/** What the sheet says about the link's lifetime and use, by the account's role. */
export function lifetimeText(
  expires: string,
  role: Role,
  lang: Lang,
  now: Date = new Date(),
): string {
  const date = formatMoment(expires, lang, now);
  const life = familyLink(role)
    ? format(lang, 'admin.invite.family', { date })
    : format(lang, 'admin.share.lifetime', { date });
  return `${life} ${t(lang, 'admin.share.replaces')}`;
}

/**
 * The message that goes with the link, in the language of the account:
 * "Kedves Mama! …". `greeting` is the name as the administrator wants to
 * address the person; it stands alone, without a suffix.
 */
export function inviteMessage(lang: Lang, greeting: string, link: string): string {
  const name = greeting.trim();
  const head =
    name === ''
      ? t(lang, 'admin.share.message.hello')
      : format(lang, 'admin.share.message.dear', { name });
  return `${head}\n\n${format(lang, 'admin.share.message.body', { link })}`;
}

// --- notices and warnings -------------------------------------------------------

/** The codes of `GET /api/admin/status` `alerts` (docs/API.md, "The site's status"). */
export const ALERTS = [
  'needs-admin',
  'backup-overdue',
  'backup-failed',
  'backup-offsite-failing',
  'journal-damaged',
  'accounts-damaged',
  'not-saved',
  'storage-full',
  'photos-waiting',
  'snapshots-dropped',
] as const;

/** The kinds of notices (docs/API.md, "Notices"). */
export const NOTICE_KINDS = [
  'new-device',
  'device-limit',
  'password-set',
  'wrong-password',
  'unrecorded-change',
] as const;

/** A warning of the site's status, as one plain sentence with what to do. */
export function alertText(code: string, lang: Lang): string {
  const key = `admin.alert.${code}` as MessageKey;
  return (ALERTS as readonly string[]).includes(code) ? t(lang, key) : t(lang, 'admin.alert.other');
}

/** A notice as one sentence: who, which device, what happened. */
export function noticeText(notice: Notice, lang: Lang): string {
  const name = notice.name?.trim() || t(lang, 'admin.notice.someone');
  const device = notice.device?.trim() || t(lang, 'admin.notice.unknownDevice');
  if (notice.kind === 'new-device') {
    const text = format(
      lang,
      notice.replaced ? 'admin.notice.new-device.replaced' : 'admin.notice.new-device',
      {
        name,
        device,
        replaced: notice.replaced ?? '',
      },
    );
    // Further sign-ins with the same invite are counted in one notice.
    return (notice.count ?? 0) > 1
      ? `${text} ${format(lang, 'admin.notice.count', { n: notice.count ?? 0 })}`
      : text;
  }
  const key = `admin.notice.${notice.kind}` as MessageKey;
  return (NOTICE_KINDS as readonly string[]).includes(notice.kind)
    ? format(lang, key, { name, device })
    : t(lang, 'admin.notice.other');
}

// --- refusals --------------------------------------------------------------------

/** Codes of the admin routes and what each says (with what to do next). */
const FAILURES: Readonly<Record<string, MessageKey>> = {
  network: 'error.network',
  unavailable: 'error.network',
  internal: 'admin.error.generic',
  'rate-limited': 'error.rate',
  'wrong-password': 'admin.error.wrongPassword',
  'too-many-attempts': 'admin.error.tooMany',
  'no-password': 'admin.error.noPassword',
  'password-too-short': 'error.passwordShort',
  'password-too-long': 'error.passwordLong',
  'password-weak': 'error.passwordWeak',
  'fresh-link-required': 'error.freshLink',
  'person-taken': 'admin.error.personTaken',
  'too-many-accounts': 'admin.error.tooManyAccounts',
  'last-admin': 'admin.error.lastAdmin',
  'not-admin': 'admin.error.notAdmin',
  'account-disabled': 'admin.error.accountDisabled',
  'not-found': 'admin.error.notFound',
  forbidden: 'admin.error.forbidden',
  'step-up-required': 'admin.error.stepUp',
  'storage-full': 'admin.error.storageFull',
  'not-saved': 'admin.error.notSaved',
  'invalid-input': 'admin.error.input',
  'invalid-json': 'admin.error.generic',
  'body-too-large': 'admin.error.input',
};

const FIELDS: Readonly<Record<string, MessageKey>> = {
  name: 'admin.error.input.name',
  phone: 'admin.error.input.phone',
  person: 'admin.error.input.person',
  role: 'admin.error.input.generic',
  lang: 'admin.error.input.generic',
  textSize: 'admin.error.input.generic',
};

/** Every code an admin screen can meet, for the tests. */
export const ADMIN_FAILURE_CODES = Object.keys(FAILURES);

/** What a refused admin action says. */
export function adminFailureText(lang: Lang, fail: Failure): string {
  const wait = fail.values.retryAfter;
  if (fail.code === 'wrong-password' || fail.code === 'too-many-attempts') {
    return format(lang, FAILURES[fail.code]!, { wait: waitWords(wait ?? 1, lang) });
  }
  if (fail.code === 'rate-limited' && wait !== undefined && wait > 0) {
    return format(lang, 'admin.error.rateWait', { wait: waitWords(wait, lang) });
  }
  if (fail.code === 'invalid-input' && fail.field !== undefined && FIELDS[fail.field]) {
    return t(lang, FIELDS[fail.field]!);
  }
  const key = FAILURES[fail.code] ?? 'admin.error.generic';
  return format(lang, key, fail.values);
}
