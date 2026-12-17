<script lang="ts">
  // The photos of a person on their page:
  // every photo as a picture big enough to see and to press, in the
  // person's order (the main one first, marked "Fő kép"), each leading to
  // the photo large at its own address; for an account that may edit, the
  // dashed "Fénykép hozzáadása" tile at the end. A picture still loading
  // shows the paper of its box, one that cannot be loaded says so in the
  // same box: nothing on the page moves either way.
  import { format, t, type Lang } from '../lib/i18n';
  import PhotoIcon from './icons/PhotoIcon.svelte';

  interface Props {
    lang: Lang;
    photos: readonly string[];
    /** The address of a photo's small version (`/thumb`). */
    thumbHref: (photoId: string) => string;
    /** The address of the photo large. */
    viewHref: (photoId: string) => string;
    /** A plain click on a photo. */
    onview?: ((event: MouseEvent, photoId: string) => void) | undefined;
    /** "Fénykép hozzáadása" (accounts that may edit, not while the tree is read-only). */
    addHref?: string | undefined;
    onadd?: ((event: MouseEvent) => void) | undefined;
    level?: 2 | 3;
  }

  let { lang, photos, thumbHref, viewHref, onview, addHref, onadd, level = 2 }: Props = $props();

  /** The photos whose picture could not be loaded. */
  let broken = $state<Record<string, true>>({});
</script>

{#if photos.length > 0 || addHref}
  <section class="gallery" data-photos={photos.length}>
    <svelte:element this={`h${level}`} class="label">{t(lang, 'person.photos')}</svelte:element>
    <ul>
      {#each photos as photo, i (photo)}
        <li data-photo={photo} data-main={i === 0}>
          <a
            class="tile"
            href={viewHref(photo)}
            onclick={onview ? (event) => onview(event, photo) : undefined}
          >
            {#if broken[photo]}
              <span class="broken">{t(lang, 'photo.gallery.broken')}</span>
              <span class="visually-hidden">
                {format(lang, 'photo.gallery.item', { n: i + 1 })}
              </span>
            {:else}
              <img
                src={thumbHref(photo)}
                alt={format(lang, 'photo.gallery.item', { n: i + 1 })}
                loading="lazy"
                onerror={() => (broken = { ...broken, [photo]: true })}
              />
            {/if}
          </a>
          {#if i === 0}<p class="main">{t(lang, 'photo.gallery.main')}</p>{/if}
        </li>
      {/each}
      {#if addHref}
        <li>
          <a class="tile add" href={addHref} onclick={onadd} data-action="photo-tile">
            <PhotoIcon /><span>{t(lang, 'action.addPhoto')}</span>
          </a>
        </li>
      {/if}
    </ul>
  </section>
{/if}

<style>
  .gallery {
    display: grid;
    gap: var(--space-2);
  }

  .label {
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  ul {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: grid;
    align-content: start;
    gap: var(--space-1);
  }

  /* One size for every tile, loaded or not: the page never jumps. */
  .tile {
    display: grid;
    place-items: center;
    width: 9rem;
    height: 11.25rem;
    overflow: hidden;
    border-radius: var(--radius-chip);
    background: var(--color-avatar-bg);
    color: var(--color-text);
    text-decoration: none;
  }

  .tile img {
    display: block;
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: 50% 20%;
  }

  .broken {
    padding: var(--space-2);
    background: var(--color-surface);
    text-align: center;
  }

  .main {
    margin: 0;
    font-weight: var(--font-weight-strong);
  }

  /* The dashed invitation, drawn like "+ Apa hozzáadása" (one look for every "+ add"). */
  .add {
    align-content: center;
    gap: var(--space-2);
    padding: var(--space-2);
    border: var(--border-width) dashed var(--tree-ghost-border);
    background: var(--tree-ghost-bg);
    color: var(--tree-ghost-text);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-align: center;
  }
</style>
