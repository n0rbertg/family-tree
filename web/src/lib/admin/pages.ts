// The pages of the admin area and their addresses. Every task has a page of
// its own under /admin (lib/router.svelte.ts hands over what follows it), so
// that the browser's Back button, a reload and a bookmark work there too.
// Only ids travel in these addresses: never a name, a token or a link.
//
//   /admin                         the admin home: a list of the sections
//   /admin/password                setting or changing one's admin password
//   /admin/accounts                every account, as cards
//   /admin/accounts/new            a new account and its invite
//   /admin/accounts/<id>           one account: invite, devices, disabling
//   /admin/accounts/<id>/edit      its name, language, text size, person
//   /admin/accounts/<id>/role      its role, with what a change does
//   /admin/accounts/<id>/invite    a new invite and the share sheet
//   /admin/notices                 the notices and the site's warnings
//   /admin/settings                the contact shown on an expired invite
//   /admin/import                  import (analyse, confirm) and export
//   /admin/history                 the tree's history, by account
//   /admin/history/revert          one account's changes taken back since a time
//   /admin/history/snapshots       the kept states of the tree, restore, download
//   /admin/history/audit           sign-ins, refusals, admin actions
//   /admin/trash                   removed photos: restore, delete for good
//   /admin/storage                 the storage meter, unattached uploads
//   /admin/backup                  the last backup and the site's state
//   /admin/repair                  a tree that needs an administrator
import type { MessageKey } from '../i18n';

export type AdminPage =
  | { kind: 'home' }
  | { kind: 'password' }
  | { kind: 'accounts' }
  | { kind: 'accountNew' }
  | { kind: 'account'; id: string }
  | { kind: 'accountEdit'; id: string }
  | { kind: 'accountRole'; id: string }
  | { kind: 'accountInvite'; id: string }
  | { kind: 'notices' }
  | { kind: 'settings' }
  | { kind: 'import' }
  | { kind: 'history' }
  | { kind: 'revert' }
  | { kind: 'snapshots' }
  | { kind: 'audit' }
  | { kind: 'trash' }
  | { kind: 'storage' }
  | { kind: 'backup' }
  | { kind: 'repair' }
  | { kind: 'missing' };

/** An account id as the server makes them: "a" and ten hexadecimal digits (a few more allowed). */
const ACCOUNT_ID = /^a[0-9a-f]{6,32}$/;

/** The page that the part of the address after /admin stands for. */
export function adminPage(path: string): AdminPage {
  const parts = path === '' ? [] : path.split('/');
  const [first, second, third, ...rest] = parts;
  if (rest.length > 0) return { kind: 'missing' };
  if (first === undefined) return { kind: 'home' };
  if (second === undefined) {
    switch (first) {
      case 'password':
      case 'accounts':
      case 'notices':
      case 'settings':
      case 'import':
      case 'history':
      case 'trash':
      case 'storage':
      case 'backup':
      case 'repair':
        return { kind: first };
      default:
        return { kind: 'missing' };
    }
  }
  if (first === 'history') {
    if (third !== undefined) return { kind: 'missing' };
    switch (second) {
      case 'revert':
      case 'snapshots':
      case 'audit':
        return { kind: second };
      default:
        return { kind: 'missing' };
    }
  }
  if (first !== 'accounts') return { kind: 'missing' };
  if (second === 'new') return third === undefined ? { kind: 'accountNew' } : { kind: 'missing' };
  if (!ACCOUNT_ID.test(second)) return { kind: 'missing' };
  switch (third) {
    case undefined:
      return { kind: 'account', id: second };
    case 'edit':
      return { kind: 'accountEdit', id: second };
    case 'role':
      return { kind: 'accountRole', id: second };
    case 'invite':
      return { kind: 'accountInvite', id: second };
    default:
      return { kind: 'missing' };
  }
}

/** The part of the address after /admin for a page ('' for the home). */
export function adminPath(page: AdminPage): string {
  switch (page.kind) {
    case 'home':
    case 'missing':
      return '';
    case 'password':
    case 'accounts':
    case 'notices':
    case 'settings':
    case 'import':
    case 'history':
    case 'trash':
    case 'storage':
    case 'backup':
    case 'repair':
      return page.kind;
    case 'revert':
    case 'snapshots':
    case 'audit':
      return `history/${page.kind}`;
    case 'accountNew':
      return 'accounts/new';
    case 'account':
      return `accounts/${page.id}`;
    case 'accountEdit':
      return `accounts/${page.id}/edit`;
    case 'accountRole':
      return `accounts/${page.id}/role`;
    case 'accountInvite':
      return `accounts/${page.id}/invite`;
  }
}

/** The page a page leads back up to (its "parent" in the list above). */
export function parentPage(page: AdminPage): AdminPage | null {
  switch (page.kind) {
    case 'home':
      return null;
    case 'accountNew':
    case 'account':
      return { kind: 'accounts' };
    case 'accountEdit':
    case 'accountRole':
    case 'accountInvite':
      return { kind: 'account', id: page.id };
    case 'revert':
    case 'snapshots':
    case 'audit':
      return { kind: 'history' };
    default:
      return { kind: 'home' };
  }
}

/** An entry of the admin home. `page` null: named only, not built yet. */
export interface AdminSection {
  key: string;
  title: MessageKey;
  lead: MessageKey | null;
  page: AdminPage | null;
}

export const SECTIONS: readonly AdminSection[] = [
  {
    key: 'accounts',
    title: 'admin.section.accounts',
    lead: 'admin.section.accounts.lead',
    page: { kind: 'accounts' },
  },
  {
    key: 'notices',
    title: 'admin.section.notices',
    lead: 'admin.section.notices.lead',
    page: { kind: 'notices' },
  },
  {
    key: 'settings',
    title: 'admin.section.settings',
    lead: 'admin.section.settings.lead',
    page: { kind: 'settings' },
  },
  {
    key: 'password',
    title: 'admin.section.password',
    lead: 'admin.section.password.lead',
    page: { kind: 'password' },
  },
  {
    key: 'import',
    title: 'admin.section.import',
    lead: 'admin.section.import.lead',
    page: { kind: 'import' },
  },
  {
    key: 'history',
    title: 'admin.section.history',
    lead: 'admin.section.history.lead',
    page: { kind: 'history' },
  },
  {
    key: 'trash',
    title: 'admin.section.trash',
    lead: 'admin.section.trash.lead',
    page: { kind: 'trash' },
  },
  {
    key: 'storage',
    title: 'admin.section.storage',
    lead: 'admin.section.storage.lead',
    page: { kind: 'storage' },
  },
  {
    key: 'backup',
    title: 'admin.section.backup',
    lead: 'admin.section.backup.lead',
    page: { kind: 'backup' },
  },
];

/** The title of each page of the second half, for its heading and the link up. */
export const PAGE_TITLES: Partial<Record<AdminPage['kind'], MessageKey>> = {
  import: 'admin.section.import',
  history: 'admin.section.history',
  revert: 'admin.revert.title',
  snapshots: 'admin.snapshots.title',
  audit: 'admin.audit.title',
  trash: 'admin.section.trash',
  storage: 'admin.section.storage',
  backup: 'admin.section.backup',
  repair: 'admin.repair.title',
};

/**
 * What a page is called in the browser's tab and history, in the admin
 * area's own words: the same as its heading, except one account's page,
 * which is named by the list it belongs to (no name of anybody in a title
 * that the browser keeps). Null for a page that does not exist.
 */
export function pageTitle(page: AdminPage): MessageKey | null {
  switch (page.kind) {
    case 'home':
      return 'admin.title';
    case 'accounts':
    case 'account':
      return 'admin.section.accounts';
    case 'accountNew':
      return 'admin.new.title';
    case 'accountEdit':
      return 'admin.edit.title';
    case 'accountRole':
      return 'admin.role.title';
    case 'accountInvite':
      return 'admin.invite.title';
    case 'notices':
      return 'admin.section.notices';
    case 'settings':
      return 'admin.section.settings';
    case 'password':
      return 'admin.section.password';
    case 'missing':
      return null;
    default:
      return PAGE_TITLES[page.kind] ?? null;
  }
}
