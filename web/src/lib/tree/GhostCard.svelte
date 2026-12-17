<svelte:options namespace="svg" />

<script lang="ts">
  import type { CardMetrics, LabelCardFit } from './card-metrics';
  import type { GhostBox } from './engine';

  interface Props {
    box: GhostBox;
    fit: LabelCardFit;
    metrics: CardMetrics;
    onadd: (box: GhostBox) => void;
  }

  let { box, fit, metrics, onadd }: Props = $props();

  const firstBaseline = $derived(
    (box.height - fit.lines.length * metrics.lineHeight) / 2 + metrics.lineHeight * 0.76,
  );

  function activate(event: KeyboardEvent): void {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    onadd(box);
  }
</script>

<!-- A dashed card where the father or mother is missing: a button, not a person. -->
<g
  class="ghost"
  role="button"
  tabindex="0"
  transform="translate({box.x} {box.y})"
  aria-label={fit.lines.join(' ')}
  data-ghost={box.ghost}
  data-key={box.key}
  onclick={() => onadd(box)}
  onkeydown={activate}
>
  <rect class="frame" width={box.width} height={box.height} rx={metrics.cornerRadius} />
  {#each fit.lines as line, i (i)}
    <text
      class="label"
      x={box.width / 2}
      y={firstBaseline + i * metrics.lineHeight}
      font-size={fit.fontPx}
      text-anchor="middle"
    >
      {line}
    </text>
  {/each}
</g>

<style>
  .ghost {
    cursor: pointer;
    outline: none;
  }

  /* Colours and widths are tokens of src/styles/tokens.css. The dashes are
     what says "nobody here yet" and stay as they are. */
  .frame {
    fill: var(--tree-ghost-bg);
    stroke: var(--tree-ghost-border);
    stroke-width: var(--tree-line-width);
    stroke-dasharray: 8 6;
  }

  .ghost:hover .frame {
    fill: var(--tree-card-bg);
    stroke: var(--tree-keyboard-border);
  }

  .ghost:focus-visible .frame {
    stroke: var(--tree-keyboard-border);
    stroke-width: var(--tree-focus-border-width);
  }

  .label {
    fill: var(--tree-ghost-text);
    font-weight: var(--tree-name-weight);
  }
</style>
