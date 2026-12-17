<script lang="ts">
  // "Biztonsági napló" (/admin/history/audit): sign-ins, refused presses,
  // and what administrators did (docs/API.md, "The audit log"), newest
  // first, each as a short sentence with who, from which device, when, and
  // whether it was refused. The server keeps ids only: names come from the
  // list of accounts. It can be narrowed to one account.
  import { onMount } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import type { AuditEntry } from '../../lib/admin/api';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import type { Failure } from '../../lib/messages';
  import { roleName } from '../../lib/admin/words';
  import {
    auditActorText,
    auditEventText,
    auditOutcomeText,
    treeFailureText,
    whenText,
  } from '../../lib/admin/tree-words';
  import Problem from '../../components/admin/Problem.svelte';

  const PAGE = 100;

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  let account = $state('');
  const accounts = new Loaded(ctx.state, () => ctx.api.accounts());
  const log = new Loaded(ctx.state, () =>
    ctx.api.audit({ account: account || undefined, limit: PAGE }),
  );
  let more = $state.raw<AuditEntry[]>([]);
  let moreFail = $state<Failure | null>(null);
  let loadingMore = $state(false);
  let exhausted = $state(false);
  const now = new Date();

  onMount(() => {
    void accounts.load();
    void log.load();
  });

  const entries = $derived([...(log.value?.entries ?? []), ...more]);
  $effect(() => {
    if (log.value) exhausted = log.value.entries.length < PAGE;
  });

  function filter(): void {
    more = [];
    moreFail = null;
    void log.load();
  }

  async function older(): Promise<void> {
    const last = entries[entries.length - 1];
    if (loadingMore || last === undefined) return;
    loadingMore = true;
    const outcome = await attempt(ctx.state, () =>
      ctx.api.audit({ account: account || undefined, before: last.seq, limit: PAGE }),
    );
    loadingMore = false;
    if (!outcome.done) {
      moreFail = outcome.failure;
      return;
    }
    more = [...more, ...outcome.value.entries];
    exhausted = outcome.value.entries.length < PAGE;
  }

  const names = $derived(
    new Map((accounts.value?.accounts ?? []).map((item) => [item.id, item.name] as const)),
  );
  const nameOf = (id: string): string | null => names.get(id) ?? null;

  /** The few details worth a word: the account it was about, a role change. */
  function details(entry: AuditEntry): string[] {
    const lines: string[] = [];
    if (entry.target && entry.target !== entry.actor && /^a[0-9a-f]+$/.test(entry.target)) {
      lines.push(
        format(lang, 'admin.audit.target', {
          name: nameOf(entry.target) ?? t(lang, 'admin.who.gone'),
        }),
      );
    }
    const from = entry.detail?.from;
    const to = entry.detail?.to;
    if (entry.event === 'role-change' && isRole(from) && isRole(to)) {
      lines.push(
        format(lang, 'admin.audit.role', { from: roleName(from, lang), to: roleName(to, lang) }),
      );
    }
    return lines;
  }

  const isRole = (value: string | undefined): value is 'viewer' | 'editor' | 'admin' =>
    value === 'viewer' || value === 'editor' || value === 'admin';
</script>

<h1 tabindex="-1">{t(lang, 'admin.audit.title')}</h1>
<p class="adm-lead">{t(lang, 'admin.audit.lead')}</p>

<div class="d-field">
  <label for="audit-account">{t(lang, 'admin.history.filter')}</label>
  <select id="audit-account" class="d-input" bind:value={account} onchange={filter}>
    <option value="">{t(lang, 'admin.history.everybody')}</option>
    {#each accounts.value?.accounts ?? [] as choice (choice.id)}
      <option value={choice.id}>{choice.name}</option>
    {/each}
    <option value="cli">{t(lang, 'admin.who.cli')}</option>
  </select>
</div>

{#if log.failure || log.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.audit.failed')}
    failure={log.failure}
    cancelled={log.cancelled}
    onretry={() => void log.load()}
    say={treeFailureText}
  />
{:else if log.value === null || log.loading}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else if entries.length === 0}
  <p>{t(lang, 'admin.audit.none')}</p>
{:else}
  <ul class="adm-list" data-audit>
    {#each entries as entry (entry.seq)}
      {@const outcome = auditOutcomeText(entry.outcome, lang)}
      <li class="adm-card" data-event={entry.event} data-outcome={entry.outcome}>
        <p class="event">{auditEventText(entry.event, lang)}</p>
        {#if outcome}<strong class="adm-tag">{outcome}</strong>{/if}
        <p>
          {format(lang, 'admin.audit.who', {
            who: auditActorText(entry, nameOf, lang),
          })}{#if entry.device}
            · {entry.device}{/if}
        </p>
        {#each details(entry) as line (line)}<p>{line}</p>{/each}
        <p class="adm-soft">{whenText(entry.time, lang, now)}</p>
      </li>
    {/each}
  </ul>
  {#if moreFail}<Problem {lang} failure={moreFail} say={treeFailureText} />{/if}
  {#if !exhausted}
    <div class="adm-actions">
      <button type="button" class="d-btn" disabled={loadingMore} onclick={() => void older()}>
        {t(lang, loadingMore ? 'common.loading' : 'admin.history.older')}
      </button>
    </div>
  {/if}
{/if}

<style>
  .event {
    font-weight: var(--font-weight-strong);
  }
</style>
