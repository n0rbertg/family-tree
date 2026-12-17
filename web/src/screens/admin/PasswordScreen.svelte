<script lang="ts">
  // "Admin jelszó módosítása": the current admin password and a new one, with
  // the rule in words (at least 15 characters; a sentence of four or five
  // words works well) and a count as it is typed, as on the first
  // administrator's password screen (screens/Password.svelte). An
  // administrator without a password who cannot set one here is told that
  // it takes a new invite.
  import FieldFail from '../../components/admin/FieldFail.svelte';
  import { format, t } from '../../lib/i18n';
  import { failure, type Failure } from '../../lib/messages';
  import { MIN_PASSWORD, passwordLength } from '../../lib/password';
  import { adminContext } from '../../lib/admin/context.svelte';
  import { adminFailureText } from '../../lib/admin/words';
  import { errorCode } from '../../lib/api';
  import Done from '../../components/admin/Done.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const hasPassword = $derived(ctx.state.stepUp.hasPassword);

  let current = $state('');
  let next = $state('');
  let show = $state(false);
  let busy = $state(false);
  let saved = $state(false);
  let fail = $state<Failure | null>(null);
  const count = $derived(passwordLength(next));

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy) return;
    saved = false;
    if (current === '') {
      fail = { code: 'need-current', values: {} };
      document.getElementById('admin-current')?.focus();
      return;
    }
    if (count < MIN_PASSWORD) {
      fail = { ...failure('password-too-short'), values: { min: MIN_PASSWORD } };
      document.getElementById('admin-new')?.focus();
      return;
    }
    busy = true;
    fail = null;
    try {
      ctx.state.seen(await ctx.api.setPassword(next, current));
      saved = true;
      current = '';
      next = '';
    } catch (error) {
      fail = failure(errorCode(error), error);
    } finally {
      busy = false;
    }
  }

  const failText = $derived(
    fail === null
      ? ''
      : fail.code === 'need-current'
        ? t(lang, 'admin.password.needCurrent')
        : adminFailureText(lang, fail),
  );
  const onNew = $derived(
    fail !== null &&
      ['password-too-short', 'password-too-long', 'password-weak'].includes(fail.code),
  );
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.password')}</h1>
{#if !hasPassword}
  <p class="adm-lead">{t(lang, 'error.freshLink')}</p>
{:else}
  <p class="adm-lead">{t(lang, 'admin.password.lead')}</p>
  <p>{format(lang, 'password.rule', { min: MIN_PASSWORD })}</p>
  <form class="adm-form" onsubmit={submit} novalidate data-form="password">
    <div class="d-field">
      <label for="admin-current">{t(lang, 'admin.password.current')}</label>
      <input
        id="admin-current"
        class="d-input"
        type={show ? 'text' : 'password'}
        autocomplete="current-password"
        autocapitalize="none"
        spellcheck="false"
        disabled={busy}
        bind:value={current}
        aria-invalid={fail && !onNew ? 'true' : undefined}
        aria-describedby={fail && !onNew ? 'admin-password-fail' : undefined}
      />
    </div>
    <div class="d-field">
      <label for="admin-new">{t(lang, 'password.label')}</label>
      <input
        id="admin-new"
        class="d-input"
        type={show ? 'text' : 'password'}
        autocomplete="new-password"
        autocapitalize="none"
        spellcheck="false"
        disabled={busy}
        bind:value={next}
        aria-invalid={onNew ? 'true' : undefined}
        aria-describedby={onNew ? 'admin-new-count admin-password-fail' : 'admin-new-count'}
      />
      <p id="admin-new-count" class="adm-soft">
        {format(lang, count < MIN_PASSWORD ? 'password.count' : 'password.enough', {
          count,
          min: MIN_PASSWORD,
        })}
      </p>
    </div>
    <label class="d-option">
      <input type="checkbox" bind:checked={show} />
      <span>{t(lang, 'password.show')}</span>
    </label>
    {#if fail}
      <FieldFail id="admin-password-fail" text={failText} />
    {/if}
    {#if saved}<Done text={t(lang, 'admin.password.saved')} />{/if}
    <div class="adm-actions">
      <button type="submit" class="d-btn d-btn-primary" disabled={busy} data-action="save">
        {t(lang, busy ? 'admin.saving' : 'password.save')}
      </button>
    </div>
    <p class="adm-soft">{t(lang, 'password.keep')}</p>
  </form>
{/if}
