<svelte:options namespace="svg" />

<script lang="ts">
  import { t, type Lang } from '../i18n';
  import {
    badgeMetrics,
    type CardMetrics,
    type MeasureText,
    type PersonCardFit,
  } from './card-metrics';
  import type { PersonBox } from './engine';
  import type { Person } from './model';
  import { fullName, initials } from './names';

  interface Props {
    box: PersonBox;
    person: Person;
    fit: PersonCardFit;
    metrics: CardMetrics;
    measure: MeasureText;
    lang: Lang;
    href: string;
    photoHref: string | null;
    /** Id of the shared <clipPath> that rounds the corners of photos. */
    clipId: string;
    onselect: (personId: string) => void;
  }

  let { box, person, fit, metrics, measure, lang, href, photoHref, clipId, onselect }: Props =
    $props();

  const name = $derived(fullName(person, lang) || t(lang, 'tree.unknownName'));
  const dead = $derived(person.deceased || person.deathYear !== null);
  // The photo beside the text or, where that leaves the name too little
  // room, above it with everything centred.
  const stacked = $derived(metrics.stacked);
  const avatarX = $derived(stacked ? (box.width - metrics.avatar) / 2 : metrics.padding);
  const avatarY = $derived(stacked ? metrics.padding : (box.height - metrics.avatar) / 2);
  const textX = $derived(stacked ? box.width / 2 : metrics.padding + metrics.avatar + metrics.gap);
  const lineCount = $derived(fit.lines.length + (fit.years === '' ? 0 : 1));
  // Beside the photo the lines are one block, centred between top and bottom.
  const firstBaseline = $derived(
    (stacked
      ? metrics.padding + metrics.avatar + metrics.gap
      : (box.height - lineCount * metrics.lineHeight) / 2) +
      metrics.lineHeight * 0.76,
  );

  // A monogram as large as a portrait's face (0.38 of the tile), never under the names.
  const initialsPx = $derived(Math.max(metrics.fontPx, Math.round(metrics.avatar * 0.38)));

  // The mark of somebody who is in the tree more than once.
  const badge = $derived(badgeMetrics(metrics));
  const badgeText = $derived(`${box.copies}× ${t(lang, 'tree.duplicate.short')}`);
  const badgeWidth = $derived(Math.ceil(measure(badgeText, metrics.nameWeight, badge.fontPx)) + 16);

  const label = $derived(
    [
      name,
      fit.years.replace('†', `${t(lang, 'tree.deceased')} `).trim(),
      box.copies > 1 ? t(lang, 'tree.duplicate.label') : '',
    ]
      .filter((part) => part !== '')
      .join(', '),
  );

  function select(event: MouseEvent): void {
    // A plain click re-centres the tree here; with a modifier key the
    // browser may open the link in a new tab as usual.
    if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
      return;
    }
    event.preventDefault();
    onselect(person.id);
  }
</script>

<!-- The <g> carries the position: an <a> inside SVG takes no transform of its own. -->
<g transform="translate({box.x} {box.y})">
  <a
    class="card"
    class:focus={box.focus}
    class:dead
    class:stacked
    {href}
    aria-label={label}
    aria-current={box.focus ? 'true' : undefined}
    data-person={person.id}
    data-key={box.key}
    data-copies={box.copies}
    onclick={select}
  >
    {#if fit.truncated}<title>{name}</title>{/if}
    <rect class="frame" width={box.width} height={box.height} rx={metrics.cornerRadius} />
    {#if photoHref}
      <image
        class="photo"
        href={photoHref}
        x={avatarX}
        y={avatarY}
        width={metrics.avatar}
        height={metrics.avatar}
        preserveAspectRatio="xMidYMid slice"
        clip-path="url(#{clipId})"
      />
    {:else}
      <rect
        class="initials-box"
        x={avatarX}
        y={avatarY}
        width={metrics.avatar}
        height={metrics.avatar}
        rx={metrics.avatar * metrics.avatarRadius}
      />
      <text
        class="initials"
        x={avatarX + metrics.avatar / 2}
        y={avatarY + metrics.avatar / 2}
        font-size={initialsPx}
        text-anchor="middle"
        dominant-baseline="central"
        aria-hidden="true"
      >
        {initials(person, lang)}
      </text>
    {/if}
    {#each fit.lines as line, i (i)}
      <text
        class="name"
        x={textX}
        y={firstBaseline + i * metrics.lineHeight}
        font-size={metrics.fontPx}
      >
        {line}
      </text>
    {/each}
    {#if fit.years !== ''}
      <text
        class="years"
        x={textX}
        y={firstBaseline + fit.lines.length * metrics.lineHeight}
        font-size={fit.yearsFontPx}
      >
        {fit.years}
      </text>
    {/if}
    {#if box.copies > 1}
      <g class="twice" transform="translate({box.width - badgeWidth - 8} {-badge.overhang})">
        <title>{t(lang, 'tree.duplicate.label')}</title>
        <rect width={badgeWidth} height={badge.height} rx={badge.height / 2} />
        <text
          x={badgeWidth / 2}
          y={badge.height / 2}
          font-size={badge.fontPx}
          text-anchor="middle"
          dominant-baseline="central"
        >
          {badgeText}
        </text>
      </g>
    {/if}
  </a>
</g>

<!-- Every colour, weight and line width is a token of src/styles/tokens.css;
     the sizes come from card-metrics.ts, which reads its numbers there too. -->
<style>
  .card {
    cursor: pointer;
    outline: none;
  }

  .frame {
    fill: var(--tree-card-bg);
    stroke: var(--tree-card-border);
    stroke-width: var(--tree-card-border-width);
  }

  .focus .frame {
    fill: var(--tree-focus-bg);
    stroke: var(--tree-focus-border);
    stroke-width: var(--tree-focus-border-width);
  }

  .card:hover .frame {
    stroke: var(--tree-hover-border);
  }

  .card:focus-visible .frame {
    stroke: var(--tree-keyboard-border);
    stroke-width: var(--tree-focus-border-width);
    stroke-dasharray: 2 3;
  }

  .name {
    fill: var(--tree-name);
    font-weight: var(--tree-name-weight);
  }

  .stacked .name,
  .stacked .years {
    text-anchor: middle;
  }

  .years {
    fill: var(--tree-years);
    font-weight: var(--tree-text-weight);
  }

  .initials-box {
    fill: var(--tree-avatar-bg);
  }

  .initials {
    fill: var(--tree-avatar-text);
    font-weight: var(--tree-name-weight);
  }

  .twice rect {
    fill: var(--tree-badge-bg);
  }

  .twice text {
    fill: var(--tree-badge-text);
    font-weight: var(--tree-name-weight);
  }
</style>
