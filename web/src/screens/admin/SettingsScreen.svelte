<script lang="ts">
  // "Beállítások": what the API lets the administrators set, each with one
  // sentence that says what it is for. Today that is the contact shown on an
  // expired invite ("Kit hívjanak?").
  import FieldFail from '../../components/admin/FieldFail.svelte';
  import { onMount } from 'svelte';
  import { t } from '../../lib/i18n';
  import type { Failure } from '../../lib/messages';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import { adminFailureText } from '../../lib/admin/words';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const loaded = new Loaded(ctx.state, () => ctx.api.settings());

  let name = $state('');
  let phone = $state('');
  let ready = $state(false);
  let busy = $state(false);
  let saved = $state(false);
  let fail = $state<Failure | null>(null);

  onMount(async () => {
    await loaded.load();
    if (loaded.value === null) return;
    name = loaded.value.contact.name;
    phone = loaded.value.contact.phone;
    ready = true;
  });

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    if (busy) return;
    busy = true;
    saved = false;
    fail = null;
    const outcome = await attempt(ctx.state, () =>
      ctx.api.saveSettings({ contact: { name: name.trim(), phone: phone.trim() } }),
    );
    busy = false;
    if (outcome.done) {
      name = outcome.value.contact.name;
      phone = outcome.value.contact.phone;
      saved = true;
    } else {
      fail = outcome.failure;
    }
  }

  const fieldError = $derived(fail?.code === 'invalid-input' ? (fail.field ?? null) : null);
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.settings')}</h1>
{#if loaded.failure || loaded.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.settings.failed')}
    failure={loaded.failure}
    cancelled={loaded.cancelled}
    onretry={() => void loaded.load()}
  />
{:else if !ready}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  <form class="adm-form" onsubmit={submit} novalidate data-form="settings">
    <fieldset class="adm-form" disabled={busy}>
      <legend class="legend">{t(lang, 'admin.settings.contact')}</legend>
      <p>{t(lang, 'admin.settings.contact.lead')}</p>
      <div class="d-field">
        <label for="contact-name">{t(lang, 'admin.settings.name')}</label>
        <p class="adm-hint" id="contact-name-hint">{t(lang, 'admin.settings.name.hint')}</p>
        <input
          id="contact-name"
          class="d-input"
          autocomplete="off"
          maxlength="60"
          bind:value={name}
          aria-describedby={fieldError === 'name'
            ? 'contact-name-hint contact-fail'
            : 'contact-name-hint'}
          aria-invalid={fieldError === 'name' ? 'true' : undefined}
        />
      </div>
      <div class="d-field">
        <label for="contact-phone">{t(lang, 'admin.settings.phone')}</label>
        <p class="adm-hint" id="contact-phone-hint">{t(lang, 'admin.settings.phone.hint')}</p>
        <input
          id="contact-phone"
          class="d-input"
          type="tel"
          autocomplete="off"
          bind:value={phone}
          aria-describedby={fieldError === 'phone'
            ? 'contact-phone-hint contact-fail'
            : 'contact-phone-hint'}
          aria-invalid={fieldError === 'phone' ? 'true' : undefined}
        />
      </div>
    </fieldset>
    {#if fail && fieldError !== null}
      <FieldFail id="contact-fail" text={adminFailureText(lang, fail)} />
    {:else if fail}
      <p class="adm-error" role="alert">{adminFailureText(lang, fail)}</p>
    {/if}
    {#if saved}<Done text={t(lang, 'admin.settings.saved')} />{/if}
    <div class="adm-actions">
      <button type="submit" class="d-btn d-btn-primary" disabled={busy} data-action="save">
        {t(lang, busy ? 'admin.saving' : 'admin.save')}
      </button>
    </div>
  </form>
{/if}

<style>
  .legend {
    margin-bottom: var(--space-2);
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
  }
</style>
