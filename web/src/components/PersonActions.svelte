<script lang="ts">
  // The buttons of a person (Edit · Add photo · Add relative: three labelled
  // buttons, nothing hidden behind a menu), each an icon with its word, in
  // the side panel, on
  // the person page and on the phone's sheet. Only what works is shown:
  // "Szerkesztés" for an account that may edit. While the tree is read-only
  // ("needs-admin") the buttons give way to a short explanation. A viewer
  // gets no buttons at all (the screens leave this out for them).
  import type { Snippet } from 'svelte';
  import { t, type Lang } from '../lib/i18n';
  import { inApp } from '../lib/links';
  import EditIcon from './icons/EditIcon.svelte';

  interface Props {
    lang: Lang;
    readOnly: boolean;
    /** The address of the form "Adatok módosítása". */
    editHref: string;
    onedit: () => void;
    /** Further buttons (adding a relative, a photo), after Szerkesztés. */
    more?: Snippet | undefined;
  }

  let { lang, readOnly, editHref, onedit, more }: Props = $props();
</script>

{#if readOnly}
  <p class="read-only" data-read-only>{t(lang, 'edit.readOnly')}</p>
{:else}
  <div class="person-actions">
    <a class="d-btn d-btn-wide" href={editHref} onclick={inApp(onedit)} data-action="edit">
      <EditIcon /><span>{t(lang, 'action.edit')}</span>
    </a>
    {#if more}{@render more()}{/if}
  </div>
{/if}

<style>
  /* 13.5 px at A between big buttons: never two pressed at once. */
  .person-actions {
    display: grid;
    gap: var(--space-3);
  }

  .read-only {
    margin: 0;
    color: var(--color-text-soft);
  }
</style>
