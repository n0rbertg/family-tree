<script lang="ts">
  // "Tárhely" (/admin/storage): how much of the site's storage is used, as
  // a labelled bar with the numbers written out (never colour alone), then
  // by kind (photos, trash, kept states, …) as the server reports it, the
  // free space of the server's disk, and the counts. "Feltöltött, de sehova
  // be nem tett fényképek a lomtárba" moves uploads nobody was given to the
  // trash at once (docs/API.md, `POST /api/admin/media/sweep`), from where
  // they can still be given back or deleted for good.
  import { onMount } from 'svelte';
  import { format, t } from '../../lib/i18n';
  import type { Failure } from '../../lib/messages';
  import { Loaded, adminContext, attempt } from '../../lib/admin/context.svelte';
  import {
    bytesText,
    FOLDERS,
    folderName,
    photosText,
    treeFailureText,
    usageText,
  } from '../../lib/admin/tree-words';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const storage = new Loaded(ctx.state, () => ctx.api.storage());
  onMount(() => void storage.load());

  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let swept = $state<{ trashed: number; pending: number } | null>(null);

  async function sweep(): Promise<void> {
    if (busy) return;
    busy = true;
    fail = null;
    swept = null;
    const outcome = await attempt(ctx.state, () => ctx.api.sweep());
    busy = false;
    if (!outcome.done) {
      fail = outcome.failure;
      return;
    }
    swept = { trashed: outcome.value.trashed.length, pending: outcome.value.pending };
    await storage.load();
  }

  const percent = (used: number, cap: number): number =>
    cap > 0 ? Math.min(100, Math.round((used / cap) * 100)) : 0;

  /** The folders in a fixed order, then any the page does not know, by name. */
  const folders = $derived.by(() => {
    const all = storage.value?.folders ?? {};
    const known = FOLDERS.filter((name) => all[name] !== undefined);
    const others = Object.keys(all)
      .filter((name) => !(FOLDERS as readonly string[]).includes(name))
      .sort();
    return [...known, ...others].map((name) => ({ name, ...all[name]! }));
  });
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.storage')}</h1>
<p class="adm-lead">{t(lang, 'admin.storage.lead')}</p>

{#if storage.failure || storage.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.storage.failed')}
    failure={storage.failure}
    cancelled={storage.cancelled}
    onretry={() => void storage.load()}
    say={treeFailureText}
  />
{:else if storage.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else}
  {@const s = storage.value}
  <section class="adm-section" aria-labelledby="storage-total" data-part="total">
    <h2 id="storage-total">{t(lang, 'admin.storage.total')}</h2>
    <p class="big" id="storage-total-words" data-used={s.used} data-quota={s.quota}>
      {usageText(s.used, s.quota, lang)}
    </p>
    <progress
      max="100"
      value={percent(s.used, s.quota)}
      aria-labelledby="storage-total"
      aria-describedby="storage-total-words"
    ></progress>
    {#if s.diskFree >= 0}
      <p data-disk-free={s.diskFree}>
        {format(lang, 'admin.storage.disk', {
          free: bytesText(s.diskFree, lang),
          floor: bytesText(s.minFree, lang),
        })}
      </p>
      {#if s.diskFree < s.minFree}
        <p class="adm-error" role="alert">{t(lang, 'admin.alert.storage-full')}</p>
      {/if}
    {:else}
      <p>{t(lang, 'admin.storage.disk.unknown')}</p>
    {/if}
  </section>

  <section class="adm-section" aria-labelledby="storage-kinds">
    <h2 id="storage-kinds">{t(lang, 'admin.storage.kinds')}</h2>
    <p class="adm-soft">{t(lang, 'admin.storage.kinds.lead')}</p>
    <ul class="adm-list" data-folders>
      {#each folders as folder (folder.name)}
        <li class="adm-card" data-folder={folder.name} data-used={folder.used}>
          <h3 id="folder-{folder.name}">{folderName(folder.name, lang)}</h3>
          <p id="folder-{folder.name}-words">{usageText(folder.used, folder.cap, lang)}</p>
          {#if folder.cap > 0}
            <progress
              max="100"
              value={percent(folder.used, folder.cap)}
              aria-labelledby="folder-{folder.name}"
              aria-describedby="folder-{folder.name}-words"
            ></progress>
          {/if}
        </li>
      {/each}
    </ul>
  </section>

  <section class="adm-section" aria-labelledby="storage-counts">
    <h2 id="storage-counts">{t(lang, 'admin.storage.counts')}</h2>
    <ul class="adm-facts" data-counts>
      <li data-count="people">
        {format(lang, 'admin.storage.count.people', {
          people: s.counts.people,
          families: s.counts.families,
        })}
      </li>
      <li data-count="photos">
        {format(lang, 'admin.storage.count.photos', {
          photos: photosText(s.counts.photos, lang),
          referenced: s.counts.photosReferenced,
        })}
      </li>
      <li data-count="trash">
        {format(lang, 'admin.storage.count.trash', { photos: photosText(s.counts.trash, lang) })}
      </li>
      <li data-count="snapshots">
        {format(lang, 'admin.storage.count.snapshots', { n: s.counts.snapshots })}
      </li>
      <li data-count="accounts">
        {format(lang, 'admin.storage.count.accounts', { n: s.counts.accounts })}
      </li>
    </ul>
  </section>

  <section class="adm-section" aria-labelledby="storage-sweep">
    <h2 id="storage-sweep">{t(lang, 'admin.storage.sweep.title')}</h2>
    <p>{t(lang, 'admin.storage.sweep.lead')}</p>
    {#if swept}
      <Done
        text={swept.trashed === 0
          ? t(lang, 'admin.storage.sweep.none')
          : format(lang, 'admin.storage.sweep.done', { photos: photosText(swept.trashed, lang) })}
      />
      {#if swept.pending > 0}
        <p>
          {format(lang, 'admin.storage.sweep.pending', { photos: photosText(swept.pending, lang) })}
        </p>
      {/if}
    {/if}
    {#if fail}<Problem {lang} failure={fail} say={treeFailureText} />{/if}
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn"
        disabled={busy}
        onclick={() => void sweep()}
        data-action="sweep"
      >
        {t(lang, busy ? 'common.loading' : 'admin.storage.sweep.button')}
      </button>
    </div>
  </section>
{/if}

<style>
  .big {
    font-size: var(--text-lead);
    font-weight: var(--font-weight-strong);
  }

  progress {
    width: 100%;
    height: 1.25rem;
    accent-color: var(--color-action);
  }
</style>
