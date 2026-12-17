<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { t } from '../lib/i18n';

  // The server could not be asked who this device is. Trying again happens
  // in place: an invite link that was opened is still in memory.
  let { app }: { app: AppState } = $props();
</script>

<h1 tabindex="-1">{t(app.lang, 'offline.title')}</h1>
<!-- A 502/503 is the site restarting, not the visitor's connection. -->
<p class="lead">
  {t(app.lang, app.bootFailure === 'unavailable' ? 'tree.restarting' : 'offline.lead')}
</p>
<div class="actions">
  <button type="button" class="btn btn-primary" onclick={() => app.boot()}>
    {t(app.lang, 'common.retry')}
  </button>
</div>
