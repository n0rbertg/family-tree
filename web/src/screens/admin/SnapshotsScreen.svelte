<script lang="ts">
  // "Mentett állapotok" (/admin/history/snapshots): the states of the tree
  // the site keeps (one a day, and one before every import, restore, revert
  // and repair), newest first, each with its date, its cause and its size;
  // a download of its tree file, and "Visszaállítás erre az állapotra".
  //
  // Restoring asks firmly: it says that the tree becomes what it was then,
  // that whatever changed since disappears from the tree (the history keeps
  // it), and that the state before the restore is kept too, so that the
  // restore itself can be taken back; and it needs a box ticked to say so
  // before the button works.
  import { onMount, tick } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { failure, type Failure } from '../../lib/messages';
  import { Cancelled } from '../../lib/admin/admin.svelte';
  import type { Replaced, SnapshotInfo } from '../../lib/admin/api';
  import { Loaded, adminContext, treeState } from '../../lib/admin/context.svelte';
  import {
    bytesText,
    momentText,
    snapshotCause,
    treeFailureText,
    whenText,
  } from '../../lib/admin/tree-words';
  import DownloadLink from '../../components/admin/DownloadLink.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import UndoIcon from '../../components/icons/UndoIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const list = new Loaded(ctx.state, () => ctx.api.snapshots());
  onMount(() => void list.load());

  let asking = $state<string | null>(null);
  let understood = $state(false);
  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let restored = $state.raw<{ answer: Replaced; from: SnapshotInfo } | null>(null);
  let taken = $state(false);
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

  function ask(name: string): void {
    asking = name;
    understood = false;
    fail = null;
    restored = null;
    taken = false;
    void tick().then(() =>
      document.querySelector<HTMLElement>('[data-confirm] [tabindex]')?.focus(),
    );
  }

  /** Mégse: the question goes, and the focus goes back to the button that asked it. */
  function cancel(name: string): void {
    asking = null;
    void tick().then(() =>
      document
        .querySelector<HTMLElement>(`[data-snapshot="${CSS.escape(name)}"] [data-action="restore"]`)
        ?.focus(),
    );
  }

  async function restore(snapshot: SnapshotInfo): Promise<void> {
    if (busy || !understood) return;
    busy = true;
    const answer = await run(() => ctx.api.restore(snapshot.name));
    busy = false;
    if (answer === null) return;
    asking = null;
    restored = { answer, from: snapshot };
    ctx.treeChanged(answer.rev, treeState(answer.state));
    await list.load();
    void tick().then(() => document.querySelector<HTMLElement>('[data-restored]')?.focus());
  }

  async function takeNow(): Promise<void> {
    if (busy) return;
    busy = true;
    restored = null;
    const answer = await run(() => ctx.api.takeSnapshot());
    busy = false;
    if (answer === null) return;
    taken = true;
    await list.load();
  }

  const snapshotLabel = (snapshot: SnapshotInfo): string =>
    `${momentText(snapshot.time, lang, now)} – ${snapshotCause(snapshot, lang)}`;
</script>

<h1 tabindex="-1">{t(lang, 'admin.snapshots.title')}</h1>
<p class="adm-lead">{t(lang, 'admin.snapshots.lead')}</p>

{#if restored}
  <div tabindex="-1" data-restored>
    <Done
      text={format(lang, 'admin.snapshots.restored', {
        when: momentText(restored.from.time, lang, now),
        people: restored.answer.people,
      })}
    />
  </div>
  <p>{t(lang, 'admin.snapshots.restored.undo')}</p>
{/if}
{#if taken}<Done text={t(lang, 'admin.snapshots.taken')} />{/if}
{#if fail && asking === null}<Problem {lang} failure={fail} say={treeFailureText} />{/if}

<div class="adm-actions">
  <button
    type="button"
    class="d-btn"
    disabled={busy}
    onclick={() => void takeNow()}
    data-action="take"
  >
    {t(lang, 'admin.snapshots.take')}
  </button>
</div>

{#if list.failure || list.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.snapshots.failed')}
    failure={list.failure}
    cancelled={list.cancelled}
    onretry={() => void list.load()}
    say={treeFailureText}
  />
{:else if list.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else if list.value.snapshots.length === 0}
  <p data-snapshots="none">{t(lang, 'admin.snapshots.none')}</p>
{:else}
  <ul class="adm-list" data-snapshots>
    {#each list.value.snapshots as snapshot (snapshot.name)}
      <li
        class="adm-card"
        data-snapshot={snapshot.name}
        data-kind={snapshot.kind}
        data-reason={snapshot.reason ?? ''}
      >
        <h2 class="when" id="snap-{snapshot.name.slice(0, 19)}">
          {momentText(snapshot.time, lang, now)}
        </h2>
        <p>{snapshotCause(snapshot, lang)}</p>
        <p class="adm-soft">
          {format(lang, 'admin.snapshots.size', {
            size: bytesText(snapshot.size, lang),
            ago: whenText(snapshot.time, lang, now),
          })}
        </p>
        {#if asking === snapshot.name}
          <div class="adm-confirm" data-confirm>
            <p tabindex="-1">
              {format(lang, 'admin.snapshots.confirm.question', {
                when: momentText(snapshot.time, lang, now),
              })}
            </p>
            <p>{t(lang, 'admin.snapshots.confirm.since')}</p>
            <p>{t(lang, 'admin.snapshots.confirm.history')}</p>
            <p>{t(lang, 'admin.snapshots.confirm.before')}</p>
            <label class="d-option">
              <input type="checkbox" bind:checked={understood} data-field="understood" />
              <span>{t(lang, 'admin.snapshots.confirm.understood')}</span>
            </label>
            {#if fail}<Problem {lang} failure={fail} say={treeFailureText} />{/if}
            <div class="adm-actions">
              <button type="button" class="d-btn" onclick={() => cancel(snapshot.name)}>
                {t(lang, 'common.cancel')}
              </button>
              <button
                type="button"
                class="d-btn d-btn-danger"
                disabled={busy || !understood}
                onclick={() => void restore(snapshot)}
                data-action="confirm"
              >
                <UndoIcon /><span>{t(lang, 'admin.snapshots.restore')}</span>
              </button>
            </div>
          </div>
        {:else}
          <div class="adm-actions">
            <button
              type="button"
              class="d-btn"
              disabled={busy}
              onclick={() => ask(snapshot.name)}
              aria-label={`${t(lang, 'admin.snapshots.restore')}: ${snapshotLabel(snapshot)}`}
              data-action="restore"
            >
              <UndoIcon /><span>{t(lang, 'admin.snapshots.restore')}</span>
            </button>
            <DownloadLink
              href="/api/admin/snapshots/{encodeURIComponent(snapshot.name)}"
              label={t(lang, 'admin.snapshots.download')}
              describedby="snap-{snapshot.name.slice(0, 19)}"
              action="download"
            />
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .when {
    font-size: var(--text-subheading);
  }
</style>
