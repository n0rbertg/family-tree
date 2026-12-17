<script lang="ts">
  // What an edge button says on the whole map: a word, not a count ("←
  // Balra"; on a phone "Balra" over the arrow). Four-digit counts do not fit
  // and frighten; the count stays in the button's label (`edgeLabel`).
  import type { Snippet } from 'svelte';
  import { t, type Lang } from '../../i18n';
  import type { Side } from '../viewport';
  import { EDGE_WORDS } from './view';

  let {
    side,
    wide,
    lang,
    arrow,
  }: { side: Side; wide: boolean; lang: Lang; arrow: Snippet<[Side]> } = $props();
</script>

{#if wide}
  <span class="one-line">
    {#if side !== 'right'}{@render arrow(side)}{/if}
    <span>{t(lang, EDGE_WORDS[side])}</span>
    {#if side === 'right'}{@render arrow(side)}{/if}
  </span>
{:else}
  <span class="two-lines">
    <span>{t(lang, EDGE_WORDS[side])}</span>
    {@render arrow(side)}
  </span>
{/if}

<style>
  /* As the counts of the usual view (TreeView.svelte). */
  .one-line {
    display: inline-flex;
    align-items: center;
    gap: 0.3em;
  }

  .two-lines {
    display: grid;
    justify-items: center;
    line-height: 1;
  }
</style>
