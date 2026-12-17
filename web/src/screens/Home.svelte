<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { format, t } from '../lib/i18n';
  import { failureText, type Failure } from '../lib/messages';

  // Signed in, with no tree to show (an empty tree, or the tree's own screen
  // not taken over): the page greets, says what state the tree is in and
  // lets the device sign out.
  let { app, onimport }: { app: AppState; onimport?: () => void } = $props();

  let leaving = $state(false);
  let fail = $state<Failure | null>(null);

  const me = $derived(app.me);

  async function signOut() {
    fail = await app.signOut();
    leaving = false;
  }

  async function useInvite() {
    fail = await app.useOtherInvite();
  }
</script>

{#if me}
  <h1 tabindex="-1">{format(app.lang, 'home.title', { name: me.account.name })}</h1>

  {#if me.tree.state === 'empty'}
    <p class="lead">{t(app.lang, 'home.empty')}</p>
    {#if me.account.role === 'admin' && me.stepUp.hasPassword}
      <div class="actions">
        <button type="button" class="btn btn-primary" onclick={() => app.openStart()}>
          {t(app.lang, 'home.start')}
        </button>
        {#if onimport}
          <button type="button" class="btn" onclick={onimport} data-action="import">
            {t(app.lang, 'start.importButton')}
          </button>
        {/if}
      </div>
    {/if}
  {:else}
    <p class="lead">{t(app.lang, 'placeholder.lead')} {t(app.lang, 'placeholder.thanks')}</p>
  {/if}

  {#if app.needsFreshLink}
    <p class="note">{t(app.lang, 'error.freshLink')}</p>
  {/if}

  {#if app.otherInvite}
    <div class="note">
      <p>{t(app.lang, app.needsFreshLink ? 'home.other.freshLink' : 'home.other.lead')}</p>
      <button type="button" class="btn" disabled={app.busy} onclick={useInvite}>
        {t(app.lang, 'home.other.button')}
      </button>
    </div>
  {:else if app.sameAccount}
    <p class="note" role="status">{t(app.lang, 'home.other.same')}</p>
  {/if}

  {#if fail}
    <p class="error" role="alert">{failureText(app.lang, fail)}</p>
  {/if}

  <div class="section">
    {#if leaving}
      <p role="alert">{t(app.lang, 'home.signOut.warning')}</p>
      <div class="actions">
        <button type="button" class="btn" disabled={app.busy} onclick={signOut}>
          {t(app.lang, 'home.signOut.confirm')}
        </button>
        <button type="button" class="btn btn-primary" onclick={() => (leaving = false)}>
          {t(app.lang, 'common.cancel')}
        </button>
      </div>
    {:else}
      <button type="button" class="btn" onclick={() => (leaving = true)}>
        {t(app.lang, 'home.signOut')}
      </button>
    {/if}
  </div>
{/if}
