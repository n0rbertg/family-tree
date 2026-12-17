<script lang="ts">
  // A date of the form "Adatok módosítása": year, month and day, each
  // optional (the year alone is enough), how exact it is, and the date in
  // the words the site will show it with ("1946 körül"). A date another
  // program wrote in a form this site does not edit is shown as it is and
  // kept until a year is typed (or it is removed on purpose).
  import { formatDate } from '../../lib/dates';
  import {
    QUALIFIERS,
    readDate,
    type DateInput,
    type FieldMessage,
    type Today,
  } from '../../lib/edit/form';
  import { format, t, type Lang, type MessageKey } from '../../lib/i18n';
  import FieldError from './FieldError.svelte';

  interface Props {
    lang: Lang;
    /** The words above the boxes ("Születés"). */
    legend: string;
    /** The sentence under the legend. */
    hint: string;
    value: DateInput;
    error?: FieldMessage | undefined;
    now: Today;
    /** The dagger of a death in the preview. */
    mark?: string;
    /** The field's name for the page's own lookups (focusing the first wrong field). */
    name: string;
    /** Kept as it is for now (a change of it is on its way, or waits to be sent again). */
    disabled?: boolean;
  }

  let {
    lang,
    legend,
    hint,
    value = $bindable(),
    error,
    now,
    mark = '',
    name,
    disabled = false,
  }: Props = $props();
  const id = $props.id();

  const months = $derived(
    Array.from({ length: 12 }, (_, i) => t(lang, `date.month.${i + 1}` as MessageKey)),
  );
  const shown = $derived.by(() => {
    const read = readDate(value, now, lang);
    return 'date' in read && read.date.y !== undefined ? formatDate(read.date, lang, mark) : '';
  });
  const describedBy = $derived(
    [`${id}-hint`, error ? `${id}-error` : ''].filter(Boolean).join(' '),
  );
</script>

<fieldset class="date-field" data-field={name} aria-describedby={describedBy} {disabled}>
  <legend>{legend}</legend>
  <p class="hint" id="{id}-hint">{hint}</p>
  {#if value.text !== ''}
    <div class="text">
      <p>{format(lang, 'edit.date.text', { text: value.text })}</p>
      <button type="button" class="d-btn d-btn-quiet" onclick={() => (value.text = '')}>
        {t(lang, 'edit.date.removeText')}
      </button>
    </div>
  {/if}
  <!-- Right above the boxes it is about, beside the year box that gets the
       focus: on a narrow screen month and day go below the year, and a
       message under all three would be a window away from it. -->
  <FieldError id="{id}-error" {lang} message={error} />
  <div class="boxes">
    <div class="d-field year">
      <label for="{id}-year">{t(lang, 'edit.year')}</label>
      <input
        id="{id}-year"
        class="d-input"
        inputmode="numeric"
        maxlength="4"
        autocomplete="off"
        aria-invalid={error ? 'true' : undefined}
        aria-describedby={describedBy}
        bind:value={value.year}
      />
    </div>
    <div class="d-field month">
      <label for="{id}-month">{t(lang, 'edit.month')}</label>
      <select
        id="{id}-month"
        class="d-input"
        aria-describedby={describedBy}
        bind:value={value.month}
      >
        <option value="">– {t(lang, 'edit.month.unknown')} –</option>
        {#each months as month, i (i)}
          <option value={String(i + 1)}>{month}</option>
        {/each}
      </select>
    </div>
    <div class="d-field day">
      <label for="{id}-day">{t(lang, 'edit.day')}</label>
      <input
        id="{id}-day"
        class="d-input"
        inputmode="numeric"
        maxlength="2"
        autocomplete="off"
        aria-invalid={error ? 'true' : undefined}
        aria-describedby={describedBy}
        bind:value={value.day}
      />
    </div>
  </div>
  <fieldset class="exact">
    <legend>{t(lang, 'edit.qualifier')}</legend>
    <div class="d-options">
      {#each QUALIFIERS as qualifier (qualifier)}
        <label class="d-option">
          <input
            type="radio"
            name="{id}-qualifier"
            value={qualifier}
            bind:group={value.qualifier}
          />
          <span>{t(lang, `edit.qualifier.${qualifier}` as MessageKey)}</span>
        </label>
      {/each}
    </div>
  </fieldset>
  {#if shown !== '' && !error}
    <p class="shown" aria-live="polite">{format(lang, 'edit.date.shown', { date: shown })}</p>
  {/if}
</fieldset>

<style>
  fieldset {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
    margin: 0;
    padding: 0;
    border: 0;
  }

  legend {
    margin: 0 0 var(--space-1);
    padding: 0;
    font-weight: var(--font-weight-strong);
  }

  .date-field > legend {
    font-size: var(--text-subheading);
  }

  p {
    margin: 0;
  }

  .hint,
  .shown {
    color: var(--color-text-soft);
  }

  .text {
    display: grid;
    justify-items: start;
    gap: var(--space-2);
  }

  /* Year, month, day in the Hungarian order; on a narrow screen they go
     below each other, and the list of months takes a whole line. */
  .boxes {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  .year {
    flex: 0 0 7rem;
  }

  .month {
    flex: 1 1 13rem;
  }

  .day {
    flex: 0 0 6rem;
  }

  .exact {
    margin-top: var(--space-2);
  }
</style>
