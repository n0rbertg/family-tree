<script lang="ts">
  // The phone's three-button bar: Kezdőlap · Keresés · Előző, icon over word.
  import { t, type Lang } from '../lib/i18n';
  import BackIcon from './icons/BackIcon.svelte';
  import HomeIcon from './icons/HomeIcon.svelte';
  import SearchIcon from './icons/SearchIcon.svelte';

  interface Props {
    lang: Lang;
    homeHref: string;
    searchHref: string;
    canGoBack?: boolean;
    onhome?: ((event: MouseEvent) => void) | undefined;
    onsearch?: ((event: MouseEvent) => void) | undefined;
    onback: () => void;
  }

  let { lang, homeHref, searchHref, canGoBack = true, onhome, onsearch, onback }: Props = $props();
</script>

<nav class="bottom" aria-label={t(lang, 'bar.label')}>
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

<style>
  /* Targets keep 8 px or more apart: a band of the bar above the buttons
     (between them and the peek bar) and a gap between them, with the ruled
     line in its middle. The band is taken from the buttons' own height, so
     the tree keeps its room. */
  .bottom {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    column-gap: var(--space-2);
    padding-top: var(--space-2);
    border-top: var(--border-width-rule) solid var(--color-bar-border);
    background: var(--color-bar-bg);
    color: var(--color-bar-text);
  }

  .item {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    position: relative;
    min-height: var(--target);
    /* Room under the word for the whole height of its font (taller than
       its line): at A+ it would otherwise reach 3 px below the window and
       make the page scroll. */
    padding: 0 var(--space-1) 0.15em;
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    font-size: var(--text-bar);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-decoration: none;
    cursor: pointer;
  }

  /* Nowhere to go back to: a dotted frame (a shape, not only a paler colour). */
  .item:disabled {
    border: var(--border-width) dotted var(--color-control-off-border);
    border-radius: var(--radius-control);
    color: var(--color-control-off-text);
    font-weight: var(--font-weight-body);
    cursor: default;
  }

  .item + .item::before {
    position: absolute;
    inset-block: var(--space-1);
    inset-inline-start: calc(-0.5 * var(--space-2) - var(--border-width-rule) / 2);
    border-inline-start: var(--border-width-rule) solid var(--color-bar-border);
    content: '';
  }

  .item:focus-visible {
    outline-offset: calc(-1 * var(--focus-ring-width) - 2px);
  }
</style>
