<script lang="ts">
  // "Ki ő a családfán?": the person in the tree an account is, found by name
  // the way Keresés finds people ("kovacs" finds Kovács, married names too),
  // and picked with "Ő az". Namesakes are told apart by their years.
  import FieldFail from './FieldFail.svelte';
  import { format, t, type Lang } from '../../lib/i18n';
  import { searchPeople } from '../../lib/search';
  import type { TreeIndex } from '../../lib/tree/model';
  import { fullName } from '../../lib/tree/names';
  import Years from '../Years.svelte';

  interface Props {
    lang: Lang;
    index: TreeIndex;
    /** The person picked; null for nobody. */
    value: string | null;
    disabled?: boolean;
    /** The field's message (a refused person), if any. */
    error?: string | null;
  }

  let { lang, index, value = $bindable(), disabled = false, error = null }: Props = $props();

  let query = $state('');
  let searching = $state(false);

  const picked = $derived(value === null ? undefined : index.persons.get(value));
  const found = $derived(
    query.replace(/\s/g, '').length >= 2 ? searchPeople(index, query).slice(0, 6) : [],
  );
  const name = (id: string): string => {
    const person = index.persons.get(id);
    return person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '';
  };

  function focusSoon(id: string): void {
    queueMicrotask(() => requestAnimationFrame(() => document.getElementById(id)?.focus()));
  }

  function pick(id: string): void {
    value = id;
    searching = false;
    query = '';
    focusSoon('person-picked');
  }

  function change(): void {
    searching = true;
    focusSoon('person-find');
  }

  function clear(): void {
    value = null;
    searching = false;
    focusSoon('person-find');
  }
</script>

<fieldset class="d-field" data-field="person" {disabled}>
  <legend>{t(lang, 'admin.field.person')}</legend>
  <p class="adm-hint" id="person-hint">{t(lang, 'admin.field.person.hint')}</p>
  {#if value !== null && !searching}
    <div class="picked" data-picked={value}>
      <p id="person-picked" tabindex="-1">
        {format(lang, 'admin.person.chosen', { name: name(value) || value })}
        {#if picked}<span class="years"><Years person={picked} {lang} /></span>{/if}
      </p>
      <div class="adm-actions">
        <button type="button" class="d-btn" onclick={change}>
          {t(lang, 'admin.person.change')}
        </button>
        <button type="button" class="d-btn d-btn-quiet" onclick={clear} data-action="unlink">
          {t(lang, 'admin.person.clear')}
        </button>
      </div>
    </div>
  {:else}
    {#if value === null}<p class="adm-soft">{t(lang, 'admin.person.none')}</p>{/if}
    <div class="d-field">
      <label for="person-find">{t(lang, 'admin.person.find')}</label>
      <input
        id="person-find"
        class="d-input"
        autocomplete="off"
        autocapitalize="words"
        spellcheck="false"
        bind:value={query}
        aria-describedby={error ? 'person-hint person-error' : 'person-hint'}
        aria-invalid={error ? 'true' : undefined}
      />
    </div>
    {#if found.length > 0}
      <ul class="adm-list" aria-live="polite">
        {#each found as person (person.id)}
          <li class="found" data-candidate={person.id}>
            <p id="person-{person.id}">
              <strong class="name">{fullName(person, lang) || t(lang, 'tree.unknownName')}</strong>
              <span class="years"><Years {person} {lang} /></span>
            </p>
            <button
              type="button"
              class="d-btn"
              aria-describedby="person-{person.id}"
              onclick={() => pick(person.id)}
            >
              {t(lang, 'admin.person.pick')}
            </button>
          </li>
        {/each}
      </ul>
    {:else if query.replace(/\s/g, '').length >= 2}
      <p class="adm-soft" role="status">{t(lang, 'admin.person.noMatch')}</p>
    {/if}
    {#if searching && value !== null}
      <div class="adm-actions">
        <button type="button" class="d-btn d-btn-quiet" onclick={() => (searching = false)}>
          {t(lang, 'common.cancel')}
        </button>
      </div>
    {/if}
  {/if}
  {#if error}
    <FieldFail id="person-error" text={error} />
  {/if}
</fieldset>

<style>
  fieldset {
    display: grid;
    gap: var(--space-3);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }

  .picked {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-3) var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .picked p,
  .found p {
    margin: 0;
  }

  .found {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-3);
    padding: var(--space-2) var(--space-3);
    border: var(--border-width-rule) solid var(--color-border-quiet);
    border-radius: var(--radius-control);
    background: var(--color-field);
  }

  .name {
    font-family: var(--font-tree);
    margin-inline-end: var(--space-2);
  }

  .years {
    color: var(--color-text-soft);
    white-space: nowrap;
  }
</style>
