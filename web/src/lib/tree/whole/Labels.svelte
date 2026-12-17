<svelte:options namespace="svg" />

<script lang="ts">
  // The headings over the separate branches of the family on the whole map
  // ("Külön családág (5 személy)"); hidden from screen readers, as the lines.
  import { format, type Lang } from '../../i18n';
  import type { GroupLabel } from './types';

  let { labels, lang }: { labels: readonly GroupLabel[]; lang: Lang } = $props();
</script>

<g class="branches" aria-hidden="true">
  {#each labels as label (label.key)}
    <text class="branch" x={label.x} y={label.y} font-size={label.fontPx}>
      {format(lang, 'tree.everyone.branch', { n: label.count })}
    </text>
  {/each}
</g>

<style>
  .branch {
    fill: var(--tree-years);
    font-weight: var(--tree-name-weight);
  }
</style>
