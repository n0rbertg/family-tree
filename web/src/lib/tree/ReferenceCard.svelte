<svelte:options namespace="svg" />

<script lang="ts">
  // A "máshol a fán" card of the whole-tree view: somebody whose second line
  // of parents would need a very long
  // line, shown under those parents as a card that leads to the person's one
  // real card. Pressing it makes that person the centred one. Part of the
  // whole-tree chunk; modelled on GhostCard.
  import { format, t, type Lang } from '../i18n';
  import type { CardMetrics, MeasureText } from './card-metrics';
  import type { ReferenceBox } from './engine';
  import type { Person } from './model';
  import { fullName, yearsText } from './names';
  import type { ReferenceCardFit } from './whole/reference-fit';

  interface Props {
    box: ReferenceBox;
    person: Person;
    fit: ReferenceCardFit;
    metrics: CardMetrics;
    measure: MeasureText;
    lang: Lang;
    href: string;
    onselect: (personId: string) => void;
  }

  let { box, person, fit, metrics, measure, lang, href, onselect }: Props = $props();

  const name = $derived(fullName(person, lang) || t(lang, 'tree.unknownName'));
  const label = $derived(
    format(lang, 'tree.reference.label', {
      name,
      years: yearsText(person)
        .replace('†', `${t(lang, 'tree.deceased')} `)
        .trim(),
    }).replace(', :', ':'),
  );
  const lineCount = $derived(fit.lines.length + 1);
  const firstBaseline = $derived(
    (box.height - lineCount * metrics.lineHeight) / 2 + metrics.lineHeight * 0.76,
  );
  const labelBaseline = $derived(firstBaseline + fit.lines.length * metrics.lineHeight);
  // The arrow and the words, centred together.
  const labelStart = $derived(
    (box.width - fit.arrow - fit.gap - measure(fit.label, metrics.textWeight, fit.labelPx)) / 2,
  );

  function select(event: MouseEvent): void {
    // A plain click goes to the real card; with a modifier key the browser
    // may open the link in a new tab as usual.
    if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
      return;
    }
    event.preventDefault();
    onselect(person.id);
  }
</script>

<g transform="translate({box.x} {box.y})">
  <a
    class="reference"
    {href}
    aria-label={label}
    data-reference={person.id}
    data-key={box.key}
    onclick={select}
  >
    {#if fit.truncated}<title>{name}</title>{/if}
    <rect class="frame" width={box.width} height={box.height} rx={metrics.cornerRadius} />
    {#each fit.lines as line, i (i)}
      <text
        class="name"
        x={box.width / 2}
        y={firstBaseline + i * metrics.lineHeight}
        font-size={metrics.fontPx}
        text-anchor="middle"
      >
        {line}
      </text>
    {/each}
    <svg
      class="arrow"
      x={labelStart}
      y={labelBaseline - fit.arrow * 0.8}
      width={fit.arrow}
      height={fit.arrow}
      viewBox="0 0 24 24"
      aria-hidden="true"
    >
      <path d="M5 12h14M13 6l6 6-6 6" />
    </svg>
    <text
      class="label"
      x={labelStart + fit.arrow + fit.gap}
      y={labelBaseline}
      font-size={fit.labelPx}
    >
      {fit.label}
    </text>
  </a>
</g>

<style>
  .reference {
    cursor: pointer;
    outline: none;
    animation: appear 0.3s ease-out;
  }

  @keyframes appear {
    from {
      opacity: 0;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .reference {
      animation: none;
    }
  }

  /* A thin solid frame on a lighter ground: a card, but not the person's own. */
  .frame {
    fill: var(--tree-ghost-bg);
    stroke: var(--tree-ghost-border);
    stroke-width: var(--tree-line-width);
  }

  .reference:hover .frame {
    stroke: var(--tree-hover-border);
  }

  .reference:focus-visible .frame {
    stroke: var(--tree-keyboard-border);
    stroke-width: var(--tree-focus-border-width);
    stroke-dasharray: 2 3;
  }

  .name {
    fill: var(--tree-name);
    font-weight: var(--tree-name-weight);
  }

  .label {
    fill: var(--tree-ghost-text);
    font-weight: var(--tree-text-weight);
  }

  .arrow {
    fill: none;
    stroke: var(--tree-ghost-text);
    stroke-width: 2.5;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
</style>
