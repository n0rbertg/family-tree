<script lang="ts">
  // "Előzmények" (/admin/history): the tree's history as sentences, newest
  // first: who did what to whom, and when, in natural words ("Kovács
  // Zoltán gyermeket vett fel: Kovács Bendegúz · ma 10:42"). It can be
  // narrowed to one account. From here: taking back one account's changes
  // (/admin/history/revert), the kept states of the tree
  // (/admin/history/snapshots) and the audit log (/admin/history/audit).
  import { onMount } from 'svelte';
  import { t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import type { AdminAccount, HistoryEntry } from '../../lib/admin/api';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import type { Failure } from '../../lib/messages';
  import { historyText, treeFailureText, whenText } from '../../lib/admin/tree-words';
  import Problem from '../../components/admin/Problem.svelte';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';
  import UndoIcon from '../../components/icons/UndoIcon.svelte';

  const PAGE = 50;

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  let account = $state('');
  const accounts = new Loaded(ctx.state, () => ctx.api.accounts());
  const history = new Loaded(ctx.state, () =>
    ctx.api.history({ account: account || undefined, limit: PAGE }),
  );
  let more = $state.raw<HistoryEntry[]>([]);
  let moreFail = $state<Failure | null>(null);
  let loadingMore = $state(false);
  let exhausted = $state(false);
  const now = new Date();

  onMount(() => {
    void accounts.load();
    void history.load();
  });

  const entries = $derived([...(history.value?.entries ?? []), ...more]);
  $effect(() => {
    if (history.value) exhausted = history.value.entries.length < PAGE;
  });

  function filter(): void {
    more = [];
    moreFail = null;
    void history.load();
  }

  async function older(): Promise<void> {
    const last = entries[entries.length - 1];
    if (loadingMore || last === undefined) return;
    loadingMore = true;
    moreFail = null;
    const outcome = await attempt(ctx.state, () =>
      ctx.api.history({ account: account || undefined, before: last.seq, limit: PAGE }),
    );
    loadingMore = false;
    if (!outcome.done) {
      moreFail = outcome.failure;
      return;
    }
    more = [...more, ...outcome.value.entries];
    exhausted = outcome.value.entries.length < PAGE;
  }

  const nameOf = (id: string) => ctx.personName(id);
  const choices = $derived(
    (accounts.value?.accounts ?? [])
      .slice()
      .sort((a: AdminAccount, b: AdminAccount) => a.name.localeCompare(b.name, lang)),
  );
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.history')}</h1>
<p class="adm-lead">{t(lang, 'admin.history.lead')}</p>

<ul class="adm-list" data-history-links>
  <li>
    <a
      class="d-btn d-btn-wide"
      href={ctx.href({ kind: 'revert' })}
      onclick={inApp(() => ctx.go({ kind: 'revert' }))}
      data-link="revert"
    >
      <UndoIcon /><span>{t(lang, 'admin.revert.title')}</span>
    </a>
  </li>
  <li>
    <a
      class="d-btn d-btn-wide"
      href={ctx.href({ kind: 'snapshots' })}
      onclick={inApp(() => ctx.go({ kind: 'snapshots' }))}
      data-link="snapshots"
    >
      <OpenIcon /><span>{t(lang, 'admin.snapshots.title')}</span>
    </a>
  </li>
  <li>
    <a
      class="d-btn d-btn-wide"
      href={ctx.href({ kind: 'audit' })}
      onclick={inApp(() => ctx.go({ kind: 'audit' }))}
      data-link="audit"
    >
      <OpenIcon /><span>{t(lang, 'admin.audit.title')}</span>
    </a>
  </li>
</ul>

<section class="adm-section" aria-labelledby="history-list-title">
  <h2 id="history-list-title">{t(lang, 'admin.history.list')}</h2>
  <div class="d-field">
    <label for="history-account">{t(lang, 'admin.history.filter')}</label>
    <select
      id="history-account"
      class="d-input"
      bind:value={account}
      onchange={filter}
      data-field="account"
    >
      <option value="">{t(lang, 'admin.history.everybody')}</option>
      {#each choices as choice (choice.id)}
        <option value={choice.id}>{choice.name}</option>
      {/each}
      <option value="cli">{t(lang, 'admin.who.cli')}</option>
    </select>
  </div>

  {#if history.failure || history.cancelled}
    <Problem
      {lang}
      lead={t(lang, 'admin.history.failed')}
      failure={history.failure}
      cancelled={history.cancelled}
      onretry={() => void history.load()}
      say={treeFailureText}
    />
  {:else if history.value === null || history.loading}
    <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
  {:else if entries.length === 0}
    <p data-history="none">{t(lang, 'admin.history.none')}</p>
  {:else}
    <ul class="adm-list" data-history>
      {#each entries as entry (entry.seq)}
        <li class="adm-card" data-entry={entry.seq} data-kind={entry.kind} data-op={entry.op ?? ''}>
          <p class="sentence">{historyText(entry, nameOf, lang, now)}</p>
          <p class="adm-soft">{whenText(entry.time, lang, now)}</p>
          {#if entry.undoneBy}
            <strong class="adm-tag" data-undone>{t(lang, 'admin.history.undone')}</strong>
          {/if}
        </li>
      {/each}
    </ul>
    {#if moreFail}<Problem {lang} failure={moreFail} say={treeFailureText} />{/if}
    {#if !exhausted}
      <div class="adm-actions">
        <button
          type="button"
          class="d-btn"
          disabled={loadingMore}
          onclick={() => void older()}
          data-action="older"
        >
          {t(lang, loadingMore ? 'common.loading' : 'admin.history.older')}
        </button>
      </div>
    {/if}
  {/if}
</section>

<style>
  .sentence {
    font-weight: var(--font-weight-strong);
    overflow-wrap: anywhere;
  }
</style>
