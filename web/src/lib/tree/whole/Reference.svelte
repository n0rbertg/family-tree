<svelte:options namespace="svg" />

<script lang="ts">
  // A "máshol a fán" card as TreeView draws it: the person and the card's
  // fit looked up here, in the whole-tree chunk, not in the main file.
  import type { Lang } from '../../i18n';
  import type { CardMetrics, MeasureText } from '../card-metrics';
  import type { ReferenceBox } from '../engine';
  import type { TreeIndex } from '../model';
  import ReferenceCard from '../ReferenceCard.svelte';
  import type { ReferenceSizes } from './reference-fit';

  interface Props {
    box: ReferenceBox;
    index: TreeIndex;
    sizes: ReferenceSizes;
    metrics: CardMetrics;
    measure: MeasureText;
    lang: Lang;
    personHref: (personId: string) => string;
    onselect: (personId: string) => void;
  }

  let { box, index, sizes, metrics, measure, lang, personHref, onselect }: Props = $props();

  const person = $derived(index.persons.get(box.personId));
</script>

{#if person}
  <ReferenceCard
    {box}
    {person}
    fit={sizes.reference(person)}
    {metrics}
    {measure}
    {lang}
    href={personHref(person.id)}
    {onselect}
  />
{/if}
