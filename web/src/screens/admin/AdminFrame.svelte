<script lang="ts">
  // The admin area (/admin and its pages, lib/admin/pages.ts), inside the
  // site's own frame: the bar stays, so Kezdőlap, Keresés and Előző work as
  // everywhere. Reached from "A családfáról" by administrators only; anybody
  // else who types the address is told, in one friendly sentence, that this
  // part is for the administrators.
  //
  // At the top of every page the state of the admin window ("Az admin jelszó
  // megadva, még 24 percig érvényes" · Zárolás). When an action needs the
  // password, the prompt takes the place of the page (which stays in the
  // document, hidden, with everything typed) until the password is given or
  // the prompt is closed.
  // First: the admin area's sentences join the catalogue before anything else
  // of this chunk runs (lib/message-parts.ts).
  import '../../lib/admin/messages';
  import '../../components/admin/admin.css';
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import type { AppState } from '../../lib/app.svelte';
  import { t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { routePath, type Router } from '../../lib/router.svelte';
  import type { TreeIndex } from '../../lib/tree/model';
  import { fullName } from '../../lib/tree/names';
  import { AdminState } from '../../lib/admin/admin.svelte';
  import { adminApi, type AdminApi } from '../../lib/admin/api';
  import { setAdminContext } from '../../lib/admin/context.svelte';
  import {
    adminPage,
    adminPath,
    PAGE_TITLES,
    pageTitle,
    parentPage,
    type AdminPage,
  } from '../../lib/admin/pages';
  import PasswordPrompt from '../../components/admin/PasswordPrompt.svelte';
  import UpLink from '../../components/admin/UpLink.svelte';
  import WindowBar from '../../components/admin/WindowBar.svelte';
  import AccountEditScreen from './AccountEditScreen.svelte';
  import AccountNewScreen from './AccountNewScreen.svelte';
  import AccountRoleScreen from './AccountRoleScreen.svelte';
  import AccountScreen from './AccountScreen.svelte';
  import AccountsScreen from './AccountsScreen.svelte';
  import AdminHome from './AdminHome.svelte';
  import InviteScreen from './InviteScreen.svelte';
  import NoticesScreen from './NoticesScreen.svelte';
  import PasswordScreen from './PasswordScreen.svelte';
  import SettingsScreen from './SettingsScreen.svelte';
  import AuditScreen from './AuditScreen.svelte';
  import BackupScreen from './BackupScreen.svelte';
  import HistoryScreen from './HistoryScreen.svelte';
  import ImportScreen from './ImportScreen.svelte';
  import RepairScreen from './RepairScreen.svelte';
  import RevertScreen from './RevertScreen.svelte';
  import SnapshotsScreen from './SnapshotsScreen.svelte';
  import StorageScreen from './StorageScreen.svelte';
  import TrashScreen from './TrashScreen.svelte';
  import type { Change } from '../../lib/api';
  import type { TreeState } from '../../lib/admin/context.svelte';

  interface Props {
    app: AppState;
    router: Router;
    index: TreeIndex;
    /** What follows /admin in the address. */
    path: string;
    phone: boolean;
    /** The tree was replaced or bulk-changed (import, restore, revert, repair): fetch it again. */
    ontree?: (rev: number, state?: TreeState) => void;
    /** One ordinary change of the tree (a photo given back from the trash). */
    onchange?: (change: Change) => void;
    /** The tree is at this revision now (somebody else changed it): fetch it if behind. */
    onrev?: (rev: number) => void;
    /** The page's name for the browser's tab and history ("Lomtár – Adminisztráció"). */
    ontitle?: (title: string) => void;
    /** The tests pass their own. */
    api?: AdminApi;
  }

  let {
    app,
    router,
    index,
    path,
    phone,
    ontree,
    onchange,
    onrev,
    ontitle,
    api = adminApi,
  }: Props = $props();

  const lang = $derived(app.lang);
  const isAdmin = $derived(app.me?.account.role === 'admin');
  const page = $derived(adminPage(path));
  const parent = $derived(parentPage(page));

  const admin = untrack(
    () =>
      new AdminState({
        api,
        host: {
          get me() {
            return app.me;
          },
          noteStepUp: (stepUp) => app.noteStepUp(stepUp),
          endSession: () => app.endSession(),
        },
      }),
  );

  const route = (target: AdminPage) => ({ name: 'admin' as const, path: adminPath(target) });

  setAdminContext({
    get lang() {
      return app.lang;
    },
    get me() {
      return app.me!;
    },
    state: admin,
    get api() {
      return api;
    },
    get index() {
      return index;
    },
    get phone() {
      return phone;
    },
    go(target, how = 'push') {
      if (how === 'replace') router.replace(route(target));
      else router.go(route(target));
    },
    href: (target) => routePath(route(target)),
    leave(target) {
      if (router.previous === routePath(route(target))) router.back();
      else router.replace(route(target));
    },
    personName(id) {
      const person = id === null ? undefined : index.persons.get(id);
      return person ? fullName(person, app.lang) || t(app.lang, 'tree.unknownName') : null;
    },
    home: () => router.go({ name: 'home' }),
    treeChanged: (rev, state) => ontree?.(rev, state),
    changed: (change) => onchange?.(change),
    noteRev: (rev) => onrev?.(rev),
  });

  const upLabel = (target: AdminPage): string => {
    switch (target.kind) {
      case 'home':
        return t(lang, 'admin.title');
      case 'accounts':
        return t(lang, 'admin.section.accounts');
      case 'history':
        return t(lang, PAGE_TITLES.history!);
      default:
        return t(lang, 'admin.up.account');
    }
  };

  onMount(() => {
    if (isAdmin) void admin.refresh();
    const timer = window.setInterval(() => admin.tick(), 5000);
    return () => window.clearInterval(timer);
  });

  // Every page names itself in the title, in the language of the page, so
  // that the tab, the history and a screen reader's "where am I" tell the
  // pages of the admin area apart.
  $effect(() => {
    const key = pageTitle(page);
    const area = t(lang, 'admin.title');
    const name = key === null ? t(lang, 'missing.title') : t(lang, key);
    ontitle?.(page.kind === 'home' ? area : `${name} – ${area}`);
  });

  // Leaving the admin area: whatever waited for the password is given up,
  // and an invite link still on the screen is forgotten.
  onDestroy(() => admin.dispose());

  // The prompt closed: the page comes back, at its heading.
  let content: HTMLElement | undefined = $state();
  let wasAsking = false;
  $effect(() => {
    const asking = admin.asking;
    if (wasAsking && !asking) {
      void tick().then(() => content?.querySelector<HTMLElement>('h1')?.focus());
    }
    wasAsking = asking;
  });
</script>

{#if !isAdmin}
  <div class="adm-page" data-admin="refused">
    <h1 tabindex="-1">{t(lang, 'admin.title')}</h1>
    <p class="adm-lead" data-refused="not-admin">{t(lang, 'admin.notAdmin')}</p>
    <div class="adm-actions">
      <a class="d-btn" href="/" onclick={inApp(() => router.go({ name: 'home' }))}>
        {t(lang, 'missing.home')}
      </a>
    </div>
  </div>
{:else}
  <div class="adm-page" data-admin={page.kind}>
    <WindowBar {lang} {admin} needsFreshLink={app.needsFreshLink} />
    {#if admin.asking}
      <PasswordPrompt {lang} {admin} />
    {/if}
    <div class="adm-content" hidden={admin.asking} bind:this={content}>
      {#if parent}
        <UpLink
          label={upLabel(parent)}
          href={routePath(route(parent))}
          onfollow={() => router.go(route(parent))}
        />
      {/if}
      {#key path}
        {#if page.kind === 'home'}
          <AdminHome />
        {:else if page.kind === 'accounts'}
          <AccountsScreen />
        {:else if page.kind === 'accountNew'}
          <AccountNewScreen />
        {:else if page.kind === 'account'}
          <AccountScreen id={page.id} />
        {:else if page.kind === 'accountEdit'}
          <AccountEditScreen id={page.id} />
        {:else if page.kind === 'accountRole'}
          <AccountRoleScreen id={page.id} />
        {:else if page.kind === 'accountInvite'}
          <InviteScreen id={page.id} />
        {:else if page.kind === 'notices'}
          <NoticesScreen />
        {:else if page.kind === 'settings'}
          <SettingsScreen />
        {:else if page.kind === 'password'}
          <PasswordScreen />
        {:else if page.kind === 'import'}
          <ImportScreen />
        {:else if page.kind === 'history'}
          <HistoryScreen />
        {:else if page.kind === 'revert'}
          <RevertScreen />
        {:else if page.kind === 'snapshots'}
          <SnapshotsScreen />
        {:else if page.kind === 'audit'}
          <AuditScreen />
        {:else if page.kind === 'trash'}
          <TrashScreen />
        {:else if page.kind === 'storage'}
          <StorageScreen />
        {:else if page.kind === 'backup'}
          <BackupScreen />
        {:else if page.kind === 'repair'}
          <RepairScreen />
        {:else}
          <h1 tabindex="-1">{t(lang, 'admin.title')}</h1>
          <p class="adm-lead">{t(lang, 'admin.missing')}</p>
        {/if}
      {/key}
    </div>
  </div>
{/if}
