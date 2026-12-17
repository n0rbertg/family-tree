<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type { Api } from './lib/api';
  import type { AppState } from './lib/app.svelte';
  import type { Changes } from './lib/change.svelte';
  import type { Drafts } from './lib/drafts';
  import { keepFocusClear } from './lib/focus-clear';
  import { LANGS, t } from './lib/i18n';
  import type { Router } from './lib/router.svelte';
  import type { TreeStore } from './lib/tree/store.svelte';
  import Home from './screens/Home.svelte';
  import Join from './screens/Join.svelte';
  import Offline from './screens/Offline.svelte';
  import Password from './screens/Password.svelte';
  import Problem from './screens/Problem.svelte';
  import Shell from './screens/Shell.svelte';
  import Start from './screens/Start.svelte';
  import Welcome from './screens/Welcome.svelte';

  // Two frames. Signed in, with a tree: the shell (screens/Shell.svelte) with
  // the always-visible bar and the screen the address names. Everything
  // before that (signing in, the first administrator's steps, an empty
  // tree): the site's name, the language switch and one card with the
  // current screen (lib/app.svelte.ts says which).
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
    changes: Changes;
    drafts: Drafts;
  }

  let { app, router, store, api, changes, drafts }: Props = $props();

  let card: HTMLElement | undefined = $state();
  let shown = 'loading';

  onMount(() => {
    router.start();
    const stopFocus = keepFocusClear();
    void app.boot();
    return () => {
      router.stop();
      store.stop();
      stopFocus();
    };
  });

  // Language and text size belong to the whole document: the account's once
  // somebody is signed in. Set before anything is drawn: the tree reads its
  // numbers from the tokens of the text size.
  $effect.pre(() => {
    document.documentElement.lang = app.lang;
  });
  $effect.pre(() => {
    document.documentElement.dataset.textSize = app.textSize;
  });
  // The signed-in screens name themselves in the title (Shell.svelte); the
  // others are the site.
  $effect(() => {
    if (!withTree) document.title = t(app.lang, 'site.name');
  });

  const signedIn = $derived(app.screen === 'home' && app.me !== null);
  /**
   * An administrator in the admin area: the shell, also while the tree is
   * empty (the first tree can be loaded from a file there).
   */
  const adminArea = $derived(
    router.route.name === 'admin' &&
      app.me !== null &&
      app.me.account.role === 'admin' &&
      app.me.stepUp.hasPassword &&
      (app.screen === 'home' || app.screen === 'start'),
  );
  /** Signed in, and the tree is (or may be) more than empty: the shell. */
  const withTree = $derived(
    adminArea ||
      (signedIn &&
        app.me?.tree.state !== 'empty' &&
        !(store.index !== null && store.index.persons.size === 0)),
  );
  /** "Családfa betöltése fájlból": the import page of the admin area. */
  const openImport = (): void => router.go({ name: 'admin', path: 'import' });

  // The tree is fetched once somebody is signed in, and forgotten when they
  // are not any more.
  $effect(() => {
    if (signedIn && app.me?.tree.state !== 'empty') store.start();
    else if (app.me === null) store.reset();
  });

  // The "Mentve · Visszavonás" bar and the changes the page holds open
  // belong to whoever saved: they go when the session ends and when another
  // account signs in. (A change kept in this browser waits for the same
  // account's next sign-in: lib/change.svelte.ts, `resume`.)
  let account: string | null = null;
  $effect(() => {
    const now = app.me?.account.id ?? null;
    if (now === null || (account !== null && now !== account)) changes.reset();
    if (now !== null) account = now;
  });

  // An answer about the account says which revision the tree is at.
  $effect(() => {
    const rev = app.me?.tree.rev;
    if (rev !== undefined) store.noteRev(rev);
  });

  // A new screen starts at its heading, for the eye and for a screen reader.
  $effect(() => {
    const screen = app.screen;
    const before = shown;
    shown = screen;
    if (before === 'loading' || before === screen) return;
    void tick().then(() => {
      card?.querySelector('h1')?.focus();
      window.scrollTo(0, 0);
    });
  });
</script>

{#snippet broken()}
  <!-- A screen broke while it was drawn or updated (a fault of the page,
       not of the visitor): one plain card instead of half a screen. -->
  <div class="page">
    <main class="card" bind:this={card}>
      <h1 tabindex="-1">{t(app.lang, 'site.name')}</h1>
      <p class="error" role="alert">{t(app.lang, 'common.broken')}</p>
      <div class="actions">
        <a class="btn btn-primary" href={window.location.pathname}>
          {t(app.lang, 'common.reload')}
        </a>
      </div>
    </main>
  </div>
{/snippet}

<svelte:boundary failed={broken} onerror={(error) => console.error(error)}>
  {#if withTree}
    <Shell {app} {router} {store} {api} {changes} {drafts} />
  {:else}
    <div class="page">
      <header class="bar">
        <p class="site">
          <svg class="mark" viewBox="0 0 64 64" aria-hidden="true" focusable="false">
            <path class="trunk" d="M32 56V30" />
            <path class="branch" d="M32 41c-6-1-10-5-11-10M32 37c6-1 10-5 11-10" />
            <circle class="crown" cx="32" cy="20" r="12" />
            <circle class="crown crown-side" cx="18" cy="27" r="9" />
            <circle class="crown crown-side" cx="46" cy="27" r="9" />
          </svg>
          <span>{t(app.lang, 'site.name')}</span>
        </p>
        <div class="langs" role="group" aria-label={t(app.lang, 'lang.label')}>
          {#each LANGS as lang (lang)}
            <button
              type="button"
              class="lang"
              {lang}
              aria-pressed={app.lang === lang}
              onclick={() => app.chooseLang(lang)}
            >
              {t(lang, lang === 'hu' ? 'lang.hu' : 'lang.en')}
            </button>
          {/each}
        </div>
      </header>

      <main class="card" bind:this={card} data-screen={app.screen} aria-busy={app.busy}>
        {#if app.screen === 'loading'}
          <p class="loading" role="status">{t(app.lang, 'common.loading')}</p>
        {:else if app.screen === 'offline'}
          <Offline {app} />
        {:else if app.screen === 'welcome'}
          <Welcome {app} />
        {:else if app.screen === 'join'}
          <Join {app} />
        {:else if app.screen === 'problem'}
          <Problem {app} />
        {:else if app.screen === 'password'}
          <Password {app} />
        {:else if app.screen === 'start'}
          <Start {app} onimport={openImport} />
        {:else}
          <Home {app} onimport={openImport} />
        {/if}
      </main>
    </div>
  {/if}
</svelte:boundary>

<style>
  .page {
    min-height: 100vh;
    min-height: 100dvh;
    display: grid;
    grid-template-rows: auto 1fr;
    justify-items: center;
    gap: var(--space);
    padding: var(--space);
  }

  .bar {
    width: min(100%, 44rem);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem 1rem;
  }

  .site {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin: 0;
    font-family: var(--font-serif);
    font-size: 1.5rem;
    font-weight: 600;
  }

  .mark {
    width: 3rem;
    height: 3rem;
    flex: none;
  }

  .trunk,
  .branch {
    fill: none;
    stroke: var(--bark);
    stroke-linecap: round;
  }

  .trunk {
    stroke-width: 5;
  }

  .branch {
    stroke-width: 4;
  }

  .crown {
    fill: var(--leaf);
  }

  .crown-side {
    opacity: 0.85;
  }

  .langs {
    display: flex;
    gap: 0.5rem;
  }

  .lang {
    min-width: var(--target);
    min-height: var(--target);
    padding: 0.25rem 1rem;
    border: 2px solid transparent;
    border-radius: var(--radius);
    background: transparent;
    color: var(--ink);
    font: inherit;
    cursor: pointer;
  }

  .lang[aria-pressed='true'] {
    border-color: var(--action);
    background: var(--card);
    font-weight: 600;
  }

  .card {
    align-self: start;
    width: min(100%, 34rem);
    padding: 2rem var(--card-pad) 2.25rem;
    background: var(--card);
    border: 1px solid var(--rule);
    border-radius: 1.25rem;
    box-shadow: 0 0.5rem 2rem rgb(60 40 20 / 12%);
  }

  /* Shown only when the server takes its time to answer. */
  .loading {
    margin: 2rem 0;
    text-align: center;
    color: var(--ink-soft);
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
