<script lang="ts">
  // "Kapcsolatok módosítása" at /person/<id>/relations: every relationship
  // of a person in the groups of the person page. Each spouse row says
  // whether and when they married and lets that be set ("Házasságkötés
  // módosítása": yes or no, the date optional; `POST /api/families/{id}`);
  // every row has a quiet "Kapcsolat törlése", which first says in words
  // exactly what will change and that nobody is deleted, and asks (`POST
  // /api/families/{id}/remove`). Both are undone with the "Mentve ·
  // Visszavonás" bar like every other change.
  import { tick } from 'svelte';
  import DateFields from '../components/form/DateFields.svelte';
  import AlertIcon from '../components/icons/AlertIcon.svelte';
  import DeleteIcon from '../components/icons/DeleteIcon.svelte';
  import EditIcon from '../components/icons/EditIcon.svelte';
  import Years from '../components/Years.svelte';
  import { dateOrNull } from '../lib/add/form';
  import {
    relationRows,
    removalSentences,
    type RelationRow,
    type RowKind,
  } from '../lib/add/relationships';
  import { listNames } from '../lib/add/words';
  import { errorCode, type Api, type PersonDetails } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes } from '../lib/change.svelte';
  import { formatDate } from '../lib/dates';
  import { dateInput, emptyDate, readDate, today, type DateInput } from '../lib/edit/form';
  import { format, t, type Lang, type MessageKey } from '../lib/i18n';
  import { relationFailureText, type Failure } from '../lib/messages';
  import { unbroken } from '../lib/person';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';
  import type { ChangeFacts } from '../lib/undo-confirm';

  interface Props {
    api: Pick<Api, 'person' | 'removeRelationship' | 'setMarriage'>;
    app: AppState;
    changes: Changes;
    index: TreeIndex;
    personId: string;
    lang: Lang;
  }

  let { api, app, changes, index, personId, lang }: Props = $props();
  const id = $props.id();
  const now = today();

  const person = $derived(index.persons.get(personId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');
  const rows = $derived(relationRows(index, personId));
  const GROUPS: readonly [RowKind, MessageKey][] = [
    ['parents', 'person.parents'],
    ['spouse', 'person.partners'],
    ['child', 'person.children'],
    ['sibling', 'person.siblings'],
  ];

  // The marriages come from `GET /api/people/{id}`, asked for again when the tree changes.
  let details = $state.raw<PersonDetails | null>(null);
  const rev = $derived(index.rev);
  $effect(() => {
    const at = personId;
    void rev;
    let current = true;
    api.person(at).then(
      (answer) => {
        if (current) details = answer;
      },
      (error: unknown) => {
        if (current && errorCode(error) === 'not-signed-in') app.endSession();
      },
    );
    return () => {
      current = false;
    };
  });
  const marriageOf = (familyId: string) =>
    details?.person.id === personId ? details.families?.find((f) => f.id === familyId) : undefined;

  /** The row whose removal is being asked about, or whose marriage is being set. */
  let removing = $state<string | null>(null);
  let marrying = $state<string | null>(null);
  let married = $state(true);
  let date = $state<DateInput>(emptyDate());
  let dateTried = $state(false);
  let failure = $state<{ row: string; fail: Failure } | null>(null);

  const dateError = $derived.by(() => {
    if (!dateTried || !married) return undefined;
    const read = readDate(date, now, lang);
    return 'error' in read ? read.error : undefined;
  });

  async function focus(elementId: string): Promise<void> {
    await tick();
    document.getElementById(elementId)?.focus();
  }

  function askRemove(row: RelationRow): void {
    marrying = null;
    removing = row.key;
    failure = null;
    void focus(`${id}-ask-${row.key}`);
  }

  function keep(row: RelationRow): void {
    removing = null;
    void focus(`${id}-remove-${row.key}`);
  }

  /**
   * The change in ids for the question before its undo (lib/undo-confirm.ts):
   * who leaves, and the family as it is now, before the change.
   */
  function factsOf(op: string, row: RelationRow, person?: string): ChangeFacts {
    const family = index.families.get(row.familyId);
    return {
      op,
      subject: {
        person,
        family: {
          id: row.familyId,
          partners: (family?.partners ?? []).flatMap((p) => (p === null ? [] : [p])),
          children: [...(family?.children ?? [])],
        },
      },
    };
  }

  async function remove(row: RelationRow): Promise<void> {
    if (changes.busy) return;
    failure = null;
    // Sent so that pressing again after a lost answer is safe (lib/change.svelte.ts, `change`).
    const outcome = await changes.change(
      `remove:${row.familyId}:${row.leaver}`,
      index.rev,
      null,
      (at) => api.removeRelationship(row.familyId, at.rev, row.leaver, at.request),
      'relations',
      name,
      undefined,
      factsOf('remove-relationship', row, row.leaver),
    );
    if (outcome === null) return;
    removing = null;
    if (outcome.ok) {
      await focus(`${id}-title`);
      return;
    }
    failure = { row: row.key, fail: outcome.failure };
  }

  /** The change of a marriage (lib/change.svelte.ts, `change`). */
  const marriageKey = (row: RelationRow): string => `marriage:${row.familyId}`;
  /**
   * A marriage whose saving got no answer: the next press sends it again as
   * it was, so the yes or no and the date stay as they were sent until then
   * (and while it is on its way).
   */
  const marriageLocked = (row: RelationRow): boolean =>
    changes.busy || changes.isOpen(marriageKey(row));

  function openMarriage(row: RelationRow): void {
    // The box opens with the marriage as the tree has it: one sent earlier
    // without an answer is not sent again from here.
    changes.forget(marriageKey(row));
    removing = null;
    failure = null;
    const known = marriageOf(row.familyId);
    married = known ? known.married : true;
    date = known?.married ? dateInput(known.marriage) : emptyDate();
    dateTried = false;
    marrying = row.key;
    void focus(`${id}-marriage-${row.key}`);
  }

  function closeMarriage(row: RelationRow): void {
    // Mégse: what was set in the box is dropped, also one that got no answer.
    changes.forget(marriageKey(row));
    marrying = null;
    void focus(`${id}-edit-${row.key}`);
  }

  async function saveMarriage(row: RelationRow): Promise<void> {
    if (changes.busy) return;
    dateTried = true;
    failure = null;
    if (married && dateError) return;
    const when = married ? (dateOrNull(date, now) ?? undefined) : undefined;
    const outcome = await changes.change(
      marriageKey(row),
      index.rev,
      { married, when: when ?? null },
      (at) => api.setMarriage(row.familyId, at.rev, married, when, at.request),
      'relations',
      name,
      undefined,
      factsOf('set-marriage', row),
    );
    if (outcome === null) return;
    if (outcome.ok) {
      marrying = null;
      await focus(`${id}-edit-${row.key}`);
      return;
    }
    failure = { row: row.key, fail: outcome.failure };
  }

  function marriageLine(familyId: string): string {
    const known = marriageOf(familyId);
    if (!known) {
      const year = index.families.get(familyId)?.marrYear ?? null;
      return year === null ? '' : format(lang, 'rel.marriage.on', { date: String(year) });
    }
    if (!known.married) return t(lang, 'rel.marriage.none');
    const shown = formatDate(known.marriage, lang);
    return shown === ''
      ? t(lang, 'rel.marriage.onUnknown')
      : format(lang, 'rel.marriage.on', { date: unbroken(shown) });
  }

  const label = (row: RelationRow): string =>
    row.kind === 'parents'
      ? listNames(row.parents, lang)
      : row.relative
        ? fullName(row.relative, lang) || t(lang, 'tree.unknownName')
        : '';
</script>

<section class="relations" data-relations={personId} aria-labelledby="{id}-title">
  <header class="head">
    <h1 id="{id}-title" class="title" tabindex="-1">{t(lang, 'rel.title')}</h1>
    {#if name !== ''}<p class="lead">{format(lang, 'rel.of', { name })}</p>{/if}
    <p class="soft">{t(lang, 'rel.lead')}</p>
  </header>

  {#if app.readOnly}
    <p class="d-message" data-kind="error" role="status">
      <span class="d-message-text"><AlertIcon /><span>{t(lang, 'edit.readOnly')}</span></span>
    </p>
  {:else if rows.length === 0}
    <p>{t(lang, 'rel.none')}</p>
  {:else}
    {#each GROUPS as [kind, heading] (kind)}
      {@const group = rows.filter((row) => row.kind === kind)}
      {#if group.length > 0}
        <section class="group" data-group={kind}>
          <h2 class="label">{t(lang, heading)}</h2>
          <ul>
            {#each group as row (row.key)}
              <li class="row" data-row={row.key} data-leaver={row.leaver}>
                <p class="who" id="{id}-who-{row.key}">
                  <span class="name">{label(row)}</span>
                  {#if row.relative}<span class="soft">
                      <Years person={row.relative} {lang} />
                    </span>{/if}
                </p>
                {#if row.kind === 'spouse'}
                  <p class="marriage" data-marriage={row.familyId}>{marriageLine(row.familyId)}</p>
                {/if}

                {#if marrying === row.key}
                  <div class="box" data-editing="marriage">
                    <fieldset class="group-field" disabled={marriageLocked(row)}>
                      <legend id="{id}-marriage-{row.key}" tabindex="-1">
                        {t(lang, 'rel.marriage.legend')}
                      </legend>
                      <div class="d-options">
                        <label class="d-option">
                          <input
                            type="radio"
                            name="{id}-married-{row.key}"
                            value={true}
                            bind:group={married}
                          />
                          <span>{t(lang, 'rel.marriage.yes')}</span>
                        </label>
                        <label class="d-option">
                          <input
                            type="radio"
                            name="{id}-married-{row.key}"
                            value={false}
                            bind:group={married}
                          />
                          <span>{t(lang, 'rel.marriage.no')}</span>
                        </label>
                      </div>
                    </fieldset>
                    {#if married}
                      <DateFields
                        {lang}
                        name="marriage"
                        legend={t(lang, 'rel.marriage.date')}
                        hint={t(lang, 'rel.marriage.hint')}
                        bind:value={date}
                        error={dateError}
                        disabled={marriageLocked(row)}
                        {now}
                      />
                    {/if}
                    <div class="choice">
                      <button
                        type="button"
                        class="d-btn d-btn-primary"
                        aria-disabled={changes.busy ? 'true' : undefined}
                        data-action="save-marriage"
                        onclick={() => saveMarriage(row)}
                      >
                        {t(
                          lang,
                          changes.busy
                            ? 'edit.saving'
                            : changes.isOpen(marriageKey(row))
                              ? 'common.retry'
                              : 'edit.save',
                        )}
                      </button>
                      <button
                        type="button"
                        class="d-btn d-btn-quiet"
                        onclick={() => closeMarriage(row)}
                      >
                        {t(lang, 'edit.cancel')}
                      </button>
                    </div>
                  </div>
                {:else if removing === row.key}
                  <div class="box danger" data-confirm="remove">
                    <p id="{id}-ask-{row.key}" class="question" tabindex="-1">
                      {removalSentences(row, person!, lang)[0]}
                    </p>
                    {#each removalSentences(row, person!, lang).slice(1) as sentence, i (i)}
                      <p>{sentence}</p>
                    {/each}
                    <div class="choice">
                      <button
                        type="button"
                        class="d-btn d-btn-danger"
                        aria-disabled={changes.busy ? 'true' : undefined}
                        onclick={() => remove(row)}
                      >
                        <DeleteIcon /><span>{t(lang, 'rel.remove.confirm')}</span>
                      </button>
                      <button type="button" class="d-btn d-btn-quiet" onclick={() => keep(row)}>
                        {t(lang, 'rel.remove.keep')}
                      </button>
                    </div>
                  </div>
                {:else}
                  <div class="choice">
                    {#if row.kind === 'spouse'}
                      <button
                        type="button"
                        id="{id}-edit-{row.key}"
                        class="d-btn"
                        aria-describedby="{id}-who-{row.key}"
                        onclick={() => openMarriage(row)}
                      >
                        <EditIcon /><span>{t(lang, 'rel.marriage.edit')}</span>
                      </button>
                    {/if}
                    <button
                      type="button"
                      id="{id}-remove-{row.key}"
                      class="d-btn d-btn-quiet"
                      aria-describedby="{id}-who-{row.key}"
                      data-action="remove"
                      onclick={() => askRemove(row)}
                    >
                      {t(lang, 'rel.remove')}
                    </button>
                  </div>
                {/if}
                {#if failure?.row === row.key}
                  <p
                    class="d-message"
                    data-kind="error"
                    role="alert"
                    data-failure={failure.fail.code}
                  >
                    <span class="d-message-text">
                      <AlertIcon /><span>{relationFailureText(lang, failure.fail)}</span>
                    </span>
                    {#if marrying === row.key && changes.isOpen(marriageKey(row))}
                      <span class="locked" data-locked>{t(lang, 'change.locked')}</span>
                    {/if}
                  </p>
                {/if}
              </li>
            {/each}
          </ul>
        </section>
      {/if}
    {/each}
  {/if}
</section>

<style>
  .relations {
    display: grid;
    align-content: start;
    gap: var(--space-5);
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card);
  }

  .relations p {
    margin: 0;
  }

  .head {
    display: grid;
    gap: var(--space-2);
  }

  .title {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-title);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }

  .title:focus,
  .question:focus,
  legend:focus {
    outline: none;
  }

  .lead {
    font-size: var(--text-lead);
  }

  .soft {
    color: var(--color-text-soft);
  }

  .group {
    display: grid;
    gap: var(--space-3);
  }

  .label {
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
  }

  ul {
    display: grid;
    gap: var(--space-4);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .row {
    display: grid;
    gap: var(--space-2);
    padding-bottom: var(--space-4);
    border-bottom: var(--border-width-rule) solid var(--color-border);
  }

  .who {
    display: flex;
    flex-wrap: wrap;
    gap: 0 var(--space-2);
    align-items: baseline;
  }

  .name {
    font-family: var(--font-tree);
    font-size: var(--text-lead);
    font-weight: var(--tree-name-weight);
  }

  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  .box {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .box.danger {
    border-color: var(--color-danger);
    background: var(--color-surface);
  }

  .locked {
    flex: 1 1 100%;
  }

  .question {
    font-weight: var(--font-weight-strong);
  }

  .group-field {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }

  .group-field > legend {
    margin: 0 0 var(--space-1);
    padding: 0;
    font-weight: var(--font-weight-strong);
  }
</style>
