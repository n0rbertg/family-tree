<script lang="ts">
  // One relative as a big chip: photo or initials, name, years. A link:
  // pressing it goes to that person. The dead are marked by the dagger in
  // the years, never by fading. Drawn like a small card of the tree (white
  // mount, a quiet frame), so that the panel is not a column of heavy boxes.
  import { t, type Lang } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import { fullName, yearsText } from '../lib/tree/names';
  import Avatar from './Avatar.svelte';
  import Hyphenated from './Hyphenated.svelte';
  import Years from './Years.svelte';

  interface Props {
    person: Person;
    lang: Lang;
    /** With a photo or the initials, or a chip of text only (more to a row). */
    look?: 'photo' | 'text';
    href: string;
    photoHref: (photoId: string) => string;
    /** A plain click goes to the person without loading a page. */
    onselect?: ((event: MouseEvent, personId: string) => void) | undefined;
    /** One more line under the name, e.g. the date of a marriage. */
    detail?: string | undefined;
  }

  let { person, lang, look = 'photo', href, photoHref, onselect, detail }: Props = $props();

  const name = $derived(fullName(person, lang) || t(lang, 'tree.unknownName'));
  const years = $derived(yearsText(person));
</script>

<a
  class="chip"
  data-look={look}
  data-person={person.id}
  {href}
  onclick={onselect ? (event) => onselect(event, person.id) : undefined}
>
  {#if look === 'photo'}<Avatar {person} {lang} size="chip" {photoHref} />{/if}
  <span class="text">
    <span class="name"><Hyphenated text={name} /></span>
    {#if years !== ''}<span class="years"><Years {person} {lang} /></span>{/if}
    {#if detail}<span class="detail">{detail}</span>{/if}
  </span>
</a>

<style>
  .chip {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-width: 0;
    min-height: var(--target);
    padding: var(--space-1) var(--space-3) var(--space-1) var(--space-2);
    border: var(--border-width) solid var(--color-border-quiet);
    border-radius: var(--radius-chip);
    background: var(--color-field);
    color: var(--color-text);
    line-height: var(--leading-tight);
    text-decoration: none;
  }

  .chip[data-look='text'] {
    padding-inline: var(--space-3);
  }

  .text {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 var(--space-2);
    min-width: 0;
  }

  .name {
    min-width: 0;
    font-family: var(--font-tree);
    font-weight: var(--font-weight-heading);
    hyphens: manual;
    overflow-wrap: break-word;
  }

  /* Years stay together: "1912– †1987" never breaks after the dash. */
  .years {
    color: var(--color-text-soft);
    white-space: nowrap;
  }

  /* A line of its own under the name and the years. */
  .detail {
    flex-basis: 100%;
    color: var(--color-text-soft);
  }
</style>
