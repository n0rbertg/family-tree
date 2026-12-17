<script lang="ts">
  // "Szerep módosítása": the three roles, each in one sentence, and before
  // anything is saved what the change will do in words (lib/admin/words.ts,
  // roleConsequences): becoming an administrator signs every device out and
  // makes a new invite, which is shown at once; other changes keep the
  // devices signed in. The two that disrupt at once ask once more first
  // (components/admin/Confirm.svelte): making somebody an administrator
  // (every device of theirs is signed out, their invite ends), and giving up
  // one's own administrator role (the admin area closes for good).
  import { onMount } from 'svelte';
  import type { Role } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { Failure } from '../../lib/messages';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import { adminFailureText, counted, roleConsequences } from '../../lib/admin/words';
  import Confirm from '../../components/admin/Confirm.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import RoleChoice from '../../components/admin/RoleChoice.svelte';

  let { id }: { id: string } = $props();

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const loaded = new Loaded(ctx.state, () => ctx.api.account(id));

  let role = $state<Role>('editor');
  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  /** The question before a change that disrupts at once. */
  let asking = $state(false);

  onMount(async () => {
    await loaded.load();
    const account = loaded.value?.account;
    if (account) role = account.role;
  });

  const account = $derived(loaded.value?.account ?? null);
  const self = $derived(id === ctx.me.account.id);
  const said = $derived(account === null ? [] : roleConsequences(account, role, lang, self));
  /** Signs devices out (to administrator), or takes the admin area from the one changing it. */
  const disruptive = $derived(
    account !== null &&
      role !== account.role &&
      ((role === 'admin' && !account.disabled) || (self && account.role === 'admin')),
  );

  function submit(event: SubmitEvent): void {
    event.preventDefault();
    if (busy || account === null) return;
    if (role === account.role) {
      ctx.leave({ kind: 'account', id });
      return;
    }
    fail = null;
    if (disruptive) {
      asking = true;
      return;
    }
    void change();
  }

  async function change(): Promise<void> {
    if (busy || account === null) return;
    fail = null;
    busy = true;
    const outcome = await attempt(ctx.state, () => ctx.api.setRole(id, role));
    busy = false;
    asking = false;
    if (!outcome.done) {
      fail = outcome.failure;
      return;
    }
    const answer = outcome.value;
    if (answer.invite) {
      ctx.state.say([
        format(lang, 'admin.role.adminSaved', {
          name: answer.account.name,
          devices: counted(lang, 'device', answer.signedOut ?? 0),
        }),
      ]);
      ctx.state.showInvite(answer.account, answer.invite);
      ctx.go({ kind: 'accountInvite', id }, 'replace');
      return;
    }
    ctx.state.say([t(lang, 'admin.role.saved')]);
    ctx.leave({ kind: 'account', id });
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.role.title')}</h1>
{#if loaded.failure || loaded.cancelled}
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
  <p class="adm-lead name">{account.name}</p>
  <form class="adm-form" onsubmit={submit} novalidate data-form="role">
    <RoleChoice {lang} bind:role disabled={busy || asking} />
    <section class="what" aria-labelledby="role-what" aria-live="polite" data-consequences>
      <h2 id="role-what">{t(lang, 'admin.role.what')}</h2>
      <ul>
        {#each said as line (line)}<li>{line}</li>{/each}
      </ul>
    </section>
    {#if fail}
      <p class="adm-error" role="alert">{adminFailureText(lang, fail)}</p>
    {/if}
    {#if asking}
      <Confirm
        {lang}
        question={t(
          lang,
          self && account.role === 'admin'
            ? 'admin.role.confirm.self'
            : 'admin.role.confirm.question',
        )}
        lines={said}
        confirm={t(lang, 'admin.role.confirm.button')}
        {busy}
        onconfirm={() => void change()}
        oncancel={() => (asking = false)}
        trigger="save"
      />
    {:else}
      <div class="adm-actions">
        <button type="submit" class="d-btn d-btn-primary" disabled={busy} data-action="save">
          {t(lang, busy ? 'admin.saving' : 'admin.role.save')}
        </button>
        <a
          class="d-btn d-btn-quiet"
          href={ctx.href({ kind: 'account', id })}
          onclick={inApp(() => ctx.leave({ kind: 'account', id }))}
        >
          {t(lang, 'common.cancel')}
        </a>
      </div>
    {/if}
  </form>
{/if}

<style>
  .name {
    font-family: var(--font-tree);
    font-weight: var(--font-weight-strong);
  }

  .what {
    display: grid;
    gap: var(--space-2);
    padding: var(--space-3) var(--space-4);
    border: var(--border-width-rule) solid var(--color-border-strong);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
  }

  .what ul {
    margin: 0;
    padding-inline-start: 1.25em;
  }

  .what h2 {
    font-size: var(--text-subheading);
  }
</style>
