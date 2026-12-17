<script lang="ts">
  // A person's years as the eye sees them ("1912– †1987") and as a screen
  // reader says them ("1912– elhunyt 1987"): the dagger alone is read as
  // "dagger", "kereszt" or nothing, depending on the reader. The same words
  // as the tree's cards. The parent gives the frame (`<span class="years">`).
  import { t, type Lang } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import { spokenYears, yearsText } from '../lib/tree/names';

  interface Props {
    person: Person;
    lang: Lang;
  }

  let { person, lang }: Props = $props();

  const shown = $derived(yearsText(person));
  const spoken = $derived(spokenYears(person, t(lang, 'tree.deceased')));
</script>

{#if shown === spoken}
  {shown}
{:else}
  <span aria-hidden="true">{shown}</span><span class="visually-hidden">{spoken}</span>
{/if}
