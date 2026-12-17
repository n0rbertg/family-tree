<script lang="ts">
  // "Utolsó módosítás: Ön, ma 10:42": who changed this person last, and
  // when, in the browser's own time zone (lib/last-change.ts). `undo` is the
  // "Visszavonás" button beside it, shown only when the change is the
  // caller's own latest one; no dash between them: the button's frame
  // separates, and a dash would be left hanging when the button wraps.
  import type { Snippet } from 'svelte';
  import type { LastChange } from '../lib/api';
  import type { Lang } from '../lib/i18n';
  import { lastChangeText, offersUndo } from '../lib/last-change';

  interface Props {
    change: LastChange;
    lang: Lang;
    /** The person whose line it is (their id). */
    person: string;
    /** The undo button, for the change and the person. */
    undo?: Snippet<[LastChange, string]> | undefined;
  }

  let { change, lang, person, undo }: Props = $props();

  const line = $derived(lastChangeText(change, lang));
</script>

{#if line !== ''}
  <p class="change" data-change={change.seq}>
    <span class="what">{line}</span>
    {#if undo && offersUndo(change)}{@render undo(change, person)}{/if}
  </p>
{/if}

<style>
  .change {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
    margin: 0;
    line-height: var(--leading-tight);
  }

  .what {
    min-width: 0;
    color: var(--color-text-soft);
  }
</style>
