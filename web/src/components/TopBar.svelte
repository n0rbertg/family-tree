<script lang="ts">
  // The always-visible bar: Kezdőlap · Keresés · Előző ·
  // Magyar | English · A / A+, icons with words. On a phone it is a slim
  // strip with the two switches only; the three buttons are in the bottom
  // bar there (BottomBar.svelte).
  //
  // A wide bar that does not fit its window (A+ on a 1024–1152 px monitor)
  // gives way in steps: first the brand goes, then
  // the words go under their icons, and last (A+ in a window of 700–900 px:
  // a phone held sideways, a PC zoomed to 150 %) the two switches go to a
  // second row, with the words beside their icons again. Measured, not
  // guessed: the words are longer in Hungarian than in English, and twice
  // as long at A+.
  import { tick } from 'svelte';
  import type { TextSize } from '../lib/api';
  import { t, type Lang } from '../lib/i18n';
  import BackIcon from './icons/BackIcon.svelte';
  import HomeIcon from './icons/HomeIcon.svelte';
  import SearchIcon from './icons/SearchIcon.svelte';
  import TreeIcon from './icons/TreeIcon.svelte';
  import Switch from './Switch.svelte';

  type Fallback = 'none' | 'no-brand' | 'under' | 'two-rows';

  interface Props {
    lang: Lang;
    textSize: TextSize;
    /** The phone's strip instead of the full bar. */
    slim: boolean;
    homeHref: string;
    searchHref: string;
    /** Whether "Előző" leads anywhere; switched off otherwise. */
    canGoBack?: boolean;
    /** The brand at the start of the wide bar; left out by the design's "brand: hidden". */
    brand?: boolean;
    /** The words beside their icons, or under them (the design's `barLabels`). */
    labels?: 'beside' | 'under';
    /** Whether the bar gives way when it does not fit (false: one fixed arrangement). */
    adapt?: boolean;
    /** Kezdőlap and Keresés are links; a plain click calls these instead of loading a page. */
    onhome?: ((event: MouseEvent) => void) | undefined;
    onsearch?: ((event: MouseEvent) => void) | undefined;
    onback: () => void;
    onlang: (lang: Lang) => void;
    onsize: (size: TextSize) => void;
  }

  let {
    lang,
    textSize,
    slim,
    homeHref,
    searchHref,
    canGoBack = true,
    brand = true,
    labels = 'beside',
    adapt = true,
    onhome,
    onsearch,
    onback,
    onlang,
    onsize,
  }: Props = $props();

  let bar: HTMLElement | undefined = $state();
  let fallback = $state<Fallback>('none');

  const showBrand = $derived(brand && fallback === 'none');
  const wordsUnder = $derived(labels === 'under' || fallback === 'under');

  // Each step is tried in turn, widest first, whenever the window, the
  // language or the text size changes.
  async function fit(): Promise<void> {
    if (!bar || slim || !adapt) {
      fallback = 'none';
      return;
    }
    for (const step of ['none', 'no-brand', 'under', 'two-rows'] as const) {
      fallback = step;
      await tick();
      if (!bar || bar.scrollWidth <= bar.clientWidth + 1) return;
    }
  }

  $effect(() => {
    void lang;
    void textSize;
    void slim;
    const element = bar;
    if (!element) return;
    let width = element.clientWidth;
    void fit();
    const observer = new ResizeObserver(() => {
      if (element.clientWidth === width) return;
      width = element.clientWidth;
      void fit();
    });
    observer.observe(element);
    // The web fonts are wider than nothing: measure again once they are in.
    void document.fonts.ready.then(() => fit());
    return () => observer.disconnect();
  });
</script>

<header
  class="bar"
  bind:this={bar}
  data-slim={slim}
  data-labels={wordsUnder ? 'under' : 'beside'}
  data-fallback={fallback}
>
  {#if !slim}
    {#if showBrand}
      <span class="brand"><TreeIcon />{t(lang, 'site.name')}</span>
    {/if}
    <nav class="main" aria-label={t(lang, 'bar.label')}>
      <a class="item" href={homeHref} onclick={onhome}>
        <HomeIcon /><span>{t(lang, 'bar.home')}</span>
      </a>
      <a class="item" href={searchHref} onclick={onsearch}>
        <SearchIcon /><span>{t(lang, 'bar.search')}</span>
      </a>
      <button type="button" class="item" disabled={!canGoBack} onclick={onback}>
        <BackIcon /><span>{t(lang, 'bar.back')}</span>
      </button>
    </nav>
  {/if}
  <div class="settings">
    <Switch
      label={t(lang, 'lang.label')}
      choices={[
        { value: 'hu', text: t('hu', 'lang.hu'), lang: 'hu' },
        { value: 'en', text: t('en', 'lang.en'), lang: 'en' },
      ]}
      value={lang}
      compact={slim}
      onchoose={(value) => onlang(value === 'en' ? 'en' : 'hu')}
    />
    <Switch
      label={t(lang, 'bar.textSize')}
      choices={[
        { value: 'normal', text: 'A', label: t(lang, 'bar.textSize.normal') },
        { value: 'large', text: 'A+', label: t(lang, 'bar.textSize.large') },
      ]}
      value={textSize}
      compact={slim}
      onchoose={(value) => onsize(value === 'large' ? 'large' : 'normal')}
    />
  </div>
</header>

<style>
  .bar {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    padding: var(--space-2) var(--space-4);
    border-bottom: var(--border-width-rule) solid var(--color-bar-border);
    background: var(--color-bar-bg);
    box-shadow: var(--shadow-bar);
    color: var(--color-bar-text);
    font-size: var(--text-bar);
  }

  /* Room above and below the switches for their whole focus ring (and so
     8 px or more to whatever is under the strip). */
  .bar[data-slim='true'] {
    gap: var(--space-2);
    padding: calc(var(--focus-ring-width) + var(--focus-ring-offset) + 2px) var(--space-2);
  }

  /* A bar that gave way keeps its gaps at 8 px or more, but no wider. */
  .bar[data-fallback='under'],
  .bar[data-fallback='two-rows'] {
    gap: var(--space-3);
    padding-inline: var(--space-3);
  }

  /* The last step: the switches on a row of their own under the buttons. */
  .bar[data-fallback='two-rows'] {
    flex-wrap: wrap;
  }

  .bar[data-fallback='two-rows'] .settings {
    flex-basis: 100%;
    flex-wrap: wrap;
  }

  .brand {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: var(--space-2);
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
    white-space: nowrap;
  }

  .main {
    display: flex;
    flex: none;
    gap: var(--space-3);
  }

  .item {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    min-width: var(--target);
    min-height: var(--target);
    padding: var(--space-1) var(--space-4);
    border: var(--border-width) solid var(--color-bar-border);
    border-radius: var(--radius-control);
    background: transparent;
    color: inherit;
    font: inherit;
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-decoration: none;
    white-space: nowrap;
    cursor: pointer;
  }

  /* Nowhere to go back to: a dotted frame, the words keep their place. */
  .item:disabled {
    border-style: dotted;
    border-color: var(--color-control-off-border);
    color: var(--color-control-off-text);
    font-weight: var(--font-weight-body);
    cursor: default;
  }

  .bar[data-labels='under'] .item {
    flex-direction: column;
    gap: 0;
    min-width: 6.5rem;
    padding-inline: var(--space-2);
  }

  .settings {
    display: flex;
    flex: 1 0 auto;
    align-items: center;
    justify-content: flex-end;
    gap: var(--space-4);
  }

  .bar[data-fallback='under'] .settings,
  .bar[data-fallback='two-rows'] .settings {
    gap: var(--space-3);
  }

  /* The strip: language at the start, text size at the end; on two rows
     when the window is too narrow for both (A+ at 320 px). */
  .bar[data-slim='true'] .settings {
    flex: 1 1 auto;
    min-width: 0;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: var(--space-2);
  }
</style>
