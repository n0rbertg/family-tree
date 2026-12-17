<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { format, t } from '../lib/i18n';
  import { failure, failureText, type Failure } from '../lib/messages';
  import { MIN_PASSWORD, passwordLength } from '../lib/password';

  // A first administrator, right after joining: set the admin password. It
  // is asked for before administrator actions only, never to sign in.
  let { app }: { app: AppState } = $props();

  let password = $state('');
  let show = $state(false);
  let fail = $state<Failure | null>(null);

  const count = $derived(passwordLength(password));

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (count < MIN_PASSWORD) {
      fail = { ...failure('password-too-short'), values: { min: MIN_PASSWORD } };
      return;
    }
    fail = await app.setPassword(password);
  }
</script>

<form onsubmit={submit} novalidate>
  <h1 tabindex="-1">{t(app.lang, 'password.title')}</h1>
  <p class="lead">{t(app.lang, 'password.lead')}</p>
  <p>{format(app.lang, 'password.rule', { min: MIN_PASSWORD })}</p>

  <div class="field">
    <label for="new-password">{t(app.lang, 'password.label')}</label>
    <input
      id="new-password"
      class="input"
      type={show ? 'text' : 'password'}
      value={password}
      oninput={(event) => (password = event.currentTarget.value)}
      autocomplete="new-password"
      autocapitalize="none"
      spellcheck="false"
      aria-describedby="new-password-count"
    />
    <p id="new-password-count" class="quiet count">
      {format(app.lang, count < MIN_PASSWORD ? 'password.count' : 'password.enough', {
        count,
        min: MIN_PASSWORD,
      })}
    </p>
  </div>

  <label class="option">
    <input type="checkbox" bind:checked={show} />
    <span>{t(app.lang, 'password.show')}</span>
  </label>

  {#if fail}
    <p class="error" role="alert">{failureText(app.lang, fail)}</p>
  {/if}

  <div class="actions">
    <button type="submit" class="btn btn-primary" disabled={app.busy}>
      {t(app.lang, 'password.save')}
    </button>
  </div>
  <p class="quiet keep">{t(app.lang, 'password.keep')}</p>
</form>

<style>
  .count {
    margin: 0;
  }

  .keep {
    margin: 1.5rem 0 0;
  }
</style>
