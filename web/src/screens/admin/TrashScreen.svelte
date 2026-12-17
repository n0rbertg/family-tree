<script lang="ts">
  // "Lomtár" (/admin/trash): photos nobody has any more, newest first, each
  // with the picture, whose it was, who removed it and when, and when it
  // will be deleted for good (docs/API.md, "The trash"). A photo can be
  // given back to the person it was taken from (an ordinary change of the
  // tree: undo takes it back), deleted for good one at a time, or the whole
  // trash emptied. The server keeps a photo that a kept state of the tree
  // still mentions, or whose removal can still be undone, even when asked to
  // delete it; the page says so before and after.
  import { onMount, tick } from 'svelte';
  import { errorCode } from '../../lib/api';
  import { format, t } from '../../lib/i18n';
  import { failure, type Failure } from '../../lib/messages';
  import { Cancelled } from '../../lib/admin/admin.svelte';
  import type { PurgeAnswer, TrashedPhoto } from '../../lib/admin/api';
  import { Loaded, adminContext } from '../../lib/admin/context.svelte';
  import {
    actorText,
    bytesText,
    dayText,
    keptText,
    photosText,
    treeFailureText,
    whenText,
  } from '../../lib/admin/tree-words';
  import Confirm from '../../components/admin/Confirm.svelte';
  import Done from '../../components/admin/Done.svelte';
  import Problem from '../../components/admin/Problem.svelte';
  import DeleteIcon from '../../components/icons/DeleteIcon.svelte';
  import UndoIcon from '../../components/icons/UndoIcon.svelte';

  const ctx = adminContext();
  const lang = $derived(ctx.lang);
  const trash = new Loaded(ctx.state, () => ctx.api.trash());
  onMount(() => void trash.load());

  let asking = $state<{ kind: 'one'; photo: TrashedPhoto } | { kind: 'all' } | null>(null);
  let busy = $state(false);
  let fail = $state<Failure | null>(null);
  let said = $state<string[]>([]);
  let kept = $state.raw<PurgeAnswer['kept']>([]);
  /** The person a photo was going back to had left the tree meanwhile: their name. */
  let gone = $state<string | null>(null);
  const now = new Date();

  async function run<T>(action: () => Promise<T>): Promise<T | null> {
    fail = null;
    said = [];
    kept = [];
    gone = null;
    try {
      return await ctx.state.run(action);
    } catch (error) {
      if (!(error instanceof Cancelled)) fail = failure(errorCode(error), error);
      return null;
    }
  }

  function settled(): void {
    void tick().then(() => document.querySelector<HTMLElement>('[data-trash-said]')?.focus());
  }

  /** The person the photo goes back to: the first of those it was taken from who is still in the tree. */
  function owner(photo: TrashedPhoto): string | null {
    return photo.released?.people.find((id) => ctx.personName(id) !== null) ?? null;
  }

  async function giveBack(photo: TrashedPhoto, person: string): Promise<void> {
    if (busy) return;
    busy = true;
    gone = null;
    const name = ctx.personName(person) ?? '';
    const rev = ctx.index.rev;
    let answer = await run(() => ctx.api.restoreFromTrash(rev, photo.id, person));
    // Somebody changed the tree since the page's copy: once more on the tree
    // as it is (giving a photo back does not depend on what changed
    // meanwhile), and the page's copy is fetched again.
    const current = fail?.code === 'stale-revision' ? fail.values.rev : undefined;
    if (answer === null && current !== undefined) {
      ctx.noteRev(current);
      answer = await run(() => ctx.api.restoreFromTrash(current, photo.id, person));
    }
    busy = false;
    if (answer === null) {
      if (fail?.code === 'not-found' && fail.field !== 'photo') {
        // The person it was going back to is no longer in the tree: said in
        // their name, and the list shown again as it is now.
        fail = null;
        gone = name;
      }
      if (gone !== null || fail?.code === 'not-found' || fail?.code === 'stale-revision') {
        await trash.load();
      }
      if (gone !== null) {
        void tick().then(() => document.querySelector<HTMLElement>('[data-trash-gone]')?.focus());
      }
      return;
    }
    ctx.changed(answer);
    said = [format(lang, 'admin.trash.restored', { name })];
    await trash.load();
    settled();
  }

  async function purge(which: { photos: string[] } | { all: true }): Promise<void> {
    if (busy) return;
    busy = true;
    const answer = await run(() => ctx.api.purge(which));
    busy = false;
    asking = null;
    if (answer === null) return;
    said =
      answer.purged.length === 0
        ? [t(lang, 'admin.trash.purged.none')]
        : [format(lang, 'admin.trash.purged', { photos: photosText(answer.purged.length, lang) })];
    kept = answer.kept;
    await trash.load();
    settled();
  }

  function whose(photo: TrashedPhoto): string {
    const released = photo.released;
    if (released === null) return t(lang, 'admin.trash.unknown');
    const names = released.people
      .map((id) => ctx.personName(id))
      .filter((name): name is string => name !== null);
    const from = names.length > 0 ? names.join(', ') : t(lang, 'admin.history.gonePerson');
    return format(lang, 'admin.trash.from', {
      name: from,
      who: actorText(released.account, released.name, lang),
      when: whenText(released.time, lang, now),
    });
  }

  function until(photo: TrashedPhoto): string {
    if (photo.snapshots > 0) {
      return format(lang, 'admin.trash.keptBySnapshot', {
        n: photo.snapshots,
        date: dayText(photo.purgeFrom, lang),
      });
    }
    return format(lang, 'admin.trash.until', { date: dayText(photo.purgeFrom, lang) });
  }
</script>

<h1 tabindex="-1">{t(lang, 'admin.section.trash')}</h1>
<p class="adm-lead">{t(lang, 'admin.trash.lead')}</p>
<p>{t(lang, 'admin.trash.rule')}</p>

{#if said.length > 0}
  <div tabindex="-1" data-trash-said>
    {#each said as line (line)}<Done text={line} />{/each}
  </div>
{/if}
{#if kept.length > 0}
  <div class="d-message" role="status" data-kept>
    <div class="d-message-text kept">
      <p>{format(lang, 'admin.trash.keptCount', { photos: photosText(kept.length, lang) })}</p>
      <ul>
        {#each kept as item (item.id)}
          <li data-kept-reason={item.reason}>{keptText(item, lang)}</li>
        {/each}
      </ul>
    </div>
  </div>
{/if}
{#if gone !== null}
  <div class="d-message" data-kind="error" role="alert" tabindex="-1" data-trash-gone>
    <p class="d-message-text">{format(lang, 'admin.trash.error.personGone', { name: gone })}</p>
  </div>
{/if}
{#if fail && asking === null}<Problem {lang} failure={fail} say={treeFailureText} />{/if}

{#if trash.failure || trash.cancelled}
  <Problem
    {lang}
    lead={t(lang, 'admin.trash.failed')}
    failure={trash.failure}
    cancelled={trash.cancelled}
    onretry={() => void trash.load()}
    say={treeFailureText}
  />
{:else if trash.value === null}
  <p role="status" class="adm-soft">{t(lang, 'common.loading')}</p>
{:else if trash.value.photos.length === 0}
  <p data-trash="empty">{t(lang, 'admin.trash.empty')}</p>
{:else}
  <p data-count={trash.value.photos.length}>
    {format(lang, 'admin.trash.count', { photos: photosText(trash.value.photos.length, lang) })}
  </p>
  {#if asking?.kind === 'all'}
    <Confirm
      {lang}
      question={t(lang, 'admin.trash.all.question')}
      lines={[t(lang, 'admin.trash.all.lines'), t(lang, 'admin.trash.rule.short')]}
      confirm={t(lang, 'admin.trash.all.confirm')}
      {busy}
      onconfirm={() => void purge({ all: true })}
      oncancel={() => (asking = null)}
      trigger="purge-all"
    />
  {:else}
    <div class="adm-actions">
      <button
        type="button"
        class="d-btn d-btn-danger"
        disabled={busy}
        onclick={() => (asking = { kind: 'all' })}
        data-action="purge-all"
      >
        <DeleteIcon /><span>{t(lang, 'admin.trash.all')}</span>
      </button>
    </div>
  {/if}
  <ul class="adm-list" data-trash>
    {#each trash.value.photos as photo (photo.id)}
      {@const person = owner(photo)}
      <li class="adm-card item" data-photo={photo.id}>
        <img
          class="picture"
          src="/api/admin/trash/{photo.id}"
          alt={t(lang, 'admin.trash.picture')}
          loading="lazy"
          width="160"
          height="160"
        />
        <div class="words">
          <p id="trash-{photo.id.slice(0, 12)}">{whose(photo)}</p>
          <p class="adm-soft">{until(photo)}</p>
          <p class="adm-soft">{bytesText(photo.size, lang)}</p>
        </div>
        {#if asking?.kind === 'one' && asking.photo.id === photo.id}
          <div class="whole">
            <Confirm
              {lang}
              question={t(lang, 'admin.trash.one.question')}
              lines={[t(lang, 'admin.trash.one.lines'), t(lang, 'admin.trash.rule.short')]}
              confirm={t(lang, 'admin.trash.one.confirm')}
              {busy}
              onconfirm={() => void purge({ photos: [photo.id] })}
              oncancel={() => (asking = null)}
              trigger="purge"
            />
          </div>
        {:else}
          <div class="adm-actions whole">
            {#if person !== null}
              <button
                type="button"
                class="d-btn"
                disabled={busy}
                onclick={() => void giveBack(photo, person)}
                aria-describedby="trash-{photo.id.slice(0, 12)}"
                data-action="restore"
              >
                <UndoIcon /><span>
                  {format(lang, 'admin.trash.restore', { name: ctx.personName(person) ?? '' })}
                </span>
              </button>
            {:else}
              <p class="adm-soft">{t(lang, 'admin.trash.noOwner')}</p>
            {/if}
            <button
              type="button"
              class="d-btn d-btn-danger"
              disabled={busy}
              onclick={() => {
                asking = { kind: 'one', photo };
                fail = null;
              }}
              aria-describedby="trash-{photo.id.slice(0, 12)}"
              data-action="purge"
            >
              <DeleteIcon /><span>{t(lang, 'admin.trash.one')}</span>
            </button>
          </div>
        {/if}
      </li>
    {/each}
  </ul>
{/if}

<style>
  .item {
    grid-template-columns: auto minmax(0, 1fr);
    align-items: start;
    gap: var(--space-3) var(--space-4);
  }

  .picture {
    width: 8rem;
    height: 8rem;
    border-radius: var(--radius-chip);
    background: var(--color-avatar-bg);
    object-fit: cover;
  }

  .words {
    display: grid;
    gap: var(--space-1);
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .whole {
    grid-column: 1 / -1;
  }

  .kept {
    display: grid;
    gap: var(--space-2);
  }

  .kept ul {
    margin: 0;
    padding-inline-start: 1.25em;
    font-weight: var(--font-weight-body);
  }

  @media (max-width: 699px) {
    .item {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
