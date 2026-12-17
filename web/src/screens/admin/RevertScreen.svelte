<script lang="ts">
  // "Módosítások visszavonása" (/admin/history/revert): everything one
  // account changed since a moment, taken back at once (docs/API.md,
  // "History and revert").
  //
  //   1. whose changes: an account;
  //   2. since when: one of that account's changes, chosen from the list
  //      ("ettől kezdve");
  //   3. "Mi történne?": the server's dry run, shown exactly: which changes
  //      would be taken back, which would not and why. Nothing changes;
  //   4. "Visszavonás" asks once more, then the real run on the very
  //      revision of the dry run. If the tree moved in between (409
  //      stale-revision), nothing was done: the dry run is made again and
  //      shown, and the administrator decides again.
  // A snapshot is kept before the real run; restoring it takes the whole
  // revert back.
  import { onMount, tick } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { failure, type Failure } from '../../lib/messages';
  import { Cancelled } from '../../lib/admin/admin.svelte';
  import type { HistoryEntry, RevertAnswer } from '../../lib/admin/api';
  import { Loaded, adminContext } from '../../lib/admin/context.svelte';
  import {
    changeShortText,
    historyText,
    skipReasonText,
    treeFailureText,
    whenText,
  } from '../../lib/admin/tree-words';
  import Confirm from '../../components/admin/Confirm.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import UndoIcon from '../../components/icons/UndoIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const accounts = new Loaded(ctx.state, () => ctx.api.accounts());
  onMount(() => void accounts.load());

  let account = $state('');
  let since = $state('');
  let entries = $state.raw<HistoryEntry[] | null>(null);
  let plan = $state.raw<RevertAnswer | null>(null);
  let result = $state.raw<RevertAnswer | null>(null);
  let fail = $state<Failure | null>(null);
  let busy = $state(false);
  let asking = $state(false);
  /** The tree moved between the dry run and the real one: the dry run was made again. */
  let moved = $state(false);
  const now = new Date();

  async function run<T>(action: () => Promise<T>): Promise<T | null> {
    fail = null;
    try {
      return await ctx.state.run(action);
    } catch (error) {
      if (!(error instanceof Cancelled)) fail = failure(errorCode(error), error);
      return null;
    }
  }

  function focus(selector: string): void {
    void tick().then(() => document.querySelector<HTMLElement>(selector)?.focus());
  }

  async function chooseAccount(): Promise<void> {
    entries = null;
    since = '';
    plan = null;
    result = null;
    moved = false;
    if (account === '') return;
    busy = true;
    const answer = await run(() => ctx.api.history({ account, limit: 100 }));
    busy = false;
    if (answer !== null) entries = answer.entries;
  }

  /** The changes of the account that a revert can start from: its own changes, not taken back. */
  const choices = $derived(
    (entries ?? []).filter(
      (entry) => (entry.kind === 'change' || entry.kind === 'start') && !entry.undoneBy,
    ),
  );

  async function dryRun(): Promise<void> {
    if (busy || account === '' || since === '') return;
    busy = true;
    result = null;
    const answer = await run(() => ctx.api.revertDryRun(account, since));
    busy = false;
    plan = answer;
    if (answer !== null) focus('#revert-plan-title');
  }

  async function revert(): Promise<void> {
    if (busy || plan === null) return;
    busy = true;
    const rev = plan.rev;
    const answer = await run(() => ctx.api.revert(account, since, rev));
    busy = false;
    asking = false;
    if (answer === null) {
      if (fail?.code === 'stale-revision') {
        // Nothing was done: look again at what would happen now, with the
        // page's copy of the tree (the names in the list) fetched again.
        const again = fail;
        if (again.values.rev !== undefined) ctx.noteRev(again.values.rev);
        // The account's list too: a change made meanwhile is then named in
        // full in the new plan, not by its kind alone.
        const fresh = await run(() => ctx.api.history({ account, limit: 100 }));
        if (fresh !== null) entries = fresh.entries;
        await dryRun();
        moved = plan !== null;
        if (!moved) fail = again;
      }
      return;
    }
    moved = false;
    result = answer;
    plan = null;
    if (answer.reverted.length > 0) ctx.treeChanged(answer.rev);
    focus('[data-revert-done]');
  }

  /** A change of the list by its number, as a sentence; a short word for one not in the list. */
  function changeText(seq: number, op?: string): string {
    const entry = entries?.find((item) => item.seq === seq);
    if (entry) return historyText(entry, (id) => ctx.personName(id), lang, now);
    return changeShortText(op ?? '', lang);
  }

  function entryWhen(seq: number): string {
    const entry = entries?.find((item) => item.seq === seq);
    return entry ? whenText(entry.time, lang, now) : '';
  }

  const accountName = $derived(
    accounts.value?.accounts.find((item) => item.id === account)?.name ?? '',
  );
</script>

<h1 tabindex="-1">{t(lang, 'admin.revert.title')}</h1>
<p class="adm-lead">{t(lang, 'admin.revert.lead')}</p>

{#if accounts.failure || accounts.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.accounts.failed')}
    failure={accounts.failure}
    cancelled={accounts.cancelled}
    onretry={() => void accounts.load()}
  />
{:else if accounts.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else if result}
  <div tabindex="-1" data-revert-done>
    <Done
      text={result.reverted.length === 0
        ? t(lang, 'admin.revert.done.nothing')
        : format(lang, 'admin.revert.done', { n: result.reverted.length })}
    />
  </div>
  {#if result.skipped.length > 0}
    <p>{format(lang, 'admin.revert.done.skipped', { n: result.skipped.length })}</p>
  {/if}
  {#if result.snapshot}
    <p>{t(lang, 'admin.revert.done.snapshot')}</p>
  {/if}
  <div class="adm-actions">
    <a
      class="d-btn"
      href={ctx.href({ kind: 'history' })}
      onclick={inApp(() => ctx.go({ kind: 'history' }))}
    >
      {t(lang, 'admin.section.history')}
    </a>
  </div>
{:else}
  <div class="adm-form">
    <div class="d-field">
      <label for="revert-account">{t(lang, 'admin.revert.account')}</label>
      <select
        id="revert-account"
        class="d-input"
        bind:value={account}
        onchange={() => void chooseAccount()}
        disabled={busy}
        data-field="account"
      >
        <option value="">{t(lang, 'admin.revert.account.choose')}</option>
        {#each accounts.value.accounts as choice (choice.id)}
          <option value={choice.id}>{choice.name}</option>
        {/each}
      </select>
    </div>

    {#if account !== '' && entries !== null}
      {#if choices.length === 0}
        <p data-choices="none">{format(lang, 'admin.revert.noChanges', { name: accountName })}</p>
      {:else}
        <fieldset class="d-field" data-field="since">
          <legend>{t(lang, 'admin.revert.since')}</legend>
          <p class="adm-hint">{t(lang, 'admin.revert.since.hint')}</p>
          <div class="adm-choice">
            {#each choices as entry (entry.seq)}
              <label class="d-option" data-since={entry.seq}>
                <input
                  type="radio"
                  name="revert-since"
                  value={entry.time}
                  bind:group={since}
                  disabled={busy}
                  onchange={() => {
                    plan = null;
                    moved = false;
                  }}
                />
                <span class="adm-choice-text">
                  <span>{historyText(entry, (id) => ctx.personName(id), lang, now)}</span>
                  <span class="adm-soft">{whenText(entry.time, lang, now)}</span>
                </span>
              </label>
            {/each}
          </div>
        </fieldset>
      {/if}
    {/if}

    {#if plan === null}
      <div class="adm-actions">
        <button
          type="button"
          class="d-btn d-btn-primary"
          disabled={busy || since === ''}
          onclick={() => void dryRun()}
          data-action="dry-run"
        >
          {t(lang, busy ? 'common.loading' : 'admin.revert.dryRun')}
        </button>
      </div>
    {/if}
  </div>

  {#if fail}<Problem {lang} failure={fail} say={treeFailureText} />{/if}

  {#if plan}
    <section class="adm-section" aria-labelledby="revert-plan-title" data-plan>
      <h2 id="revert-plan-title" tabindex="-1">{t(lang, 'admin.revert.plan.title')}</h2>
      {#if moved}
        <p class="d-message" data-kind="error" role="alert" data-moved>
          <span class="d-message-text">{t(lang, 'admin.revert.moved')}</span>
        </p>
      {/if}
      <p class="adm-soft">{t(lang, 'admin.revert.plan.nothingYet')}</p>
      {#if plan.reverted.length === 0}
        <p data-reverted="none">{t(lang, 'admin.revert.plan.none')}</p>
      {:else}
        <h3>{format(lang, 'admin.revert.plan.reverted', { n: plan.reverted.length })}</h3>
        <ul class="adm-list" data-reverted>
          {#each plan.reverted as seq (seq)}
            <li class="adm-card" data-seq={seq}>
              <p>{changeText(seq)}</p>
              {#if entryWhen(seq)}<p class="adm-soft">{entryWhen(seq)}</p>{/if}
            </li>
          {/each}
        </ul>
      {/if}
      {#if plan.skipped.length > 0}
        <h3>{format(lang, 'admin.revert.plan.skipped', { n: plan.skipped.length })}</h3>
        <ul class="adm-list" data-skipped>
          {#each plan.skipped as skip (skip.seq)}
            <li class="adm-card" data-seq={skip.seq} data-reason={skip.reason}>
              <p>{changeText(skip.seq, skip.op)}</p>
              <p class="adm-soft">{skipReasonText(skip.reason, lang)}</p>
            </li>
          {/each}
        </ul>
      {/if}
      {#if plan.reverted.length > 0}
        {#if asking}
          <Confirm
            {lang}
            question={format(lang, 'admin.revert.confirm.question', { n: plan.reverted.length })}
            lines={[t(lang, 'admin.revert.confirm.snapshot')]}
            confirm={t(lang, 'admin.revert.confirm.button')}
            {busy}
            onconfirm={() => void revert()}
            oncancel={() => (asking = false)}
            trigger="revert"
          />
        {:else}
          <div class="adm-actions">
            <button
              type="button"
              class="d-btn d-btn-primary"
              disabled={busy}
              onclick={() => (asking = true)}
              data-action="revert"
            >
              <UndoIcon /><span>{t(lang, 'admin.revert.button')}</span>
            </button>
            <button
              type="button"
              class="d-btn d-btn-quiet"
              disabled={busy}
              onclick={() => {
                plan = null;
                moved = false;
              }}
            >
              {t(lang, 'common.cancel')}
            </button>
          </div>
        {/if}
      {/if}
    </section>
  {/if}
{/if}
