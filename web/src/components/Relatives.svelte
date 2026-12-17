<script lang="ts">
  // The relatives of a person in four groups of chips: parents, partner(s),
  // children, siblings. Where a parent is not recorded and adding is
  // possible (`addHref`), a dashed "+ Apa hozzáadása" chip stands
  // in their place, like the dashed card in the tree.
  import { t, type Lang, type MessageKey } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import type { Relatives } from '../lib/tree/relatives';
  import AddChip from './AddChip.svelte';
  import RelativeChip from './RelativeChip.svelte';

  interface Props {
    relatives: Relatives;
    lang: Lang;
    /** One chip per row (the side panel) or as many as fit (the person page). */
    columns: 'one' | 'many';
    look?: 'photo' | 'text';
    personHref: (personId: string) => string;
    photoHref: (photoId: string) => string;
    onselect?: ((event: MouseEvent, personId: string) => void) | undefined;
    /**
     * Where "+ Apa hozzáadása" leads (one address, or one per parent);
     * without it no such chip is shown.
     */
    addHref?: string | ((parent: 'father' | 'mother') => string) | undefined;
    /** A plain click on a "+ … hozzáadása" chip. */
    onadd?: ((event: MouseEvent, parent: 'father' | 'mother') => void) | undefined;
    /** A line under some relatives' names, by their id (the date of a marriage). */
    details?: ReadonlyMap<string, string> | undefined;
    /** The level of the groups' headings: under the page's h1 (2) or the panel's h2 (3). */
    level?: 2 | 3;
  }

  let {
    relatives,
    lang,
    columns,
    look = 'photo',
    personHref,
    photoHref,
    onselect,
    addHref,
    onadd,
    details,
    level = 3,
  }: Props = $props();

  type Group = [MessageKey, Person[], ('father' | 'mother')[]];

  const groups = $derived(
    (
      [
        ['person.parents', relatives.parents, addHref ? relatives.missingParents : []],
        [
          relatives.partners.length > 1 ? 'person.partners' : 'person.partner',
          relatives.partners,
          [],
        ],
        ['person.children', relatives.children, []],
        ['person.siblings', relatives.siblings, []],
      ] satisfies Group[]
    ).filter(([, people, missing]) => people.length + missing.length > 0),
  );
</script>

<div class="relatives" data-columns={columns} data-look={look}>
  {#each groups as [title, people, missing] (title)}
    <section class="group" data-group={title}>
      <svelte:element this={`h${level}`} class="label">{t(lang, title)}</svelte:element>
      <ul>
        {#each people as person (person.id)}
          <li>
            <RelativeChip
              {person}
              {lang}
              {look}
              href={personHref(person.id)}
              {photoHref}
              {onselect}
              detail={details?.get(person.id)}
            />
          </li>
        {/each}
        {#if addHref}
          {#each missing as parent (parent)}
            <li>
              <AddChip
                href={typeof addHref === 'string' ? addHref : addHref(parent)}
                onclick={onadd ? (event) => onadd(event, parent) : undefined}
                text={t(
                  lang,
                  parent === 'father' ? 'tree.ghost.addFather' : 'tree.ghost.addMother',
                )}
              />
            </li>
          {/each}
        {/if}
      </ul>
    </section>
  {/each}
</div>

<style>
  .relatives {
    display: grid;
    gap: var(--space-4);
  }

  .group {
    display: grid;
    gap: var(--space-2);
  }

  .label {
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  /* 13.5 px between chips at A: room for an unsteady finger. */
  ul {
    display: grid;
    gap: var(--space-3);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .relatives[data-columns='many'] ul {
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 15rem), 1fr));
  }

  /* Chips of text only are as wide as their name, several to a row. */
  .relatives[data-look='text'] ul {
    display: flex;
    flex-wrap: wrap;
  }

  li {
    display: grid;
    min-width: 0;
  }
</style>
