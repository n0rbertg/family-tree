<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { t } from '../lib/i18n';

  // What anybody sees who is not signed in and has opened no invite link.
  // It names nobody and says nothing about what the site holds.
  let { app }: { app: AppState } = $props();
</script>

<h1 tabindex="-1">{t(app.lang, 'welcome.title')}</h1>
{#if app.initialised === false}
  <p class="lead">{t(app.lang, 'welcome.notReady')}</p>
{:else}
  <p class="lead">{t(app.lang, 'welcome.lead')}</p>
  <p>{t(app.lang, 'welcome.how')}</p>
{/if}
