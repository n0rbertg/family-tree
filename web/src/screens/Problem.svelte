<script lang="ts">
  import type { AppState } from '../lib/app.svelte';
  import { telHref } from '../lib/arrival';
  import { format, t } from '../lib/i18n';

  // The invite did not sign its holder in. A link the server recognised
  // (expired, or the account is on five devices already) gets a personal
  // page with whom to call; anything else gets a page that names nobody.
  let { app }: { app: AppState } = $props();

  const problem = $derived(app.problem);
  const personal = $derived(
    problem !== null && (problem.kind === 'expired' || problem.kind === 'device-limit')
      ? problem
      : null,
  );
  const contactName = $derived(personal?.contact?.name.trim() ?? '');
  const phone = $derived(personal?.contact?.phone.trim() ?? '');
  const tel = $derived(telHref(phone));
  // The words around the number, so that the number itself never breaks in two.
  const call = $derived(
    t(app.lang, 'invite.call')
      .split('{phone}')
      .map((part) => part.trim()),
  );
</script>

{#if personal}
  <h1 tabindex="-1">
    {format(
      app.lang,
      personal.kind === 'expired' ? 'invite.expired.title' : 'invite.deviceLimit.title',
      { name: personal.name },
    )}
  </h1>
  <p class="lead">
    {t(app.lang, personal.kind === 'expired' ? 'invite.expired.lead' : 'invite.deviceLimit.lead')}
  </p>
  {#if contactName !== ''}
    <p class="lead">{format(app.lang, 'invite.contact', { name: contactName })}</p>
  {:else if tel === ''}
    <p class="lead">{t(app.lang, 'invite.ask')}</p>
  {/if}
  {#if tel !== ''}
    <a class="btn btn-primary btn-big" href={tel}>
      <span>{call[0]}</span>
      <span>{phone}</span>
      {#if call[1]}<span>{call[1]}</span>{/if}
    </a>
  {/if}
{:else if problem?.kind === 'disabled'}
  <h1 tabindex="-1">{t(app.lang, 'invite.disabled.title')}</h1>
  <p class="lead">{t(app.lang, 'invite.ask')}</p>
{:else}
  <h1 tabindex="-1">{t(app.lang, 'invite.unknown.title')}</h1>
  <p class="lead">{t(app.lang, 'invite.unknown.lead')}</p>
{/if}
