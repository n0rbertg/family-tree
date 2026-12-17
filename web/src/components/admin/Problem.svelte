<script lang="ts">
  // Something could not be read or done: the sentence for its code, and
  // "Próbálja újra" where pressing again can help. A prompt given up
  // ("Mégse" at the admin password) says that the page needs the password.
  import { t, type Lang } from '../../lib/i18n';
  import type { Failure } from '../../lib/messages';
  import { adminFailureText } from '../../lib/admin/words';

  interface Props {
    lang: Lang;
    /** What could not be read, or null for a refused action (the code says it all). */
    lead?: string | null;
    failure: Failure | null;
    /** The admin password was not given. */
    cancelled?: boolean;
    onretry?: () => void;
    /** The sentence for a code, when the page has its own (the tree's routes); the admin area's otherwise. */
    say?: (lang: Lang, failure: Failure) => string;
  }

  let {
    lang,
    lead = null,
    failure,
    cancelled = false,
    onretry,
    say = adminFailureText,
  }: Props = $props();
</script>

<div class="d-message" data-kind="error" role="alert">
  <p class="d-message-text">
    {#if cancelled}
      {t(lang, 'admin.error.stepUp')}
    {:else}
      {[lead, failure ? say(lang, failure) : ''].filter(Boolean).join(' ')}
    {/if}
  </p>
  {#if onretry}
    <button type="button" class="d-btn" onclick={onretry}>
      {t(lang, cancelled ? 'admin.window.enter' : 'common.retry')}
    </button>
  {/if}
</div>
