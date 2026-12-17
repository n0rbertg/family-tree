<script lang="ts">
  // A new invite for an account (/admin/accounts/<id>/invite), and the share
  // sheet of a link that has just been made here or by the page before (a
  // new account, a new administrator, a removed admin password). The link
  // is in memory only and is forgotten when the sheet is closed or the page
  // is left; the address never holds it.
  import { onDestroy, onMount } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import type { Failure } from '../../lib/messages';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import ShareSheet from '../../components/admin/ShareSheet.svelte';
  import LinkIcon from '../../components/icons/LinkIcon.svelte';

  let { id }: { id: string } = $props();

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const said = ctx.state.take();
  const shown = $derived(ctx.state.invite?.account === id ? ctx.state.invite : null);
  const loaded = new Loaded(ctx.state, () => ctx.api.account(id));

  let busy = $state(false);
  let fail = $state<Failure | null>(null);

  onMount(() => {
    if (shown === null) void loaded.load();
  });
  onDestroy(() => ctx.state.forgetInvite());

  const account = $derived(loaded.value?.account ?? null);

  async function make(): Promise<void> {
    if (busy) return;
    busy = true;
    fail = null;
    const outcome = await attempt(ctx.state, () => ctx.api.invite(id));
    busy = false;
    if (outcome.done) ctx.state.showInvite(outcome.value.account, outcome.value.invite);
    else fail = outcome.failure;
  }

  function close(): void {
    ctx.state.forgetInvite();
    ctx.leave({ kind: 'account', id });
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.invite.title')}</h1>
{#each said as line (line)}<Done text={line} />{/each}

{#if shown}
  <ShareSheet {lang} invite={shown} onclose={close} />
{:else if loaded.failure || loaded.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.account.failed')}
    failure={loaded.failure}
    cancelled={loaded.cancelled}
    onretry={() => void loaded.load()}
  />
{:else if account === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  <p class="adm-lead">{format(lang, 'admin.invite.for', { name: account.name })}</p>
  {#if account.disabled}
    <p>{t(lang, 'admin.error.accountDisabled')}</p>
  {:else}
    <p>{t(lang, 'admin.invite.make.lead')}</p>
    {#if fail}<Problem {lang} failure={fail} />{/if}
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn d-btn-primary"
        disabled={busy}
        onclick={() => void make()}
        data-action="make-invite"
      >
        <LinkIcon /><span>{t(lang, busy ? 'admin.invite.making' : 'admin.invite.make')}</span>
      </button>
    </div>
  {/if}
{/if}
