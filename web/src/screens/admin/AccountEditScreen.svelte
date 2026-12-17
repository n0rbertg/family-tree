<script lang="ts">
  // "Adatok módosítása" of an account: name, language, text size, and who
  // the account is in the tree (or nobody). Only what changed is sent.
  import { onMount } from 'svelte';
  import type { TextSize } from '../../lib/api';
  import { t, type Lang } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { Failure } from '../../lib/messages';
  import type { AccountChange } from '../../lib/admin/api';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import { adminFailureText } from '../../lib/admin/words';
  import AccountFields from '../../components/admin/AccountFields.svelte';
  import Problem from '../../components/admin/Problem.svelte';

  let { id }: { id: string } = $props();

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const loaded = new Loaded(ctx.state, () => ctx.api.account(id));

  let name = $state('');
  let accountLang = $state<Lang>('hu');
  let textSize = $state<TextSize>('normal');
  let person = $state<string | null>(null);
  let ready = $state(false);
  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let errors = $state<Partial<Record<'name' | 'person', string>>>({});

  onMount(async () => {
    await loaded.load();
    const account = loaded.value?.account;
    if (!account) return;
    name = account.name;
    accountLang = account.lang;
    textSize = account.textSize;
    person = account.personMissing ? null : account.person;
    ready = true;
  });

  async function submit(event: SubmitEvent): Promise<void> {
    event.preventDefault();
    const before = loaded.value?.account;
    if (busy || !before) return;
    fail = null;
    errors = {};
    const typed = name.trim();
    if (typed === '') {
      errors = { name: t(lang, 'admin.error.input.name') };
      document.getElementById('account-name')?.focus();
      return;
    }
    const change: AccountChange = {};
    if (typed !== before.name) change.name = typed;
    if (accountLang !== before.lang) change.lang = accountLang;
    if (textSize !== before.textSize) change.textSize = textSize;
    if (person !== before.person) change.person = person ?? '';
    if (Object.keys(change).length > 0) {
      busy = true;
      const outcome = await attempt(ctx.state, () => ctx.api.changeAccount(id, change));
      busy = false;
      if (!outcome.done) {
        const failure = outcome.failure;
        if (failure === null) return;
        if (failure.code === 'person-taken' || failure.field === 'person') {
          errors = { person: adminFailureText(lang, failure) };
        } else if (failure.field === 'name') {
          errors = { name: adminFailureText(lang, failure) };
        } else {
          fail = failure;
        }
        return;
      }
    }
    ctx.state.say([t(lang, 'admin.edit.saved')]);
    ctx.leave({ kind: 'account', id });
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.edit.title')}</h1>
{#if loaded.failure || loaded.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.account.failed')}
    failure={loaded.failure}
    cancelled={loaded.cancelled}
    onretry={() => void loaded.load()}
  />
{:else if !ready}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  <form class="adm-form" onsubmit={submit} novalidate data-form="edit-account">
    <AccountFields
      {lang}
      index={ctx.index}
      bind:name
      bind:accountLang
      bind:textSize
      bind:person
      disabled={busy}
      {errors}
    />
    {#if fail}
      <p class="adm-error" role="alert">{adminFailureText(lang, fail)}</p>
    {/if}
    <div class="adm-actions">
      <button type="submit" class="d-btn d-btn-primary" disabled={busy} data-action="save">
        {t(lang, busy ? 'admin.saving' : 'admin.save')}
      </button>
      <a
        class="d-btn d-btn-quiet"
        href={ctx.href({ kind: 'account', id })}
        onclick={inApp(() => ctx.leave({ kind: 'account', id }))}
      >
        {t(lang, 'common.cancel')}
      </a>
    </div>
  </form>
{/if}
