<script lang="ts">
  // "A családfa javítása" (/admin/repair): a tree in the "needs-admin" state
  // (docs/API.md, "A tree that needs an administrator"). The page says in
  // plain words what the server found (why the file is not accepted, and
  // the problems with the first people concerned), what "Javítás" will do
  // (keep a snapshot first; mend only what needs no guessing), runs it, and
  // shows the result. When the repair cannot make the tree valid, nothing
  // was written: the page says what is still wrong and points to the two
  // other ways out, restoring a kept state or loading a file.
  import { onMount, tick } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { t } from '../../lib/i18n';
  import { inApp } from '../../lib/links';
  import { failure, type Failure } from '../../lib/messages';
  import { Cancelled } from '../../lib/admin/admin.svelte';
  import type { Repaired, TreeProblem } from '../../lib/admin/api';
  import { Loaded, adminContext, treeState } from '../../lib/admin/context.svelte';
  import {
    loadProblemText,
    problemsOf,
    problemText,
    repairText,
    treeFailureText,
  } from '../../lib/admin/tree-words';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import CheckIcon from '../../components/icons/CheckIcon.svelte';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const status = new Loaded(ctx.state, () => ctx.api.status());
  onMount(() => void status.load());

  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let still = $state.raw<TreeProblem[]>([]);
  let repaired = $state.raw<Repaired | null>(null);

  const nameOf = (id: string) => ctx.personName(id);
  const tree = $derived(status.value?.tree);
  const needs = $derived(tree?.state === 'needs-admin');

  async function repair(): Promise<void> {
    if (busy) return;
    busy = true;
    fail = null;
    still = [];
    try {
      repaired = await ctx.state.run(() => ctx.api.repair());
      ctx.treeChanged(repaired.rev, treeState(repaired.state));
      await status.load();
      void tick().then(() => document.querySelector<HTMLElement>('[data-repaired]')?.focus());
    } catch (error) {
      if (!(error instanceof Cancelled)) {
        fail = failure(errorCode(error), error);
        still = problemsOf(error);
      }
    } finally {
      busy = false;
    }
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.repair.title')}</h1>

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
  {#if repaired}
    <div tabindex="-1" data-repaired={repaired.seq === 0 ? 'nothing' : 'done'}>
      <Done text={t(lang, repaired.seq === 0 ? 'admin.repair.nothing' : 'admin.repair.done')} />
    </div>
    {#if repaired.repairs.length > 0}
      <ul class="adm-facts" data-repairs>
        {#each repaired.repairs as item (item.stage + item.code)}
          <li data-repair={item.code}>{repairText(item, lang)}</li>
        {/each}
      </ul>
    {/if}
    {#if repaired.seq !== 0}<p>{t(lang, 'admin.repair.done.snapshot')}</p>{/if}
  {/if}

  {#if !needs}
    {#if !repaired}
      <p class="adm-lead" data-state="fine"><CheckIcon /> {t(lang, 'admin.repair.fine')}</p>
    {/if}
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn d-btn-primary"
        onclick={() => ctx.home()}
        data-action="open-tree"
      >
        <OpenIcon /><span>{t(lang, 'admin.import.openTree')}</span>
      </button>
    </div>
  {:else}
    <p class="adm-lead">{t(lang, 'admin.repair.lead')}</p>
    <section class="adm-section" aria-labelledby="repair-found" data-part="found">
      <h2 id="repair-found">{t(lang, 'admin.repair.found')}</h2>
      {#if tree?.loadProblem}
        <p data-load-problem={tree.loadProblem}>{loadProblemText(tree.loadProblem, lang)}</p>
      {/if}
      {#if tree && tree.problems.length > 0}
        <ul class="adm-facts" data-problems>
          {#each tree.problems as problem, i (i)}
            <li data-problem={problem.code}>{problemText(problem, lang, nameOf)}</li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="adm-section" aria-labelledby="repair-what" data-part="what">
      <h2 id="repair-what">{t(lang, 'admin.repair.what')}</h2>
      <ul class="adm-facts">
        <li>{t(lang, 'admin.repair.what.snapshot')}</li>
        <li>{t(lang, 'admin.repair.what.mends')}</li>
        <li>{t(lang, 'admin.repair.what.guess')}</li>
      </ul>
      {#if fail}
        <Problem {lang} failure={fail} say={treeFailureText} />
        {#if still.length > 0}
          <ul class="adm-facts" data-still>
            {#each still as problem, i (i)}
              <li data-problem={problem.code}>{problemText(problem, lang, nameOf)}</li>
            {/each}
          </ul>
        {/if}
      {/if}
      <div class="adm-actions">
        <button
          type="button"
          class="d-btn d-btn-primary"
          disabled={busy}
          onclick={() => void repair()}
          data-action="repair"
        >
          <CheckIcon /><span>{t(lang, busy ? 'admin.repair.busy' : 'admin.repair.button')}</span>
        </button>
      </div>
    </section>

    <section class="adm-section" aria-labelledby="repair-other">
      <h2 id="repair-other">{t(lang, 'admin.repair.other')}</h2>
      <p>{t(lang, 'admin.repair.other.lead')}</p>
      <div class="adm-actions">
        <a
          class="d-btn"
          href={ctx.href({ kind: 'snapshots' })}
          onclick={inApp(() => ctx.go({ kind: 'snapshots' }))}
        >
          <OpenIcon /><span>{t(lang, 'admin.snapshots.title')}</span>
        </a>
        <a
          class="d-btn"
          href={ctx.href({ kind: 'import' })}
          onclick={inApp(() => ctx.go({ kind: 'import' }))}
        >
          <OpenIcon /><span>{t(lang, 'admin.section.import')}</span>
        </a>
      </div>
    </section>
  {/if}
{/if}
