<script lang="ts">
  // The admin password, asked for when an admin action meets a closed admin
  // window (403 step-up-required). The action waits and is sent again once
  // the window is open; "Mégse" gives it up. A wrong password says how long
  // to wait, in words, and "Tovább" counts the wait down and sends nothing
  // until it is over (lib/admin/admin.svelte.ts keeps it).
  import FieldFail from './FieldFail.svelte';
  import { onMount } from 'svelte';
  import { format, t, type Lang } from '../../lib/i18n';
  import type { Failure } from '../../lib/messages';
  import type { AdminState } from '../../lib/admin/admin.svelte';
  import { adminFailureText, waitWords } from '../../lib/admin/words';

  interface Props {
    lang: Lang;
    admin: AdminState;
  }

  let { lang, admin }: Props = $props();

  let password = $state('');
  let show = $state(false);
  let fail = $state<Failure | null>(null);
  let empty = $state(false);
  let input: HTMLInputElement | undefined = $state();

  // The clock of the wait, moved on while there is one.
  let now = $state(Date.now());
  const left = $derived(Math.max(0, Math.ceil((admin.retryAt - now) / 1000)));
  $effect(() => {
    const until = admin.retryAt;
    if (until <= Date.now()) return;
    const timer = window.setInterval(() => {
      now = Date.now();
      if (now >= until) window.clearInterval(timer);
    }, 250);
    return () => window.clearInterval(timer);
  });
  /** A wait came and is over: the words say it may be tried now. */
  const waited = $derived(fail !== null && admin.retryAt > 0 && left === 0);

  // Straight into the field: the prompt asks for one thing only, and its
  // heading is the field's description (aria-describedby below). After the
  // screen's own focus (Shell moves it to the page's heading on arrival).
  onMount(() => {
    const timer = window.setTimeout(() => input?.focus(), 0);
    return () => window.clearTimeout(timer);
  });

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    empty = password === '';
    if (empty || left > 0) return;
    fail = await admin.enter(password);
    now = Date.now();
    if (fail === null) password = '';
  }
</script>

<form class="adm-form" onsubmit={submit} novalidate data-prompt>
  <h1 tabindex="-1" id="admin-prompt-title">{t(lang, 'admin.prompt.title')}</h1>
  <p class="adm-lead" id="admin-prompt-lead">{t(lang, 'admin.prompt.lead')}</p>
  <div class="d-field">
    <label for="admin-password">{t(lang, 'admin.prompt.label')}</label>
    <input
      id="admin-password"
      class="d-input"
      type={show ? 'text' : 'password'}
      autocomplete="current-password"
      autocapitalize="none"
      spellcheck="false"
      bind:this={input}
      bind:value={password}
      aria-invalid={fail || empty ? 'true' : undefined}
      aria-describedby={fail || empty
        ? 'admin-prompt-lead admin-password-error'
        : 'admin-prompt-lead'}
    />
  </div>
  <label class="d-option">
    <input type="checkbox" bind:checked={show} />
    <span>{t(lang, 'password.show')}</span>
  </label>
  {#if fail || empty}
    <FieldFail
      id="admin-password-error"
      text={waited
        ? t(lang, 'admin.prompt.waited')
        : fail
          ? adminFailureText(lang, fail)
          : t(lang, 'admin.prompt.empty')}
    />
  {/if}
  <div class="adm-actions">
    <button
      type="submit"
      class="d-btn d-btn-primary"
      disabled={admin.checking || left > 0}
      data-action="enter"
      data-wait={left}
    >
      {left > 0
        ? format(lang, 'admin.prompt.waiting', { wait: waitWords(left, lang) })
        : t(lang, admin.checking ? 'admin.prompt.checking' : 'admin.prompt.submit')}
    </button>
    <button type="button" class="d-btn d-btn-quiet" onclick={() => admin.cancel()}>
      {t(lang, 'common.cancel')}
    </button>
  </div>
  <p class="adm-soft">{t(lang, 'admin.prompt.forgot')}</p>
</form>
