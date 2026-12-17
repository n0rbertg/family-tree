<script lang="ts">
  // The photo of a person, or the initials where there is none.
  import type { Lang } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import { initials } from '../lib/tree/names';

  interface Props {
    person: Person;
    lang: Lang;
    /** Which of the avatar sizes of the tokens: --avatar-chip, -peek, -panel, -page. */
    size: 'chip' | 'peek' | 'panel' | 'page';
    /** The address of a photo by its id. */
    photoHref: (photoId: string) => string;
    /** In a long list: the photo is fetched only when it comes near the window. */
    lazy?: boolean;
  }

  let { person, lang, size, photoHref, lazy = false }: Props = $props();
</script>

{#if person.photo}
  <img
    class="avatar"
    data-size={size}
    src={photoHref(person.photo)}
    alt=""
    loading={lazy ? 'lazy' : 'eager'}
  />
{:else}
  <span class="avatar initials" data-size={size} aria-hidden="true">{initials(person, lang)}</span>
{/if}

<style>
  .avatar {
    display: block;
    flex: none;
    width: var(--side);
    height: var(--side);
    border-radius: var(--radius-avatar);
    background: var(--color-avatar-bg);
    object-fit: cover;
    /* The portraits have the face in the upper half. */
    object-position: 50% 20%;
  }

  /* A monogram in the font of names, as large as on the tree's cards (0.38
     of the side), so that a tile without a photo weighs like a portrait. */
  .initials {
    display: grid;
    place-items: center;
    color: var(--color-avatar-text);
    font-family: var(--font-tree);
    font-size: max(1rem, calc(var(--side) * 0.38));
    font-weight: var(--font-weight-heading);
    line-height: 1;
  }

  .avatar[data-size='chip'] {
    --side: var(--avatar-chip);
  }

  .avatar[data-size='peek'] {
    --side: var(--avatar-peek);
  }

  .avatar[data-size='panel'] {
    --side: var(--avatar-panel);
  }

  /* The large portrait of the person page is upright, like the old photos. */
  .avatar[data-size='page'] {
    --side: var(--avatar-page);

    height: calc(var(--side) * 1.25);
  }
</style>
