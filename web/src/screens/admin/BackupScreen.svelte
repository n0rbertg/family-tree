<script lang="ts">
  // "Biztonsági mentés" (/admin/backup): the last backup in natural words
  // (when, whether it worked, whether the copy reached the off-site storage,
  // or that none is set up yet), the overdue warning in the words of the
  // health rule, and the site's state from GET /api/admin/status: version,
  // how long it has been running, the tree, the account data, the disk.
  // There is no button to run a backup: the server has none; the host runs
  // it every night.
  import { onMount } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { Loaded, adminContext } from '../../lib/admin/context.svelte';
  import { alertText } from '../../lib/admin/words';
  import {
    backupLines,
    bytesText,
    durationText,
    loadProblemText,
    treeFailureText,
    whenText,
  } from '../../lib/admin/tree-words';
  import Problem from '../../components/admin/Problem.svelte';
  import AlertIcon from '../../components/icons/AlertIcon.svelte';
  import CheckIcon from '../../components/icons/CheckIcon.svelte';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const status = new Loaded(ctx.state, () => ctx.api.status());
  onMount(() => void status.load());

  const now = $derived(status.value?.now !== undefined ? new Date(status.value.now) : new Date());
  const uptime = $derived.by(() => {
    const value = status.value;
    if (!value?.started || !value.now) return null;
    return (new Date(value.now).getTime() - new Date(value.started).getTime()) / 1000;
  });
  const backupOk = $derived(
    status.value?.backup != null &&
      !status.value.backup.overdue &&
      status.value.backup.last?.outcome !== 'failed' &&
      status.value.backup.lastOk !== undefined,
  );
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.backup')}</h1>
<p class="adm-lead">{t(lang, 'admin.backup.lead')}</p>

{#if status.failure || status.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.alerts.failed')}
    failure={status.failure}
    cancelled={status.cancelled}
    onretry={() => void status.load()}
    say={treeFailureText}
  />
{:else if status.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  {@const s = status.value}
  <section class="adm-section" aria-labelledby="backup-title" data-part="backup">
    <h2 id="backup-title">{t(lang, 'admin.backup.title')}</h2>
    <p class="verdict" data-backup={backupOk ? 'ok' : 'attention'}>
      {#if backupOk}<CheckIcon />{:else}<AlertIcon />{/if}
      <span>
        {t(lang, backupOk ? 'admin.backup.verdict.ok' : 'admin.backup.verdict.attention')}
      </span>
    </p>
    <ul class="adm-facts" data-backup-lines>
      {#each backupLines(s.backup, lang, now) as line (line)}
        <li>{line}</li>
      {/each}
      {#if s.backup?.lastBundle}
        <li data-bundle>
          {format(lang, 'admin.backup.bundle', {
            when: whenText(s.backup.lastBundle.time, lang, now),
            files: s.backup.lastBundle.files,
            size: bytesText(s.backup.lastBundle.bytes, lang),
          })}
        </li>
      {/if}
    </ul>
    <p class="adm-soft">{t(lang, 'admin.backup.how')}</p>
  </section>

  <section class="adm-section" aria-labelledby="site-title" data-part="site">
    <h2 id="site-title">{t(lang, 'admin.site.title')}</h2>
    {#if s.alerts.length === 0}
      <p data-alerts="none">{t(lang, 'admin.alerts.none')}</p>
    {:else}
      <ul class="adm-list">
        {#each s.alerts as code (code)}
          <li class="d-message" data-kind="error" data-alert={code}>
            <span class="d-message-text"><AlertIcon /><span>{alertText(code, lang)}</span></span>
          </li>
        {/each}
      </ul>
    {/if}
    <ul class="adm-facts" data-site>
      {#if s.version}
        <li data-fact="version">{format(lang, 'admin.site.version', { version: s.version })}</li>
      {/if}
      {#if uptime !== null}
        <li data-fact="uptime">
          {format(lang, 'admin.site.uptime', {
            duration: durationText(uptime, lang),
            when: whenText(s.started!, lang, now),
          })}
        </li>
      {/if}
      {#if s.tree}
        <li data-fact="tree" data-state={s.tree.state}>
          {#if s.tree.state === 'needs-admin'}
            {t(lang, 'admin.site.tree.needsAdmin')}
            {loadProblemText(s.tree.loadProblem, lang)}
          {:else if s.tree.state === 'empty'}
            {t(lang, 'admin.site.tree.empty')}
          {:else}
            {format(lang, 'admin.site.tree.ready', {
              people: s.tree.people,
              families: s.tree.families,
            })}
          {/if}
        </li>
        {#if s.tree.journalBadLines > 0 || s.tree.journalSetAside > 0}
          <li>
            {format(lang, 'admin.site.journal', {
              lines: s.tree.journalBadLines,
              files: s.tree.journalSetAside,
            })}
          </li>
        {/if}
        {#if s.tree.pendingMedia > 0}
          <li>{format(lang, 'admin.site.pendingMedia', { n: s.tree.pendingMedia })}</li>
        {/if}
        {#if s.tree.snapshotsDropped > 0}
          <li>{format(lang, 'admin.site.snapshotsDropped', { n: s.tree.snapshotsDropped })}</li>
        {/if}
      {/if}
      {#if s.accounts}
        <li data-fact="accounts">
          {t(
            lang,
            s.accounts.unavailable
              ? 'admin.site.accounts.unavailable'
              : s.accounts.damaged.length > 0 || s.accounts.dropped > 0
                ? 'admin.site.accounts.damaged'
                : 'admin.site.accounts.ok',
          )}
        </li>
        {#if s.accounts.unsaved || s.accounts.auditPending > 0}
          <li>{t(lang, 'admin.alert.not-saved')}</li>
        {/if}
        {#if s.accounts.saveErrors > 0 || s.accounts.auditErrors > 0}
          <li>
            {format(lang, 'admin.site.writeErrors', {
              n: s.accounts.saveErrors + s.accounts.auditErrors,
            })}
          </li>
        {/if}
      {/if}
      <li data-fact="storage">
        {t(lang, s.storageFull ? 'admin.alert.storage-full' : 'admin.site.storage.ok')}
      </li>
    </ul>
    <div class="adm-actions">
      {#if s.tree?.state === 'needs-admin'}
        <a
          class="d-btn d-btn-primary"
          href={ctx.href({ kind: 'repair' })}
          onclick={inApp(() => ctx.go({ kind: 'repair' }))}
          data-link="repair"
        >
          <OpenIcon /><span>{t(lang, 'admin.repair.open')}</span>
        </a>
      {/if}
      <a
        class="d-btn"
        href={ctx.href({ kind: 'storage' })}
        onclick={inApp(() => ctx.go({ kind: 'storage' }))}
      >
        <OpenIcon /><span>{t(lang, 'admin.section.storage')}</span>
      </a>
    </div>
  </section>
{/if}

<style>
  .verdict {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: var(--text-lead);
    font-weight: var(--font-weight-strong);
  }
</style>
