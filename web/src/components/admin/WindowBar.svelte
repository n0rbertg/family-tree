<script lang="ts">
  // The state of the admin window, always in view at the top of the admin
  // area: "Az admin jelszó megadva, még 24 percig érvényes" with "Zárolás",
  // or that the admin password is needed, with "Jelszó megadása".
  import { t, type Lang } from '../../lib/i18n';
  import type { AdminState } from '../../lib/admin/admin.svelte';
  import { windowText, adminFailureText } from '../../lib/admin/words';
  import type { Failure } from '../../lib/messages';

  interface Props {
    lang: Lang;
    admin: AdminState;
    /** An administrator without an admin password who cannot set it here (needs a new invite). */
    needsFreshLink: boolean;
  }

  let { lang, admin, needsFreshLink }: Props = $props();

  let fail = $state<Failure | null>(null);
  let locked = $state(false);

  async function lock(): Promise<void> {
    fail = await admin.lock();
    locked = fail === null;
  }

  function enter(): void {
    locked = false;
    admin.ask().catch(() => {
      // Given up: the bar stays as it is.
    });
  }

  const open = $derived(admin.open);
  $effect(() => {
    if (open) locked = false;
  });
</script>

<section
  class="window"
  aria-label={t(lang, 'admin.prompt.title')}
  data-window={open ? 'open' : 'closed'}
>
  {#if needsFreshLink}
    <p>{t(lang, 'error.freshLink')}</p>
  {:else}
    <p class="state" role="status">
      {locked ? t(lang, 'admin.window.locked') : windowText(open, admin.remaining, lang)}
    </p>
    {#if open}
      <div class="row">
        <button type="button" class="d-btn" onclick={() => void lock()} data-action="lock">
          {t(lang, 'admin.window.lock')}
        </button>
        <p class="adm-soft">{t(lang, 'admin.window.lockHint')}</p>
      </div>
    {:else if !admin.asking}
      <div class="row">
        <button type="button" class="d-btn" onclick={enter} data-action="enter-password">
          {t(lang, 'admin.window.enter')}
        </button>
      </div>
    {/if}
  {/if}
  {#if fail}
    <p class="adm-error" role="alert">{adminFailureText(lang, fail)}</p>
  {/if}
</section>

<style>
  .window {
    display: grid;
    gap: var(--space-2);
    padding: var(--space-3) var(--space-4);
    border: var(--border-width-rule) solid var(--color-border-strong);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .window[data-window='closed'] {
    background: var(--color-surface);
  }

  .window p {
    margin: 0;
  }

  .state {
    font-weight: var(--font-weight-strong);
  }

  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-4);
  }

  .row p {
    flex: 1 1 14rem;
  }
</style>
