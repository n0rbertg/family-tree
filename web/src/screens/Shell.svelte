<script lang="ts">
  // The signed-in site with a tree: the always-visible bar and the screen the
  // address names (lib/router.svelte.ts). Wide windows: the bar on top.
  // Phones (under 700 px): a slim strip with the two switches on top, the
  // three-button bar at the bottom; a person's page is a full sheet with
  // "Bezárás" instead.
  import { tick, untrack } from 'svelte';
  import BottomBar from '../components/BottomBar.svelte';
  import ConfirmUndo from '../components/ConfirmUndo.svelte';
  import LinkIcon from '../components/icons/LinkIcon.svelte';
  import OpenIcon from '../components/icons/OpenIcon.svelte';
  import PersonAddIcon from '../components/icons/PersonAddIcon.svelte';
  import PhotoIcon from '../components/icons/PhotoIcon.svelte';
  import PersonActions from '../components/PersonActions.svelte';
  import SavedNote from '../components/SavedNote.svelte';
  import Sheet from '../components/Sheet.svelte';
  import TopBar from '../components/TopBar.svelte';
  import UndoButton from '../components/UndoButton.svelte';
  import type { Relation } from '../lib/add/relations';
  import type { Api, LastChange, PersonDetails, TextSize } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes } from '../lib/change.svelte';
  import type { Drafts } from '../lib/drafts';
  import { format, t, type Lang, type MessageKey } from '../lib/i18n';
  import { inApp, plainClick } from '../lib/links';
  import { failureText, type Failure } from '../lib/messages';
  import { factsOf, remember, type PanelMemory } from '../lib/panel-details';
  import { routePath, type Route, type Router } from '../lib/router.svelte';
  import { peopleList } from '../lib/search';
  import { xhrTransport } from '../lib/photos/upload';
  import { Uploader } from '../lib/photos/uploader.svelte';
  import { fullName } from '../lib/tree/names';
  import { startPerson } from '../lib/tree/relatives';
  import type { AskUndo } from '../lib/undo-confirm';
  import type { AddParentRequest } from '../lib/tree/events';
  import type { TreeStore } from '../lib/tree/store.svelte';
  import { adaptViewModel } from '../lib/tree/adapter';
  import AboutScreen from './AboutScreen.svelte';
  import AddScreen from './AddScreen.svelte';
  import EditScreen from './EditScreen.svelte';
  import MissingScreen from './MissingScreen.svelte';
  import PersonScreen from './PersonScreen.svelte';
  import PhotoAddScreen from './PhotoAddScreen.svelte';
  import PhotoViewScreen from './PhotoViewScreen.svelte';
  import RelationsScreen from './RelationsScreen.svelte';
  import SearchScreen from './SearchScreen.svelte';
  import TreeScreen from './TreeScreen.svelte';

  interface Props {
    app: AppState;
    router: Router;
    store: TreeStore;
    api: Pick<
      Api,
      | 'person'
      | 'about'
      | 'editPerson'
      | 'deletePerson'
      | 'addRelative'
      | 'removeRelationship'
      | 'setMarriage'
      | 'personPhotos'
      | 'attachPhoto'
      | 'setMainPhoto'
      | 'removePhoto'
      | 'orderPhotos'
    >;
    /** Every change of the tree goes through here. */
    changes: Changes;
    /** Unsaved text of the forms in this browser. */
    drafts: Drafts;
  }

  let { app, router, store, api, changes, drafts }: Props = $props();

  /** Below this width the screen takes the phone's arrangement. */
  const PHONE = '(max-width: 699px)';
  let phone = $state(window.matchMedia(PHONE).matches);
  $effect(() => {
    const query = window.matchMedia(PHONE);
    const changed = (): void => {
      phone = query.matches;
    };
    query.addEventListener('change', changed);
    return () => query.removeEventListener('change', changed);
  });

  const lang = $derived(app.lang);
  const index = $derived(store.index);
  const route = $derived(router.route);
  const home = $derived(index ? startPerson(index, app.me?.person ?? null) : null);

  // Keresés sorts everybody the Hungarian way, which takes a moment on a
  // slow phone with a large tree: done ahead, while the browser has nothing
  // else to do, so that Keresés opens at once.
  $effect(() => {
    const tree = index;
    if (!tree || route.name === 'search') return;
    if (typeof window.requestIdleCallback !== 'function') {
      const timer = window.setTimeout(() => peopleList(tree), 2000);
      return () => window.clearTimeout(timer);
    }
    const handle = window.requestIdleCallback(() => peopleList(tree), { timeout: 10_000 });
    return () => window.cancelIdleCallback(handle);
  });

  /** Who the tree is centred on, or null when the route is not the tree. */
  const focusId = $derived(route.name === 'home' ? home : route.name === 'tree' ? route.id : null);
  const known = (id: string | null): boolean => id !== null && (index?.persons.has(id) ?? false);

  // A form stays on the screen when its person leaves the tree while it is
  // open (somebody else deleted them): the form itself says that what was
  // typed cannot be saved, instead of being swapped for "Ez a személy nem
  // szerepel a családfán" without a word about it.
  let formShownFor = $state<string | null>(null);
  $effect(() => {
    if ((route.name === 'edit' || route.name === 'add') && known(route.id)) {
      formShownFor = routePath(route);
    }
  });
  const formHere = (id: string): boolean => known(id) || formShownFor === routePath(route);

  const photoHref = (photoId: string): string => `/api/media/${photoId}/avatar`;
  const portraitHref = (photoId: string): string => `/api/media/${photoId}/thumb`;
  const treeHref = (personId: string): string =>
    personId === home ? '/' : routePath({ name: 'tree', id: personId });
  const personHref = (personId: string): string => routePath({ name: 'person', id: personId });
  const editHref = (personId: string): string => routePath({ name: 'edit', id: personId });
  const addHref = (personId: string, relation: Relation | null = null): string =>
    routePath({ name: 'add', id: personId, relation });
  const relationsHref = (personId: string): string =>
    routePath({ name: 'relations', id: personId });
  const photoAddHref = (personId: string): string => routePath({ name: 'photoAdd', id: personId });
  const photoViewHref = (personId: string, photo: string): string =>
    routePath({ name: 'photoView', id: personId, photo });
  const mediaHref = (photoId: string): string => `/api/media/${photoId}`;

  // "Fénykép hozzáadása" (lib/photos/uploader.svelte.ts): one for the whole
  // signed-in page, so that a chosen file and an upload under way outlive
  // the screen, and there is never more than one upload at a time. What it
  // adds goes through the change layer like every change of the tree.
  const uploader = new Uploader({
    transport: xhrTransport(),
    attach: (personId, rev, photo) => api.attachPhoto(personId, rev, photo),
    rev: () => store.rev,
    refresh: () => store.refresh(),
    async commit(change, personId) {
      if (change.seq === 0) {
        // The person had this photo already: an earlier press went through
        // and only its answer was lost. Nothing to undo here, but the copy
        // of the tree may not have it yet.
        store.noteRev(change.rev);
        return;
      }
      const outcome = await changes.run(
        async () => change,
        'photo',
        nameOf(personId) ?? '',
        undefined,
        // For the question before "Visszavonás" (lib/undo-confirm.ts).
        { op: 'add-photo', subject: { person: personId } },
      );
      // Another change was on its way at that moment: the copy of the tree
      // takes this one all the same (without the bar).
      if (outcome === null) store.apply(change);
    },
    readOnly: () => app.noteReadOnly(),
    setTimeout: (run, ms) => window.setTimeout(run, ms),
    clearTimeout: (handle) => window.clearTimeout(handle as number),
  });

  /**
   * The session ended while a photo was on its way: the chosen file cannot
   * be kept over the next sign-in, so "Fénykép hozzáadása" of that person
   * says so once afterwards (this tab only, like the address kept for after
   * the sign-in). Only to the same account: whoever signs in next on a
   * shared computer is told nothing about it, and the note is gone.
   */
  const LOST_KEY = 'ft.photo.lost';
  const lostPhoto = ((): string | null => {
    try {
      const kept = window.sessionStorage.getItem(LOST_KEY);
      window.sessionStorage.removeItem(LOST_KEY);
      if (kept === null) return null;
      const note: unknown = JSON.parse(kept);
      if (typeof note !== 'object' || note === null) return null;
      const { account, person } = note as { account?: unknown; person?: unknown };
      return typeof person === 'string' && account === app.me?.account.id ? person : null;
    } catch {
      return null;
    }
  })();
  function photoSignedOut(personId: string): void {
    try {
      const account = app.me?.account.id;
      if (account !== undefined) {
        window.sessionStorage.setItem(LOST_KEY, JSON.stringify({ account, person: personId }));
      }
    } catch {
      // storage switched off: the screen simply starts empty
    }
    uploader.clear();
    app.endSession();
  }

  /** Editing controls: for an editor or administrator only; a viewer sees none of them. */
  const canEdit = $derived(app.canEdit);

  function go(next: Route): void {
    router.go(next);
  }

  /**
   * The person page; `at` 'note': opened with "Tovább" under the note in the
   * side panel, so the page lands on the whole note. Kept with the entry of
   * the history (Back and Forward land there again), not in the address.
   */
  function openPage(personId: string, at?: 'note'): void {
    go({ name: 'person', id: personId });
    if (at === 'note') router.remember('ftAt', 'note');
  }
  // The note and last change the side panel has learnt, per person and
  // revision (lib/panel-details.ts): kept while the shell is up, so that
  // back on the tree from a person page the note is there at once. Begun
  // afresh for another account ("Ön" and the undo button are per account).
  // (Through the account's id alone: `app.me` is a new object after every
  // change of language or text size, which must not forget anything.)
  let panelMemory = $state.raw<PanelMemory>(new Map());
  const accountId = $derived(app.me?.account.id ?? null);
  $effect(() => {
    void accountId;
    panelMemory = new Map();
  });
  /** An answer of the person page: kept for the panel, and the tree fetched when it is newer. */
  function pageDetails(answer: PersonDetails, asked: number): void {
    panelMemory = remember(panelMemory, answer.person.id, factsOf(answer, asked));
    store.noteRev(answer.rev);
  }
  const pageAt = $derived(
    route.name === 'person' && router.recall('ftAt') === 'note' ? 'note' : null,
  );

  function centre(personId: string): void {
    go(personId === home ? { name: 'home' } : { name: 'tree', id: personId });
  }

  function chooseSize(size: TextSize): void {
    // The tree reads its numbers from the tokens when its text scale
    // changes: the attribute goes first.
    document.documentElement.dataset.textSize = size;
    void app.chooseTextSize(size);
  }

  // Where the keyboard focus goes when the address changes, for the eye and
  // for a screen reader:
  //   - another screen, or another person's page: its heading, and the page
  //     starts at its top;
  //   - the tree centred on somebody else: wherever it was, if that is still
  //     in the page (a button of the tree's bar); otherwise (the card or chip
  //     that was pressed has gone with the old layout) the card of the person
  //     now in the centre, so that the focus ring and a screen reader follow.
  let main: HTMLElement | undefined = $state();
  let shownKind = untrack(() => router.route.name);
  let shownPath = untrack(() => routePath(router.route));
  $effect(() => {
    const kind = route.name === 'home' ? 'tree' : route.name;
    const before = shownKind === 'home' ? 'tree' : shownKind;
    const path = routePath(route);
    const moved = path !== shownPath;
    shownKind = route.name;
    shownPath = path;
    if (!moved) return;
    if (before !== kind || kind === 'person' || kind === 'add' || kind === 'admin') {
      // The admin area's chunk may still be on its way the first time.
      const loaded = kind === 'admin' ? loadAdmin().catch(() => null) : Promise.resolve();
      void loaded.then(tick).then(() => {
        main?.querySelector<HTMLElement>('h1')?.focus();
        window.scrollTo(0, 0);
      });
      return;
    }
    if (kind !== 'tree') return;
    void tick().then(() => {
      const active = document.activeElement;
      if (active !== null && active !== document.body && active.isConnected) return;
      const card = main?.querySelector<HTMLElement>(
        '.tree[data-focus] a.card[aria-current="true"]',
      );
      (card ?? main?.querySelector<HTMLElement>('h1'))?.focus({ preventScroll: true });
    });
  });

  /**
   * "Bezárás" of a phone's sheet (and Escape): the tree centred on the
   * person shown, in one press however many relatives were opened on the
   * way. A step back when the sheet was opened from that very tree, so that
   * the browser's Back does not open the sheet again; otherwise a new step.
   */
  function closeSheet(personId: string): void {
    if (router.previous === treeHref(personId)) router.back();
    else centre(personId);
  }

  // The title of the browser's tab and history says which screen this is.
  const nameOf = (personId: string | null): string | null => {
    const person = personId === null ? undefined : index?.persons.get(personId);
    return person ? fullName(person, lang) || t(lang, 'tree.unknownName') : null;
  };
  /** The admin area's page names itself (AdminFrame, `ontitle`): its chunk has the words. */
  let adminTitle = $state<string | null>(null);
  const title = $derived.by((): string => {
    const site = t(lang, 'site.name');
    if (route.name === 'admin') return `${adminTitle ?? t(lang, 'admin.title')} – ${site}`;
    if (!index) return site;
    let page: string;
    switch (route.name) {
      case 'home':
      case 'tree': {
        const name = nameOf(focusId);
        if (name !== null) return format(lang, 'tree.title', { name });
        page = t(lang, 'missing.person.title');
        break;
      }
      case 'person':
        page = nameOf(route.id) ?? t(lang, 'missing.person.title');
        break;
      case 'edit': {
        const name = nameOf(route.id);
        page =
          name === null ? t(lang, 'missing.person.title') : `${t(lang, 'edit.title')}: ${name}`;
        break;
      }
      case 'add':
      case 'relations': {
        const name = nameOf(route.id);
        const what = t(lang, route.name === 'add' ? 'add.title' : 'rel.title');
        page = name === null ? t(lang, 'missing.person.title') : `${what}: ${name}`;
        break;
      }
      case 'photoAdd': {
        const name = nameOf(route.id);
        page =
          name === null
            ? t(lang, 'missing.person.title')
            : `${t(lang, 'photo.add.title')}: ${name}`;
        break;
      }
      case 'photoView': {
        const name = nameOf(route.id);
        page =
          name === null
            ? t(lang, 'missing.person.title')
            : format(lang, 'photo.view.title', { name });
        break;
      }
      case 'search':
        page = t(lang, 'search.title');
        break;
      case 'about':
        page = t(lang, 'about.title');
        break;
      default:
        page = t(lang, 'missing.title');
    }
    return `${page} – ${site}`;
  });
  $effect(() => {
    document.title = title;
  });

  // A signed-in device that opened an invite link, and what came of it.
  let inviteFail = $state<Failure | null>(null);
  async function useInvite() {
    inviteFail = await app.useOtherInvite();
  }
  const refusal = $derived.by((): MessageKey | null => {
    switch (app.otherRefused) {
      case 'device-limit':
        return 'home.other.deviceLimit';
      case 'expired':
        return 'home.other.expired';
      case 'refused':
        return 'home.other.refused';
      default:
        return null;
    }
  });

  const sheet = $derived(phone && route.name === 'person' && known(route.id));
  /** The form of a person: on a phone a full sheet of its own, as the person page. */
  const editSheet = $derived(phone && route.name === 'edit' && formHere(route.id) && canEdit);
  let editor: { requestLeave(): void } | undefined = $state();
  /** "Rokon hozzáadása" and "Kapcsolatok módosítása": on a phone a full sheet each, as the form. */
  const addSheet = $derived(phone && route.name === 'add' && formHere(route.id) && canEdit);
  const relationsSheet = $derived(
    phone && route.name === 'relations' && known(route.id) && canEdit,
  );
  let adder: { requestLeave(): void } | undefined = $state();

  /**
   * "Rokon hozzáadása" is done. Saved: the tree centred on the person just
   * added (or linked), in place of the form, so that the new card is in the
   * middle of the screen with the person it was added to beside, above or
   * below it, and the side panel (the peek bar on a phone) shows who it is.
   * Left: back to where the form was opened from, as the edit form does.
   */
  function leaveAdd(personId: string, why: 'saved' | 'left', added?: string): void {
    if (why === 'saved') {
      const target = added !== undefined && known(added) ? added : personId;
      router.replace(target === home ? { name: 'home' } : { name: 'tree', id: target });
      return;
    }
    if (router.previous !== null) router.back();
    else router.replace({ name: 'person', id: personId });
  }

  /** The first step of "Rokon hozzáadása" leads on to the form in its place. */
  function chooseRelation(personId: string, relation: Relation | null): void {
    router.replace({ name: 'add', id: personId, relation });
  }

  // A relative just added and taken back with "Visszavonás" is gone from
  // the tree: the screen that was centred on them goes back to the person
  // they had been added to, instead of "Ez a személy nem található".
  $effect(() => {
    const saved = changes.saved;
    if (!saved?.undone || saved.returnTo === undefined || !index) return;
    const shown =
      route.name === 'tree' || route.name === 'person' || route.name === 'edit' ? route.id : null;
    if (shown === null || index.persons.has(shown) || !index.persons.has(saved.returnTo)) return;
    const back = saved.returnTo;
    untrack(() => router.replace(back === home ? { name: 'home' } : { name: 'tree', id: back }));
  });

  /**
   * The form is done. Saved or left: back to where it was opened from (the
   * person page, the tree), one step back so that the browser's Back does
   * not open the form again; the person's page when the form was the first
   * page of the visit. Deleted: Kezdőlap, since the person's page is gone.
   */
  function leaveForm(personId: string, why: 'saved' | 'left' | 'deleted'): void {
    if (why === 'deleted') {
      router.replace({ name: 'home' });
      return;
    }
    if (router.previous !== null) router.back();
    else router.replace({ name: 'person', id: personId });
  }
  /**
   * Előző: one step back, as the browser's Back. While a form is open it
   * goes through the form, as Mégse does: a form with typed text asks first
   * ("Elveti, amit beírt?"), so that leaving it is never taken for saving.
   */
  function back(): void {
    if (route.name === 'edit' && editor) editor.requestLeave();
    else if (route.name === 'add' && adder) adder.requestLeave();
    else router.back();
  }

  /**
   * "Fénykép hozzáadása" and a photo's own screen are left for the person's
   * page: one step back when that is where they were opened from (so that
   * the browser's Back does not open them again), else in their place.
   */
  function toPerson(personId: string): void {
    if (router.previous === personHref(personId)) router.back();
    else router.replace({ name: 'person', id: personId });
  }
  /** Mégse of "Fénykép hozzáadása": back to wherever it was opened from. */
  function leavePhotoAdd(personId: string): void {
    if (router.previous !== null) router.back();
    else router.replace({ name: 'person', id: personId });
  }
  /** On a phone, the two photo screens are full sheets of their own, as the forms. */
  const photoSheet = $derived(
    phone &&
      ((route.name === 'photoAdd' && canEdit) || route.name === 'photoView') &&
      known(route.id),
  );

  /** "Bezárás" of the relationships sheet: the person's page it was opened from. */
  function closeRelations(personId: string): void {
    if (router.previous === personHref(personId)) router.back();
    else router.replace({ name: 'person', id: personId });
  }

  /** A dashed "+ Apa hozzáadása" card of the tree: the form for that parent ("+ Szülő": the first step). */
  function addParent(request: AddParentRequest): void {
    const relation = request.ghost === 'parent' ? null : request.ghost;
    go({ name: 'add', id: request.childId, relation });
  }

  /**
   * The admin area is a chunk of its own, fetched the first time an
   * administrator opens it: the family's pages never load it, and the main
   * bundle stays inside its budget (200 kB gzipped JS).
   */
  let adminModule: Promise<typeof import('./admin/AdminFrame.svelte').default> | null = null;
  function loadAdmin() {
    adminModule ??= import('./admin/AdminFrame.svelte').then((module) => module.default);
    // A failed fetch (a new version deployed meanwhile) may be tried again.
    adminModule.catch(() => (adminModule = null));
    return adminModule;
  }

  /** A tree with nobody in it, for the admin area while the site has no tree yet. */
  const EMPTY_INDEX = adaptViewModel({ rev: 0, persons: [], families: [] }).index;

  /**
   * The administrators replaced the tree or changed it as a whole: its state
   * is noted (a repaired tree can be edited again), the "Mentve" bar of a
   * change made to the old tree goes, and the copy is fetched again.
   */
  function treeChanged(rev: number, state?: 'ready' | 'empty' | 'needs-admin'): void {
    app.noteTree(rev, state);
    changes.reset();
    void store.refresh();
  }

  // "Biztosan visszavonja?": one dialog for the bar and every "Utolsó
  // módosítás" line (components/ConfirmUndo.svelte).
  let confirmUndo: ConfirmUndo | undefined = $state();
  const askUndo: AskUndo = (about, from) => confirmUndo?.ask(about, from) ?? Promise.resolve(false);

  const sheetName = $derived.by(() => {
    if (route.name !== 'person') return '';
    const person = index?.persons.get(route.id);
    return person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '';
  });
</script>

{#snippet notes()}
  <SavedNote {changes} {lang} canUndo={canEdit && !app.readOnly} confirm={askUndo} names={nameOf} />
  {#if store.stale}
    <div class="note" role="status">
      <p>{t(lang, 'tree.stale')}</p>
      <button type="button" class="btn" onclick={() => store.refresh()}>
        {t(lang, 'common.retry')}
      </button>
    </div>
  {/if}
  {#if app.me?.tree.state === 'needs-admin'}
    {#if app.me.account.role === 'admin'}
      <!-- Every administrator: what is wrong, and the way to the repair. -->
      <div class="note needs-admin" role="status" data-needs-admin="admin">
        <p>{t(lang, 'admin.banner.needsAdmin')}</p>
        {#if !(route.name === 'admin' && route.path === 'repair')}
          <a
            class="d-btn d-btn-primary"
            href="/admin/repair"
            onclick={inApp(() => go({ name: 'admin', path: 'repair' }))}
            data-action="open-repair"
          >
            <OpenIcon /><span>{t(lang, 'admin.repair.open')}</span>
          </a>
        {/if}
      </div>
    {:else}
      <p class="note" role="status" data-needs-admin="member">{t(lang, 'tree.needsAdmin')}</p>
    {/if}
  {/if}
  {#if app.needsFreshLink}
    <p class="note">{t(lang, 'error.freshLink')}</p>
  {/if}
  {#if app.otherInvite}
    <div class="note">
      <p>{t(lang, app.needsFreshLink ? 'home.other.freshLink' : 'home.other.lead')}</p>
      <button type="button" class="btn" disabled={app.busy} onclick={useInvite}>
        {t(lang, 'home.other.button')}
      </button>
    </div>
  {:else if app.sameAccount}
    <p class="note" role="status">{t(lang, 'home.other.same')}</p>
  {:else if refusal}
    <p class="note" role="status">{t(lang, refusal)}</p>
  {/if}
  {#if inviteFail}
    <p class="error" role="alert">{failureText(lang, inviteFail)}</p>
  {/if}
{/snippet}

{#snippet addButton(personId: string)}
  <a
    class="d-btn d-btn-wide"
    href={addHref(personId)}
    onclick={inApp(() => go({ name: 'add', id: personId, relation: null }))}
    data-action="add"
  >
    <PersonAddIcon /><span>{t(lang, 'action.addRelative')}</span>
  </a>
{/snippet}

{#snippet photoButton(personId: string)}
  <a
    class="d-btn d-btn-wide"
    href={photoAddHref(personId)}
    onclick={inApp(() => go({ name: 'photoAdd', id: personId }))}
    data-action="photo"
  >
    <PhotoIcon /><span>{t(lang, 'action.addPhoto')}</span>
  </a>
{/snippet}

{#snippet pageMore(personId: string)}
  {@render photoButton(personId)}
  {@render addButton(personId)}
  <a
    class="d-btn d-btn-wide"
    href={relationsHref(personId)}
    onclick={inApp(() => go({ name: 'relations', id: personId }))}
    data-action="relations"
  >
    <LinkIcon /><span>{t(lang, 'action.relations')}</span>
  </a>
{/snippet}

{#snippet actionsFor(personId: string)}
  {#snippet more()}{@render photoButton(personId)}{@render addButton(personId)}{/snippet}
  <PersonActions
    {lang}
    readOnly={app.readOnly}
    editHref={editHref(personId)}
    onedit={() => go({ name: 'edit', id: personId })}
    {more}
  />
{/snippet}

{#snippet pageActionsFor(personId: string)}
  {#snippet more()}{@render pageMore(personId)}{/snippet}
  <PersonActions
    {lang}
    readOnly={app.readOnly}
    editHref={editHref(personId)}
    onedit={() => go({ name: 'edit', id: personId })}
    {more}
  />
{/snippet}

{#snippet addForm(personId: string, relation: Relation | null)}
  {#key `${personId}/${relation}`}
    <AddScreen
      bind:this={adder}
      {api}
      {app}
      {changes}
      {drafts}
      index={index!}
      {personId}
      {relation}
      {lang}
      {phone}
      {photoHref}
      addHref={(next) => addHref(personId, next)}
      onchoose={(next) => chooseRelation(personId, next)}
      onleave={(why, added) => leaveAdd(personId, why, added)}
    />
  {/key}
{/snippet}

{#snippet relationsPage(personId: string)}
  <RelationsScreen {api} {app} {changes} index={index!} {personId} {lang} />
{/snippet}

{#snippet photoAddPage(personId: string)}
  <PhotoAddScreen
    {uploader}
    {app}
    {changes}
    index={index!}
    {personId}
    {lang}
    {phone}
    personHref={personHref(personId)}
    thumbHref={portraitHref}
    onopen={() => toPerson(personId)}
    onleave={() => leavePhotoAdd(personId)}
    onsignedout={() => photoSignedOut(personId)}
    lost={lostPhoto === personId}
    addHref={photoAddHref}
    onopenadd={(other) => go({ name: 'photoAdd', id: other })}
  />
{/snippet}

{#snippet photoViewPage(personId: string, photo: string)}
  <PhotoViewScreen
    {api}
    {app}
    {changes}
    index={index!}
    {personId}
    photoId={photo}
    {lang}
    {phone}
    {canEdit}
    {mediaHref}
    viewHref={(other) => photoViewHref(personId, other)}
    personHref={personHref(personId)}
    onphoto={(other) => router.replace({ name: 'photoView', id: personId, photo: other })}
    onclose={() => toPerson(personId)}
    onsignedout={() => app.endSession()}
  />
{/snippet}

{#snippet undoFor(change: LastChange, personId: string)}
  {#if canEdit && !app.readOnly}
    <UndoButton {changes} {lang} {change} person={personId} names={nameOf} confirm={askUndo} />
  {/if}
{/snippet}

{#snippet editForm(personId: string)}
  {#key personId}
    <EditScreen
      bind:this={editor}
      {api}
      {app}
      {changes}
      {drafts}
      index={index!}
      {personId}
      {lang}
      {phone}
      onleave={(why) => leaveForm(personId, why)}
    />
  {/key}
{/snippet}

<ConfirmUndo {lang} bind:this={confirmUndo} />

{#if addSheet && route.name === 'add'}
  <Sheet
    {lang}
    label={t(lang, 'add.title')}
    closeHref={personHref(route.id)}
    onclose={(event) => {
      if (!plainClick(event)) return;
      event.preventDefault();
      adder?.requestLeave();
    }}
    onescape={() => adder?.requestLeave()}
    fill={true}
  >
    <main class="sheet-main form-main" bind:this={main}>
      {@render notes()}
      {@render addForm(route.id, route.relation)}
    </main>
  </Sheet>
{:else if relationsSheet && route.name === 'relations'}
  <Sheet
    {lang}
    label={t(lang, 'rel.title')}
    closeHref={personHref(route.id)}
    onclose={inApp(() => closeRelations(route.id))}
    onescape={() => closeRelations(route.id)}
    fill={true}
  >
    <main class="sheet-main scroll-main" bind:this={main}>
      {@render notes()}
      {@render relationsPage(route.id)}
    </main>
  </Sheet>
{:else if editSheet && route.name === 'edit'}
  <Sheet
    {lang}
    label={t(lang, 'edit.title')}
    closeHref={personHref(route.id)}
    onclose={(event) => {
      if (!plainClick(event)) return;
      event.preventDefault();
      editor?.requestLeave();
    }}
    onescape={() => editor?.requestLeave()}
    fill={true}
  >
    <main class="sheet-main form-main" bind:this={main}>
      {@render notes()}
      {@render editForm(route.id)}
    </main>
  </Sheet>
{:else if photoSheet && (route.name === 'photoAdd' || route.name === 'photoView')}
  <Sheet
    {lang}
    label={t(lang, route.name === 'photoAdd' ? 'photo.add.title' : 'person.photos')}
    closeHref={personHref(route.id)}
    onclose={inApp(() => toPerson(route.id))}
    onescape={() => toPerson(route.id)}
  >
    <main class="sheet-main" bind:this={main}>
      {@render notes()}
      {#if route.name === 'photoAdd'}
        {@render photoAddPage(route.id)}
      {:else}
        {@render photoViewPage(route.id, route.photo)}
      {/if}
    </main>
  </Sheet>
{:else if sheet && route.name === 'person'}
  <Sheet
    {lang}
    label={sheetName}
    closeHref={treeHref(route.id)}
    onclose={inApp(() => closeSheet(route.id))}
    onescape={() => closeSheet(route.id)}
  >
    <main class="sheet-main" bind:this={main}>
      {@render notes()}
      <PersonScreen
        {api}
        index={index!}
        personId={route.id}
        at={pageAt}
        ondetails={pageDetails}
        {lang}
        {phone}
        {personHref}
        {treeHref}
        {photoHref}
        {portraitHref}
        onperson={(id) => go({ name: 'person', id })}
        ontree={centre}
        onsignedout={() => app.endSession()}
        onmissing={() => void store.refresh()}
        actions={canEdit ? pageActionsFor : undefined}
        undo={undoFor}
        addHref={canEdit && !app.readOnly ? addHref : undefined}
        onadd={canEdit && !app.readOnly
          ? (id, parent) => go({ name: 'add', id, relation: parent })
          : undefined}
        viewHref={photoViewHref}
        onview={(id, photo) => go({ name: 'photoView', id, photo })}
        photoAddHref={canEdit && !app.readOnly ? photoAddHref : undefined}
        onphotoadd={canEdit && !app.readOnly ? (id) => go({ name: 'photoAdd', id }) : undefined}
      />
    </main>
  </Sheet>
{:else}
  <div class="shell" data-phone={phone} data-route={route.name}>
    <div class="top">
      <TopBar
        {lang}
        textSize={app.textSize}
        slim={phone}
        homeHref="/"
        searchHref="/search"
        canGoBack={router.canGoBack}
        onhome={inApp(() => go({ name: 'home' }))}
        onsearch={inApp(() => go({ name: 'search' }))}
        onback={back}
        onlang={(next: Lang) => void app.chooseLang(next)}
        onsize={chooseSize}
      />
    </div>
    <main class="main" bind:this={main} data-kind={focusId !== null ? 'tree' : 'page'}>
      {@render notes()}
      {#if route.name === 'admin'}
        <!-- Also before the tree is in, and while it is empty: an
             administrator loads the first tree from a file here. -->
        {#await loadAdmin()}
          <p class="loading" role="status">{t(lang, 'tree.loading')}</p>
        {:then AdminFrame}
          <AdminFrame
            {app}
            {router}
            index={index ?? EMPTY_INDEX}
            path={route.path}
            {phone}
            ontree={treeChanged}
            onchange={(change) => {
              app.noteTree(change.rev);
              store.apply(change);
            }}
            onrev={(rev) => store.noteRev(rev)}
            ontitle={(name) => (adminTitle = name)}
          />
        {:catch}
          <div class="page">
            <h1 tabindex="-1">{t(lang, 'admin.title')}</h1>
            <p class="lead">{t(lang, 'offline.lead')}</p>
            <div class="actions">
              <button type="button" class="btn btn-primary" onclick={() => location.reload()}>
                {t(lang, 'common.retry')}
              </button>
            </div>
          </div>
        {/await}
      {:else if store.status === 'failed' && !index}
        <div class="page">
          <h1 tabindex="-1">{t(lang, 'tree.failed.title')}</h1>
          <p class="lead">
            {t(lang, store.failure === 'unavailable' ? 'tree.restarting' : 'offline.lead')}
          </p>
          <div class="actions">
            <button type="button" class="btn btn-primary" onclick={() => store.refresh()}>
              {t(lang, 'common.retry')}
            </button>
          </div>
        </div>
      {:else if !index}
        <p class="loading" role="status">{t(lang, 'tree.loading')}</p>
      {:else if focusId !== null}
        {#if known(focusId)}
          <TreeScreen
            {index}
            focusId={focusId!}
            {lang}
            large={app.textSize === 'large'}
            {phone}
            {treeHref}
            {personHref}
            {photoHref}
            onselect={centre}
            onopen={openPage}
            {api}
            actions={canEdit ? actionsFor : undefined}
            undo={undoFor}
            onsignedout={() => app.endSession()}
            onadd={canEdit && !app.readOnly ? addParent : undefined}
            addHref={canEdit && !app.readOnly ? addHref : undefined}
            memory={panelMemory}
            onmemory={(change) => (panelMemory = change(panelMemory))}
            onrev={(rev) => store.noteRev(rev)}
          />
        {:else}
          <MissingScreen {lang} person={true} homeHref="/" onhome={() => go({ name: 'home' })} />
        {/if}
      {:else if route.name === 'person'}
        {#if known(route.id)}
          <PersonScreen
            {api}
            {index}
            personId={route.id}
            at={pageAt}
            ondetails={pageDetails}
            {lang}
            {phone}
            {personHref}
            {treeHref}
            {photoHref}
            {portraitHref}
            onperson={(id) => go({ name: 'person', id })}
            ontree={centre}
            onsignedout={() => app.endSession()}
            onmissing={() => void store.refresh()}
            actions={canEdit ? pageActionsFor : undefined}
            undo={undoFor}
            addHref={canEdit && !app.readOnly ? addHref : undefined}
            onadd={canEdit && !app.readOnly
              ? (id, parent) => go({ name: 'add', id, relation: parent })
              : undefined}
            viewHref={photoViewHref}
            onview={(id, photo) => go({ name: 'photoView', id, photo })}
            photoAddHref={canEdit && !app.readOnly ? photoAddHref : undefined}
            onphotoadd={canEdit && !app.readOnly ? (id) => go({ name: 'photoAdd', id }) : undefined}
          />
        {:else}
          <MissingScreen {lang} person={true} homeHref="/" onhome={() => go({ name: 'home' })} />
        {/if}
      {:else if route.name === 'edit'}
        {#if !formHere(route.id)}
          <MissingScreen {lang} person={true} homeHref="/" onhome={() => go({ name: 'home' })} />
        {:else if !canEdit}
          <div class="page">
            <h1 tabindex="-1">{t(lang, 'edit.title')}</h1>
            <p class="lead" data-refused="viewer">{t(lang, 'edit.viewer')}</p>
            <div class="actions">
              <a
                class="btn"
                href={personHref(route.id)}
                onclick={inApp(() => go({ name: 'person', id: route.id }))}
              >
                {t(lang, 'panel.open')}
              </a>
            </div>
          </div>
        {:else}
          <div class="form-card">{@render editForm(route.id)}</div>
        {/if}
      {:else if route.name === 'add' || route.name === 'relations'}
        {#if !(route.name === 'add' ? formHere(route.id) : known(route.id))}
          <MissingScreen {lang} person={true} homeHref="/" onhome={() => go({ name: 'home' })} />
        {:else if !canEdit}
          <div class="page">
            <h1 tabindex="-1">{t(lang, route.name === 'add' ? 'add.title' : 'rel.title')}</h1>
            <p class="lead" data-refused="viewer">{t(lang, 'edit.viewer')}</p>
            <div class="actions">
              <a
                class="btn"
                href={personHref(route.id)}
                onclick={inApp(() => go({ name: 'person', id: route.id }))}
              >
                {t(lang, 'panel.open')}
              </a>
            </div>
          </div>
        {:else if route.name === 'add'}
          <div class="form-card">{@render addForm(route.id, route.relation)}</div>
        {:else}
          <div class="page-card">{@render relationsPage(route.id)}</div>
        {/if}
      {:else if route.name === 'photoAdd' || route.name === 'photoView'}
        {#if !known(route.id)}
          <MissingScreen {lang} person={true} homeHref="/" onhome={() => go({ name: 'home' })} />
        {:else if route.name === 'photoAdd' && !canEdit}
          <div class="page">
            <h1 tabindex="-1">{t(lang, 'photo.add.title')}</h1>
            <p class="lead" data-refused="viewer">{t(lang, 'edit.viewer')}</p>
            <div class="actions">
              <a
                class="btn"
                href={personHref(route.id)}
                onclick={inApp(() => go({ name: 'person', id: route.id }))}
              >
                {t(lang, 'panel.open')}
              </a>
            </div>
          </div>
        {:else if route.name === 'photoAdd'}
          <div class="page-card">{@render photoAddPage(route.id)}</div>
        {:else}
          <div class="page-card">{@render photoViewPage(route.id, route.photo)}</div>
        {/if}
      {:else if route.name === 'search'}
        <SearchScreen
          {index}
          {lang}
          {phone}
          {treeHref}
          {photoHref}
          aboutHref="/about"
          onselect={centre}
          onabout={() => go({ name: 'about' })}
          memory={router}
        />
      {:else if route.name === 'about'}
        <AboutScreen
          {app}
          {api}
          {index}
          adminHref="/admin"
          onadmin={() => go({ name: 'admin', path: '' })}
        />
      {:else}
        <MissingScreen {lang} person={false} homeHref="/" onhome={() => go({ name: 'home' })} />
      {/if}
    </main>
    {#if phone}
      <div class="bottom">
        <BottomBar
          {lang}
          homeHref="/"
          searchHref="/search"
          canGoBack={router.canGoBack}
          onhome={inApp(() => go({ name: 'home' }))}
          onsearch={inApp(() => go({ name: 'search' }))}
          onback={back}
        />
      </div>
    {/if}
  </div>
{/if}

<style>
  /* The tree fills the window between the bars; other screens scroll as a
     page, and the bars stay where they are. */
  .shell {
    display: grid;
    grid-template:
      'top' auto
      'main' minmax(0, 1fr)
      / minmax(0, 1fr);
    height: 100vh;
    height: 100dvh;
  }

  .shell[data-phone='true'] {
    grid-template:
      'top' auto
      'main' minmax(0, 1fr)
      'bottom' auto
      / minmax(0, 1fr);
  }

  .top {
    grid-area: top;
  }

  .main {
    display: flex;
    flex-direction: column;
    grid-area: main;
    min-width: 0;
    min-height: 0;
    overflow-y: auto;
  }

  .main[data-kind='tree'] {
    overflow: hidden;
  }

  .main[data-kind='tree'] > :global(:last-child) {
    flex: 1;
    min-height: 0;
  }

  .bottom {
    grid-area: bottom;
  }

  /* A short window (a phone held sideways, a PC zoomed to 200 % or more):
     fixed bars would leave the tree a strip. The page scrolls as a whole
     instead, bars and all, and the tree keeps a height it can be used at:
     the window less about the top strip, never under 24rem. */
  @media (max-height: 500px) {
    .shell {
      height: auto;
      min-height: 100vh;
      min-height: 100dvh;
    }

    .main,
    .main[data-kind='tree'] {
      overflow: visible;
    }

    .main[data-kind='tree'] {
      height: max(24rem, 100vh - 4.5rem);
      height: max(24rem, 100dvh - 4.5rem);
    }
  }

  .note,
  .error {
    margin: var(--space-2) var(--space-3);
  }

  .note p {
    margin-bottom: var(--space-2);
  }

  .needs-admin {
    display: grid;
    justify-items: start;
    gap: var(--space-2);
    padding: var(--space-3) var(--space-4);
    border: var(--border-width) solid var(--color-danger);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
  }

  .needs-admin p {
    margin: 0;
    font-weight: var(--font-weight-strong);
  }

  .page {
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card) var(--space-4);
  }

  .page h1 {
    font-size: var(--text-title);
  }

  /* The form is a card of sheet paper under the bar, down to the bottom of the window: its fields scroll inside, above Mentés. */
  .form-card {
    display: flex;
    flex: 1 1 auto;
    flex-direction: column;
    min-height: 0;
    width: calc(100% - 2 * var(--space-4));
    max-width: var(--page-width);
    margin: var(--space-5) auto 0;
    border: var(--border-width-rule) solid var(--color-border);
    border-bottom: 0;
    border-radius: var(--radius-panel) var(--radius-panel) 0 0;
    background: var(--color-surface);
    box-shadow: var(--shadow-panel);
  }

  /* "Kapcsolatok módosítása": a card of sheet paper under the bar, as the person page. */
  .page-card {
    width: calc(100% - 2 * var(--space-4));
    max-width: var(--page-width);
    margin: var(--space-5) auto;
    border: var(--border-width-rule) solid var(--color-border);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
    box-shadow: var(--shadow-panel);
  }

  /* "Kapcsolatok módosítása" on a phone: the rows scroll under "Bezárás", never beneath it. */
  .scroll-main {
    min-height: 0;
    overflow-y: auto;
  }

  .form-main {
    display: flex;
    flex-direction: column;
    min-height: 0;
  }

  .loading {
    margin: var(--space-6) auto;
    color: var(--color-text-soft);
    animation: appear 0s 0.7s both;
  }

  @keyframes appear {
    from {
      visibility: hidden;
    }

    to {
      visibility: visible;
    }
  }
</style>
