<script lang="ts">
  // The full sheet of a phone: it covers the tree and has a visible
  // "✕ Bezárás" at the top that stays there while the sheet scrolls.
  import type { Snippet } from 'svelte';
  import { t, type Lang } from '../lib/i18n';
  import CloseIcon from './icons/CloseIcon.svelte';

  interface Props {
    lang: Lang;
    /** What the sheet is, for screen readers (the person's name, the form's title). */
    label: string;
    /** Where "Bezárás" leads: the tree. */
    closeHref: string;
    /** A plain click on "Bezárás" closes the sheet without loading a page. */
    onclose?: ((event: MouseEvent) => void) | undefined;
    /** The Escape key: the same as "Bezárás". */
    onescape?: (() => void) | undefined;
    /**
     * Exactly the height of the window, for a screen that scrolls inside
     * (a form whose Mentés row stays below the fields); otherwise the sheet
     * grows with its content and the page scrolls.
     */
    fill?: boolean;
    children: Snippet;
  }

  let { lang, label, closeHref, onclose, onescape, fill = false, children }: Props = $props();

  function keydown(event: KeyboardEvent): void {
    if (event.key !== 'Escape' || event.defaultPrevented || !onescape) return;
    event.preventDefault();
    onescape();
  }
</script>

<svelte:window onkeydown={keydown} />

<div class="sheet" role="dialog" aria-label={label} data-fill={fill}>
  <header class="top" data-cover="top">
    <a class="close" href={closeHref} onclick={onclose}>
      <CloseIcon /><span>{t(lang, 'person.close')}</span>
    </a>
  </header>
  {@render children()}
</div>

<style>
  .sheet {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr) auto;
    min-height: 100vh;
    min-height: 100dvh;
    background: var(--color-surface);
  }

  .sheet[data-fill='true'] {
    height: 100vh;
    height: 100dvh;
    min-height: 0;
  }

  .top {
    display: flex;
    position: sticky;
    top: 0;
    z-index: 1;
    justify-content: flex-end;
    /* Room for the whole focus ring of "Bezárás". */
    padding: calc(var(--focus-ring-width) + var(--focus-ring-offset) + 2px) var(--space-2);
    border-bottom: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
  }

  .close {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    min-width: var(--target);
    min-height: var(--target);
    padding: var(--space-2) var(--space-4);
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-decoration: none;
  }
  /* A short window (a phone held sideways or with its keyboard open, a page
     zoomed far in): the page scrolls as a whole, "Bezárás" with it (as the
     bars of the wide screen do), so that it never
     lies over what is being read or typed. */
  @media (max-height: 500px) {
    .sheet[data-fill='true'] {
      height: auto;
      min-height: 100vh;
      min-height: 100dvh;
    }

    /* After the rule above, which it overrides. */
    .top {
      position: static;
    }
  }
</style>
