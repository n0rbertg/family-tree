<script lang="ts">
  // "Fiókok és meghívók": every account as a card (name, role in words, the
  // person in the tree, devices, last seen in natural words, disabled), and
  // "Új fiók és meghívó". A card's "Megnyitás" leads to the account's page.
  import { onMount } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { Loaded, adminContext } from '../../lib/admin/context.svelte';
  import { accountStateText, inviteText, lastSeenText, roleName } from '../../lib/admin/words';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';
  import PersonAddIcon from '../../components/icons/PersonAddIcon.svelte';
  import Problem from '../../components/admin/Problem.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const list = new Loaded(ctx.state, () => ctx.api.accounts());
  onMount(() => void list.load());

  const now = new Date();
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.accounts')}</h1>
<p class="adm-lead">{t(lang, 'admin.accounts.lead')}</p>
<div class="adm-actions">
  <a
    class="d-btn d-btn-primary"
    href={ctx.href({ kind: 'accountNew' })}
    onclick={inApp(() => ctx.go({ kind: 'accountNew' }))}
    data-action="new-account"
  >
    <PersonAddIcon /><span>{t(lang, 'admin.accounts.new')}</span>
  </a>
</div>

{#if list.failure || list.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.accounts.failed')}
    failure={list.failure}
    cancelled={list.cancelled}
    onretry={() => void list.load()}
  />
{:else if list.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  <ul class="adm-list" data-accounts>
    {#each list.value.accounts as account (account.id)}
      {@const person = ctx.personName(account.person)}
      <li
        class="adm-card"
        data-account={account.id}
        data-state={account.disabled ? 'off' : 'on'}
        aria-labelledby="account-{account.id}"
      >
        <h2 id="account-{account.id}" class="name">{account.name}</h2>
        <ul class="adm-facts" id="account-{account.id}-facts">
          <li data-role={account.role}>
            {format(lang, 'admin.account.role', { role: roleName(account.role, lang) })}
          </li>
          {#if account.disabled}
            <li><strong class="adm-tag">{t(lang, 'admin.account.disabled')}</strong></li>
          {/if}
          <li>
            {#if account.personMissing}
              {t(lang, 'admin.account.personMissing')}
            {:else if account.person !== null}
              {format(lang, 'admin.account.person', { name: person ?? account.person })}
            {:else}
              {t(lang, 'admin.account.noPerson')}
            {/if}
          </li>
          {#if !account.disabled}
            <li>{accountStateText(account, lang)}</li>
          {/if}
          <li data-last-seen>{lastSeenText(account, lang, now)}</li>
          {#if !account.disabled && account.state === 'never-opened'}
            <li>{inviteText(account.invite, account.role, lang, now)}</li>
          {/if}
          {#if account.id === ctx.me.account.id}
            <li><strong>{t(lang, 'admin.account.you')}</strong></li>
          {/if}
        </ul>
        <div class="adm-actions">
          <a
            class="d-btn"
            href={ctx.href({ kind: 'account', id: account.id })}
            onclick={inApp(() => ctx.go({ kind: 'account', id: account.id }))}
            data-action="open-account"
          >
            <OpenIcon /><span>
              {t(lang, 'admin.accounts.open')}<span class="visually-hidden">: {account.name}</span>
            </span>
          </a>
        </div>
      </li>
    {/each}
  </ul>
{/if}

<style>
  .name {
    font-family: var(--font-tree);
  }
</style>
