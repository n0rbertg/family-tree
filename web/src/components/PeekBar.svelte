<script lang="ts">
  // The phone's "peek" bar: who is selected, above the bottom bar.
  // Pressing it opens the full sheet of that person. The name stands on two
  // lines in the order of the language (Hungarian: the surname on the
  // first, the given names on the second), and a line that is too long ends
  // in "…": no word is broken in the middle here. The sheet has the whole
  // name, and screen readers get it from this bar too.
  import { t, type Lang } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import { fullName, nameLines, yearsText } from '../lib/tree/names';
  import Avatar from './Avatar.svelte';
  import OpenIcon from './icons/OpenIcon.svelte';
  import Years from './Years.svelte';

  interface Props {
    person: Person;
    lang: Lang;
    /** The address of the person's full sheet. */
    href: string;
    photoHref: (photoId: string) => string;
    /** A plain click opens the sheet without loading a page. */
    onopen?: ((event: MouseEvent) => void) | undefined;
  }

  let { person, lang, href, photoHref, onopen }: Props = $props();

  const lines = $derived.by(() => {
    const found = nameLines(person, lang);
    return found.length > 0 ? found : [t(lang, 'tree.unknownName')];
  });
  const name = $derived(fullName(person, lang) || t(lang, 'tree.unknownName'));
  const years = $derived(yearsText(person));
</script>

<a class="peek" {href} onclick={onopen} data-person={person.id}>
  <Avatar {person} {lang} size="peek" {photoHref} />
  <span class="who">
    <span class="name" aria-hidden="true">
      {#each lines as line, i (i)}<span class="line">{line}</span>{/each}
    </span>
    <span class="visually-hidden">{name}</span>
    {#if years !== ''}<span class="years"><Years {person} {lang} /></span>{/if}
  </span>
  <span class="open"><OpenIcon /><span>{t(lang, 'person.open')}</span></span>
</a>

<style>
  .peek {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-height: var(--target);
    padding: var(--space-2) var(--space-3);
    border-top: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
    box-shadow: var(--shadow-raised);
    color: var(--color-text);
    text-decoration: none;
  }

  .who {
    display: grid;
    flex: 1;
    grid-template-columns: minmax(0, 1fr);
    min-width: 0;
    line-height: var(--leading-tight);
  }

  .name {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    font-family: var(--font-tree);
    font-weight: var(--font-weight-heading);
  }

  /* One line each; what does not fit ends in "…". */
  .line {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .years {
    color: var(--color-text-soft);
    white-space: nowrap;
  }

  .open {
    display: inline-flex;
    flex: none;
    flex-direction: column;
    align-items: center;
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  .peek:focus-visible {
    outline-offset: calc(-1 * var(--focus-ring-width) - 2px);
  }
</style>
