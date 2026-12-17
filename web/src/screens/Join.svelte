<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { t } from '../lib/i18n';
  import { failureText } from '../lib/messages';

  // An invite link was opened. One big button in both languages, and only
  // its press redeems the invite: a link preview, a virus scanner or a
  // messaging app that merely loads this page uses nothing up.
  let { app }: { app: AppState } = $props();
</script>

<h1 tabindex="-1">{t(app.lang, 'join.title')}</h1>
<p class="lead">{t(app.lang, 'join.lead')}</p>

<button
  type="button"
  class="btn btn-primary btn-big"
  disabled={app.busy}
  onclick={() => app.join()}
>
  <span lang="hu">{t('hu', 'join.button')}</span>
  <span>/</span>
  <span lang="en">{t('en', 'join.button')}</span>
</button>

{#if app.busy}
  <p class="quiet status" role="status">{t(app.lang, 'join.busy')}</p>
{:else if app.joinFailure}
  <p class="error" role="alert">{failureText(app.lang, app.joinFailure)}</p>
{:else}
  <p class="quiet status">{t(app.lang, 'join.stay')}</p>
{/if}

<style>
  .status {
    margin: 1rem 0 0;
    text-align: center;
  }
</style>
