<script lang="ts">
  // "Importálás és exportálás" (/admin/import).
  //
  // Export: two downloads, the tree as one GEDCOM file and the tree with its
  // photos as a ZIP (components/admin/DownloadLink.svelte says how a
  // download works here).
  //
  // Import, in the two steps of the API (docs/API.md, "Import"):
  //   1. a .ged or .zip is chosen; its kind is read from its first bytes and
  //      its size checked against the server's limits before anything is
  //      sent; "Elemzés" sends it, with the progress in words, and the
  //      server's analysis comes back as plain sentences (people, families,
  //      photos, what it mends, warnings, what it would replace). Nothing
  //      has changed yet.
  //   2. "Betöltés" asks once more, naming what will be replaced and that a
  //      snapshot is kept (and where to find it); "Igen, betöltöm" carries it
  //      out. "Mégse" drops the analysed import on the server.
  // Afterwards the page's copy of the tree is fetched again, and the step
  // can be taken back here at once ("Vissza a betöltés előtti állapotra").
  //
  // A confirmation whose answer was lost (the connection broke, the site
  // restarted) may have replaced the tree all the same. Before "Betöltés" is
  // offered again the page looks in the history for an import of this
  // administrator made after the analysis: found, the screen is the done
  // one, with that import's snapshot to go back to; not found, the import is
  // offered again; not known (the history cannot be read), nothing but "Megnézem,
  // megtörtént-e" is offered. A file is never loaded twice by a second press.
  //
  // The file's name is shown on this screen only: it is never sent.
  import { tick } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { failure, type Failure } from '../../lib/messages';
  import { Cancelled } from '../../lib/admin/admin.svelte';
  import type { HistoryEntry, ImportPlan, Replaced, TreeProblem } from '../../lib/admin/api';
  import { adminContext, treeState } from '../../lib/admin/context.svelte';
  import {
    checkSize,
    importKind,
    MAX_GEDCOM,
    MAX_ZIP,
    xhrImport,
    type ImportKind,
    type ImportProgress,
    type TooBig,
  } from '../../lib/admin/importer';
  import {
    bytesText,
    momentText,
    problemsOf,
    problemText,
    repairText,
    sourceText,
    treeFailureText,
  } from '../../lib/admin/tree-words';
  import Confirm from '../../components/admin/Confirm.svelte';
  import DownloadLink from '../../components/admin/DownloadLink.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import OpenIcon from '../../components/icons/OpenIcon.svelte';
  import TreeIcon from '../../components/icons/TreeIcon.svelte';
  import UndoIcon from '../../components/icons/UndoIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const send = xhrImport();

  type Stage = 'choose' | 'sending' | 'analysed' | 'confirming' | 'done';
  let stage = $state<Stage>('choose');
  let input: HTMLInputElement | undefined = $state();
  let file = $state.raw<File | null>(null);
  let kind = $state<ImportKind | null>(null);
  let refused = $state<TooBig | 'unreadable' | null>(null);
  let progress = $state<ImportProgress | null>(null);
  let plan = $state.raw<ImportPlan | null>(null);
  let fail = $state<Failure | null>(null);
  let problems = $state.raw<TreeProblem[]>([]);
  let asking = $state<'confirm' | 'undo' | null>(null);
  let done = $state.raw<Replaced | null>(null);
  let undone = $state.raw<Replaced | null>(null);
  let cancelled = $state(false);
  let busy = $state(false);
  /** A confirmation of this plan went out and its answer was lost. */
  let sentBefore = false;
  /** Whether that load happened is not known: nothing is loaded before it is. */
  let unsure = $state(false);
  /** The load was found in the history after its answer was lost. */
  let foundLater = $state(false);
  const now = new Date();

  /** Runs an action through the password prompt; null when it did not go through (fail says why). */
  async function run<T>(action: () => Promise<T>): Promise<T | null> {
    fail = null;
    problems = [];
    try {
      return await ctx.state.run(action);
    } catch (error) {
      if (!(error instanceof Cancelled)) {
        fail = failure(errorCode(error), error);
        problems = problemsOf(error);
      }
      return null;
    }
  }

  function focus(selector: string): void {
    void tick().then(() => document.querySelector<HTMLElement>(selector)?.focus());
  }

  async function chosen(): Promise<void> {
    const picked = input?.files?.[0] ?? null;
    if (input) input.value = '';
    if (picked === null) return;
    file = picked;
    plan = null;
    fail = null;
    problems = [];
    cancelled = false;
    try {
      kind = importKind(new Uint8Array(await picked.slice(0, 4).arrayBuffer()));
      refused = checkSize(kind, picked.size);
    } catch {
      kind = null;
      refused = 'unreadable';
    }
    focus('[data-chosen]');
  }

  async function analyse(): Promise<void> {
    if (busy || file === null || kind === null || refused !== null) return;
    busy = true;
    stage = 'sending';
    cancelled = false;
    const body = file;
    const as = kind;
    const answer = await run(
      () =>
        send(body, as, (now) => {
          progress = now;
        }).answer,
    );
    busy = false;
    progress = null;
    if (answer === null) {
      stage = 'choose';
      return;
    }
    plan = answer;
    sentBefore = false;
    unsure = false;
    stage = 'analysed';
    focus('#import-plan-title');
  }

  /** Codes after which a confirmation may have gone through all the same. */
  const LOST = new Set(['network', 'unavailable', 'internal']);

  async function confirm(): Promise<void> {
    if (busy || plan === null || unsure) return;
    busy = true;
    stage = 'confirming';
    const token = plan.token;
    const answer = await run(() => ctx.api.confirmImport(token));
    asking = null;
    if (answer === null) {
      const lostNow = fail !== null && LOST.has(fail.code);
      if (lostNow || (sentBefore && fail?.code === 'import-token')) {
        sentBefore = true;
        await lookForLoad();
      }
      busy = false;
      if (stage === 'confirming') stage = 'analysed';
      return;
    }
    busy = false;
    finished(answer, false);
  }

  function finished(answer: Replaced, later: boolean): void {
    done = answer;
    foundLater = later;
    plan = null;
    file = null;
    unsure = false;
    sentBefore = false;
    fail = null;
    stage = 'done';
    ctx.treeChanged(answer.rev, treeState(answer.state));
    focus('[data-import-done]');
  }

  /**
   * After a lost answer: did the load happen? An import of this
   * administrator in the history, newer than the tree that was analysed.
   */
  async function lookForLoad(): Promise<void> {
    const analysed = plan;
    if (analysed === null) return;
    const before = fail;
    let entries: HistoryEntry[];
    try {
      entries = (
        await ctx.state.run(() => ctx.api.history({ account: ctx.me.account.id, limit: 20 }))
      ).entries;
    } catch (error) {
      if (!(error instanceof Cancelled)) errorCode(error);
      unsure = true;
      fail = before;
      return;
    }
    const load = entries.find(
      (entry) =>
        entry.kind === 'import' &&
        entry.rev > analysed.replaces.rev &&
        typeof entry.snapshot === 'string' &&
        entry.snapshot !== '',
    );
    if (load !== undefined) {
      const state = await ctx.api.status().then(
        (status) => status.tree?.state ?? '',
        () => '',
      );
      finished(
        {
          rev: load.rev,
          seq: load.seq,
          snapshot: load.snapshot ?? '',
          state,
          people: analysed.people,
          families: analysed.families,
        },
        true,
      );
      return;
    }
    // Not loaded: it may be offered again (a token that is no longer good
    // says so in its own words).
    unsure = false;
    fail = before;
  }

  async function check(): Promise<void> {
    if (busy) return;
    busy = true;
    await lookForLoad();
    busy = false;
  }

  async function cancel(): Promise<void> {
    if (busy) return;
    const token = plan?.token;
    if (token !== undefined) {
      busy = true;
      const answer = await run(() => ctx.api.cancelImport(token));
      busy = false;
      // A token that is no longer good is gone anyway: nothing waits.
      if (answer === null && fail?.code !== 'import-token') return;
      fail = null;
    }
    plan = null;
    file = null;
    kind = null;
    refused = null;
    stage = 'choose';
    cancelled = true;
    focus('[data-action="choose"]');
  }

  async function undo(): Promise<void> {
    if (busy || done === null) return;
    busy = true;
    const snapshot = done.snapshot;
    const answer = await run(() => ctx.api.restore(snapshot));
    busy = false;
    asking = null;
    if (answer === null) return;
    undone = answer;
    ctx.treeChanged(answer.rev, treeState(answer.state));
    focus('[data-import-undone]');
  }

  const percent = $derived(
    progress?.phase === 'sending' && progress.total > 0
      ? Math.floor((progress.sent / progress.total) * 100)
      : null,
  );
  const progressText = $derived.by(() => {
    if (stage === 'confirming') return t(lang, 'admin.import.confirming');
    if (progress === null) return '';
    return progress.phase === 'sending'
      ? format(lang, 'admin.import.sending', { n: percent ?? 0 })
      : t(lang, 'admin.import.reading');
  });

  const refusedText = $derived.by(() => {
    if (refused === null || file === null) return '';
    if (refused === 'unreadable') return t(lang, 'admin.import.error.unreadable');
    if (refused.code === 'empty') return t(lang, 'admin.import.error.empty');
    return format(
      lang,
      refused.kind === 'zip'
        ? 'admin.import.error.zipTooLarge'
        : 'admin.import.error.gedcomTooLarge',
      { size: bytesText(file.size, lang), max: bytesText(refused.max, lang) },
    );
  });

  /** What the failure says, with the import's own word for a stale tree. */
  function say(fail: Failure): string {
    if (fail.code === 'stale-revision') return t(lang, 'admin.import.error.stale');
    if (unsure && LOST.has(fail.code)) return t(lang, 'admin.import.error.lost');
    if (fail.code === 'import-token' && sentBefore) {
      return t(lang, 'admin.import.error.tokenAfterLoss');
    }
    return treeFailureText(lang, fail);
  }

  const others = $derived(plan ? Object.values(plan.other).reduce((sum, n) => sum + n, 0) : 0);
  const conversions = $derived(plan ? plan.repairs.filter((repair) => repair.info) : []);
  const mended = $derived(plan ? plan.repairs.filter((repair) => !repair.info) : []);
  const replacing = $derived(plan !== null && plan.replaces.people + plan.replaces.families > 0);
  const confirmLines = $derived.by(() => {
    if (plan === null) return [];
    return [
      replacing
        ? format(lang, 'admin.import.confirm.replaces', {
            people: plan.replaces.people,
            families: plan.replaces.families,
          })
        : t(lang, 'admin.import.confirm.empty'),
      t(lang, 'admin.import.confirm.snapshot'),
    ];
  });
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.import')}</h1>

<section class="adm-section" aria-labelledby="export-title" data-part="export">
  <h2 id="export-title">{t(lang, 'admin.export.title')}</h2>
  <p>{t(lang, 'admin.export.lead')}</p>
  <div class="download">
    <DownloadLink
      href="/api/admin/export?format=ged"
      label={t(lang, 'admin.export.ged')}
      describedby="export-ged-hint"
      action="export-ged"
    />
    <p id="export-ged-hint" class="adm-soft">{t(lang, 'admin.export.ged.hint')}</p>
  </div>
  <div class="download">
    <DownloadLink
      href="/api/admin/export?format=zip"
      label={t(lang, 'admin.export.zip')}
      describedby="export-zip-hint"
      action="export-zip"
    />
    <p id="export-zip-hint" class="adm-soft">{t(lang, 'admin.export.zip.hint')}</p>
  </div>
</section>

<section class="adm-section" aria-labelledby="import-title" data-part="import" data-stage={stage}>
  <h2 id="import-title">{t(lang, 'admin.import.title')}</h2>
  <p>{t(lang, 'admin.import.lead')}</p>
  <p class="adm-soft">
    {format(lang, 'admin.import.limits', {
      gedcom: bytesText(MAX_GEDCOM, lang),
      zip: bytesText(MAX_ZIP, lang),
    })}
  </p>

  <input
    bind:this={input}
    type="file"
    accept=".ged,.gedcom,.zip,application/zip,application/x-gedcom"
    hidden
    onchange={() => void chosen()}
    data-input="import"
  />

  {#if stage === 'done' && done}
    {#if undone}
      <div tabindex="-1" data-import-undone>
        <Done text={format(lang, 'admin.import.undone', { people: undone.people })} />
      </div>
    {:else}
      <div tabindex="-1" data-import-done>
        <Done
          text={format(lang, 'admin.import.done', {
            people: done.people,
            families: done.families,
          })}
        />
      </div>
      {#if foundLater}<p data-found-later>{t(lang, 'admin.import.done.lost')}</p>{/if}
      <p>{t(lang, 'admin.import.done.undo')}</p>
      {#if asking === 'undo'}
        <Confirm
          {lang}
          question={t(lang, 'admin.import.undo.question')}
          lines={[t(lang, 'admin.import.undo.lines')]}
          confirm={t(lang, 'admin.import.undo.confirm')}
          {busy}
          onconfirm={() => void undo()}
          oncancel={() => (asking = null)}
          trigger="undo-import"
        />
      {/if}
    {/if}
    {#if fail}<Problem {lang} failure={fail} say={(l, f) => treeFailureText(l, f)} />{/if}
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn d-btn-primary"
        onclick={() => ctx.home()}
        data-action="open-tree"
      >
        <TreeIcon /><span>{t(lang, 'admin.import.openTree')}</span>
      </button>
      {#if !undone && asking === null}
        <button
          type="button"
          class="d-btn"
          onclick={() => (asking = 'undo')}
          data-action="undo-import"
        >
          <UndoIcon /><span>{t(lang, 'admin.import.undo')}</span>
        </button>
      {/if}
    </div>
  {:else if stage === 'analysed' || stage === 'confirming'}
    {#if plan}
      <div class="plan" data-plan>
        <h3 id="import-plan-title" tabindex="-1">{t(lang, 'admin.import.plan.title')}</h3>
        <ul class="adm-facts">
          <li data-fact="format">
            {format(
              lang,
              plan.format === 'zip' ? 'admin.import.plan.zip' : 'admin.import.plan.gedcom',
              { size: bytesText(plan.size, lang) },
            )}
            {#if plan.charset}
              {format(lang, 'admin.import.plan.charset', { charset: plan.charset })}
            {/if}
          </li>
          <li data-fact="source">{sourceText(plan.source, lang)}</li>
          <li data-fact="people">
            {format(lang, 'admin.import.plan.people', {
              people: plan.people,
              families: plan.families,
            })}
          </li>
          {#if others > 0}
            <li data-fact="other">{format(lang, 'admin.import.plan.other', { n: others })}</li>
          {/if}
          {#if plan.photos.referenced === 0}
            <li data-fact="photos">{t(lang, 'admin.import.photos.none')}</li>
          {:else}
            <li data-fact="photos">
              {format(lang, 'admin.import.photos.referenced', { n: plan.photos.referenced })}
              {#if plan.photos.inFile > 0}
                {format(lang, 'admin.import.photos.inFile', { n: plan.photos.inFile })}
              {/if}
              {#if plan.photos.stored > 0}
                {format(lang, 'admin.import.photos.stored', { n: plan.photos.stored })}
              {/if}
              {#if plan.photos.missing > 0}
                {format(lang, 'admin.import.photos.missing', { n: plan.photos.missing })}
              {/if}
            </li>
          {/if}
        </ul>

        <h3>{t(lang, 'admin.import.repairs.title')}</h3>
        {#if plan.repairs.length === 0}
          <p data-repairs="none">{t(lang, 'admin.import.repairs.none')}</p>
        {:else}
          <ul class="adm-facts" data-repairs>
            {#each mended as repair (repair.stage + repair.code)}
              <li data-repair={repair.code}>{repairText(repair, lang)}</li>
            {/each}
            {#each conversions as repair (repair.stage + repair.code)}
              <li class="adm-soft" data-repair={repair.code}>{repairText(repair, lang)}</li>
            {/each}
          </ul>
        {/if}

        {#if plan.warnings.length > 0}
          <h3>{t(lang, 'admin.import.warnings.title')}</h3>
          <ul class="adm-facts" data-warnings>
            {#each plan.warnings as warning, i (i)}
              <li data-warning={warning.code}>{problemText(warning, lang)}</li>
            {/each}
          </ul>
        {/if}

        <h3>{t(lang, 'admin.import.what.title')}</h3>
        <p data-replaces={replacing}>
          {replacing
            ? format(lang, 'admin.import.replaces', {
                people: plan.replaces.people,
                families: plan.replaces.families,
              })
            : t(lang, 'admin.import.replaces.empty')}
        </p>
        <p>{t(lang, 'admin.import.accounts')}</p>
        <p class="adm-soft">
          {format(lang, 'admin.import.expires', { when: momentText(plan.expires, lang, now) })}
        </p>
      </div>
      {#if stage === 'confirming'}
        <p role="status" class="progress-words" data-progress="confirming">{progressText}</p>
        <progress aria-label={progressText}></progress>
      {:else if asking === 'confirm'}
        <Confirm
          {lang}
          question={t(lang, 'admin.import.confirm.question')}
          lines={confirmLines}
          confirm={t(lang, 'admin.import.confirm.button')}
          {busy}
          onconfirm={() => void confirm()}
          oncancel={() => (asking = null)}
          trigger="load"
        />
      {/if}
      {#if fail}
        <Problem {lang} failure={fail} say={(_, f) => say(f)} />
        {#if unsure}
          <div class="adm-actions">
            <button
              type="button"
              class="d-btn d-btn-primary"
              disabled={busy}
              onclick={() => void check()}
              data-action="check-import"
            >
              {t(lang, 'admin.import.check')}
            </button>
          </div>
        {:else if fail.code === 'stale-revision' || fail.code === 'import-token'}
          <div class="adm-actions">
            <button
              type="button"
              class="d-btn d-btn-primary"
              onclick={() => void analyse()}
              data-action="analyse"
            >
              {t(lang, 'admin.import.again')}
            </button>
          </div>
        {/if}
      {/if}
      {#if stage === 'analysed' && asking === null && !unsure && !(fail && (fail.code === 'stale-revision' || fail.code === 'import-token'))}
        <div class="adm-actions">
          <button
            type="button"
            class="d-btn d-btn-primary"
            disabled={busy}
            onclick={() => {
              asking = 'confirm';
              fail = null;
            }}
            data-action="load"
          >
            {t(lang, 'admin.import.load')}
          </button>
          <button
            type="button"
            class="d-btn d-btn-quiet"
            disabled={busy}
            onclick={() => void cancel()}
            data-action="cancel-import"
          >
            {t(lang, 'common.cancel')}
          </button>
        </div>
      {:else if stage === 'analysed' && fail && !unsure}
        <div class="adm-actions">
          <button
            type="button"
            class="d-btn d-btn-quiet"
            disabled={busy}
            onclick={() => void cancel()}
            data-action="cancel-import"
          >
            {t(lang, 'common.cancel')}
          </button>
        </div>
      {/if}
    {/if}
  {:else}
    {#if cancelled}
      <Done text={t(lang, 'admin.import.cancelled')} />
    {/if}
    {#if file}
      <p tabindex="-1" data-chosen>
        {format(lang, 'admin.import.chosen', { name: file.name, size: bytesText(file.size, lang) })}
      </p>
    {/if}
    {#if refusedText}
      <p class="adm-error" role="alert" data-refused>{refusedText}</p>
    {/if}
    {#if stage === 'sending'}
      <div class="status" aria-live="polite" data-progress={progress?.phase ?? 'sending'}>
        <p class="progress-words">{progressText}</p>
        {#if percent !== null}
          <progress max="100" value={percent} aria-label={progressText}></progress>
        {:else}
          <progress aria-label={progressText}></progress>
        {/if}
      </div>
    {/if}
    {#if fail}
      <Problem {lang} failure={fail} say={(_, f) => say(f)} />
      {#if problems.length > 0}
        <h3>{t(lang, 'admin.import.problems.title')}</h3>
        <ul class="adm-facts" data-problems>
          {#each problems as problem, i (i)}
            <li data-problem={problem.code}>{problemText(problem, lang)}</li>
          {/each}
        </ul>
      {/if}
    {/if}
    <div class="adm-actions">
      {#if file && refused === null && kind !== null}
        <button
          type="button"
          class="d-btn d-btn-primary"
          disabled={busy}
          onclick={() => void analyse()}
          data-action="analyse"
        >
          <OpenIcon /><span>{t(lang, fail ? 'common.retry' : 'admin.import.analyse')}</span>
        </button>
      {/if}
      <button
        type="button"
        class="d-btn"
        disabled={busy}
        onclick={() => input?.click()}
        data-action="choose"
      >
        <span>{t(lang, file ? 'admin.import.chooseOther' : 'admin.import.choose')}</span>
      </button>
    </div>
  {/if}
</section>

<style>
  .download {
    display: grid;
    gap: var(--space-1);
    justify-items: start;
  }

  .plan {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-3) var(--space-4);
    border: var(--border-width-rule) solid var(--color-border);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
  }

  .status {
    display: grid;
    gap: var(--space-2);
  }

  .progress-words {
    font-weight: var(--font-weight-strong);
  }

  progress {
    width: 100%;
    height: 1rem;
    accent-color: var(--color-action);
  }
</style>
