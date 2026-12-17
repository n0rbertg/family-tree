<script lang="ts">
  // About: the version of the site, how many people, families and photos
  // the tree holds, the licences of the software in the page
  // (THIRD-PARTY-NOTICES.txt, written by the build), who is signed in here,
  // and signing out.
  //
  // Reached from the top of Keresés ("A családfáról"), so that the bar keeps
  // its three buttons. The version and the photos come from GET /api/about;
  // the people and the families are counted in the page's own copy of the
  // tree, so they are there at once, also without a connection.
  //
  // Signing out takes two presses on purpose: "Kilépés" shows what it means
  // and asks again. The question's "Mégse" stands where "Kilépés" was, so
  // a double press cannot sign anybody out by accident.
  import { tick } from 'svelte';
  import { errorCode, type About, type Api } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import { format, t } from '../lib/i18n';
  import { failureText, type Failure } from '../lib/messages';
  import { inApp } from '../lib/links';
  import type { TreeIndex } from '../lib/tree/model';

  interface Props {
    app: AppState;
    api: Pick<Api, 'about'>;
    index: TreeIndex;
    /** The admin area (lib/admin): offered to administrators only. */
    adminHref?: string;
    onadmin?: () => void;
  }

  let { app, api, index, adminHref, onadmin }: Props = $props();

  let about = $state.raw<About | null>(null);
  let failed = $state(false);
  let attempt = $state(0);
  let leaving = $state(false);
  let fail = $state<Failure | null>(null);

  $effect(() => {
    void attempt;
    let current = true;
    failed = false;
    api.about().then(
      (answer) => {
        if (current) about = answer;
      },
      (error: unknown) => {
        if (!current) return;
        if (errorCode(error) === 'not-signed-in') app.endSession();
        else failed = true;
      },
    );
    return () => {
      current = false;
    };
  });

  const lang = $derived(app.lang);
  const people = $derived(about?.people ?? index.persons.size);

  let question: HTMLElement | undefined = $state();
  let leaveButton: HTMLButtonElement | undefined = $state();

  async function ask(): Promise<void> {
    fail = null;
    leaving = true;
    await tick();
    question?.focus();
  }

  async function stay(): Promise<void> {
    leaving = false;
    await tick();
    leaveButton?.focus();
  }

  async function signOut(): Promise<void> {
    fail = await app.signOut();
    leaving = false;
  }
</script>

<div class="page">
  <h1 tabindex="-1">{t(lang, 'about.title')}</h1>

  <ul class="facts">
    <li>{format(lang, 'about.people', { n: people })}</li>
    <li>{format(lang, 'about.families', { n: index.families.size })}</li>
    {#if about}
      <li>{format(lang, 'about.photos', { n: about.photos })}</li>
      <li>{format(lang, 'about.version', { version: about.version })}</li>
    {/if}
  </ul>

  {#if failed}
    <div class="problem" role="status">
      <p>{t(lang, 'about.failed')}</p>
      <button type="button" class="button" onclick={() => (attempt += 1)}>
        {t(lang, 'common.retry')}
      </button>
    </div>
  {/if}

  <p class="notices">
    <a class="link" href="/THIRD-PARTY-NOTICES.txt">{t(lang, 'about.notices')}</a>
  </p>

  {#if app.me?.account.role === 'admin' && adminHref !== undefined && onadmin}
    <section class="admin" aria-labelledby="about-admin" data-part="admin">
      <h2 id="about-admin">{t(lang, 'admin.title')}</h2>
      <p>{t(lang, 'admin.about.lead')}</p>
      <div class="buttons">
        <a class="button" href={adminHref} onclick={inApp(onadmin)} data-action="admin">
          {t(lang, 'admin.about.open')}
        </a>
      </div>
    </section>
  {/if}

  {#if app.me}
    <section class="leave" aria-labelledby="about-leave">
      <h2 id="about-leave">{t(lang, 'about.leave')}</h2>
      <p>{format(lang, 'about.signedInAs', { name: app.me.account.name })}</p>
      {#if fail}
        <p class="error" role="alert">{failureText(lang, fail)}</p>
      {/if}
      <!-- The words above the buttons change in place: the space is that of
           the longer text, so that nothing moves and "Mégse" comes exactly
           where "Kilépés" was. -->
      <div class="slot">
        <p class="reserve" aria-hidden="true">{t(lang, 'home.signOut.warning')}</p>
        <p class="lead-text" data-hidden={leaving} aria-hidden={leaving}>
          {t(lang, 'about.leave.lead')}
        </p>
        {#if leaving}
          <p class="question" role="alert" tabindex="-1" bind:this={question}>
            {t(lang, 'home.signOut.warning')}
          </p>
        {/if}
      </div>
      <div class="buttons">
        {#if leaving}
          <button type="button" class="button primary" onclick={() => void stay()}>
            {t(lang, 'common.cancel')}
          </button>
          <button type="button" class="button" disabled={app.busy} onclick={() => void signOut()}>
            {t(lang, 'home.signOut.confirm')}
          </button>
        {:else}
          <button type="button" class="button" bind:this={leaveButton} onclick={() => void ask()}>
            {t(lang, 'home.signOut')}
          </button>
        {/if}
      </div>
    </section>
  {/if}
</div>

<style>
  .page {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    align-content: start;
    gap: var(--space-4);
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card) var(--space-4) var(--space-6);
  }

  h1 {
    margin: 0;
    font-size: var(--text-title);
  }

  h2 {
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  p {
    margin: 0;
  }

  .facts {
    display: grid;
    gap: var(--space-1);
    margin: 0;
    padding-inline-start: 1.25em;
  }

  .problem {
    display: grid;
    justify-items: start;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    border: var(--border-width) solid var(--color-danger);
    border-radius: var(--radius-control);
    background: var(--color-surface);
  }

  .problem p {
    color: var(--color-danger);
    font-weight: var(--font-weight-strong);
  }

  .link {
    display: inline-flex;
    align-items: center;
    min-height: var(--target);
    color: var(--color-text);
    font-weight: var(--font-weight-strong);
  }

  .admin {
    display: grid;
    gap: var(--space-3);
    padding-top: var(--space-4);
    border-top: var(--border-width-rule) solid var(--color-border);
  }

  .button {
    text-decoration: none;
  }

  .leave {
    display: grid;
    gap: var(--space-3);
    margin-top: var(--space-4);
    padding-top: var(--space-4);
    border-top: var(--border-width-rule) solid var(--color-border);
  }

  .slot {
    display: grid;
  }

  .slot > p {
    grid-area: 1 / 1;
  }

  .reserve,
  .lead-text[data-hidden='true'] {
    visibility: hidden;
  }

  .question {
    font-weight: var(--font-weight-strong);
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  .error {
    margin: 0;
  }

  /* The site's buttons: white paper, an ink
     frame and ink words; the one main button of the screen green. */
  .button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: var(--target);
    min-height: var(--target);
    padding: var(--space-2) var(--space-4);
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font: inherit;
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    cursor: pointer;
  }

  .button.primary {
    border-color: var(--color-action);
    background: var(--color-action);
    color: var(--color-on-action);
  }

  .button:disabled {
    cursor: progress;
  }
</style>
