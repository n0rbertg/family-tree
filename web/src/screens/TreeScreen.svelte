<script lang="ts">
  // The one main screen: the tree
  // centred on a person. Wide: the side panel of that person beside it.
  // Phone: the peek bar under it, which opens the person's full sheet.
  //
  // Pressing anybody in the tree, or a relative's chip, glides that person
  // to the centre and puts their address in the address bar (onselect).
  import type { Snippet } from 'svelte';
  import LastChangeLine from '../components/LastChange.svelte';
  import SidePanel from '../components/SidePanel.svelte';
  import PeekBar from '../components/PeekBar.svelte';
  import { errorCode, type Api, type LastChange } from '../lib/api';
  import { format, t, type Lang } from '../lib/i18n';
  import { inApp, plainClick } from '../lib/links';
  import { factsOf, forget, panelNote, remember, type PanelMemory } from '../lib/panel-details';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';
  import { relativesOf } from '../lib/tree/relatives';
  import type { AddParentRequest } from '../lib/tree/events';
  import { everyone, setEveryone } from '../lib/tree/everyone.svelte';
  import { topolaEngine } from '../lib/tree/topola-engine';
  import TreeView from '../lib/tree/TreeView.svelte';

  interface Props {
    index: TreeIndex;
    focusId: string;
    lang: Lang;
    large: boolean;
    phone: boolean;
    treeHref: (personId: string) => string;
    personHref: (personId: string) => string;
    photoHref: (photoId: string) => string;
    /** Somebody was chosen: the tree centres on them. */
    onselect: (personId: string) => void;
    /** The person's own page (the full sheet on a phone); `at` 'note': opened at the note ("Tovább"). */
    onopen: (personId: string, at?: 'note') => void;
    /** For the panel's note and "Utolsó módosítás" line (`GET /api/people/{id}`). */
    api?: Pick<Api, 'person'> | undefined;
    /** The person's buttons in the panel (for accounts that may edit). */
    actions?: Snippet<[string]> | undefined;
    /** "Visszavonás" beside the last change. */
    undo?: Snippet<[LastChange, string]> | undefined;
    /** The session ended (401). */
    onsignedout?: (() => void) | undefined;
    /** A dashed "+ Apa hozzáadása" card of the tree was pressed (accounts that may edit). */
    onadd?: ((request: AddParentRequest) => void) | undefined;
    /** The address of "Rokon hozzáadása" for a person and a relation (the panel's "+ …" chips). */
    addHref?: ((personId: string, relation: 'father' | 'mother') => string) | undefined;
    /**
     * What the panel has learnt about people (lib/panel-details.ts), kept by
     * the shell so that it outlives a visit to a person page or Keresés, and
     * how to change it (also for an answer that comes after this screen left).
     */
    memory?: PanelMemory | undefined;
    onmemory?: ((change: (memory: PanelMemory) => PanelMemory) => void) | undefined;
    /** An answer said which revision the tree is at (a newer one: the tree is fetched again). */
    onrev?: ((rev: number) => void) | undefined;
  }

  let {
    index,
    focusId,
    lang,
    large,
    phone,
    treeHref,
    personHref,
    photoHref,
    onselect,
    onopen,
    api,
    actions,
    undo,
    onsignedout,
    onadd,
    addHref,
    memory: given,
    onmemory,
    onrev,
  }: Props = $props();

  // More or fewer generations: for as long as the screen is open.
  let generations: number | undefined = $state();

  const person = $derived(index.persons.get(focusId));
  const relatives = $derived(relativesOf(index, focusId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');

  // What the panel shows from `GET /api/people/{id}` (lib/panel-details.ts):
  // the note under the name and "Utolsó módosítás: Ön, ma 10:42" at its
  // foot. One request each time the panel has stayed on a person for a
  // moment (so that a quick run through the tree does not ask for every card
  // on the way), and again when the tree's revision changes (a save, an
  // undo, a change by somebody else). The answers are kept per person for
  // the signed-in visit (`memory`), but only for the first frame: back on
  // somebody already shown, the note is there at once and the fresh answer
  // replaces it (another member may have changed or deleted it since). An
  // answer about a newer revision than the tree's has the tree fetched
  // again. The tree says who has a note (`hasNote` of the tree's model), so the panel keeps the
  // note's room from the first frame and nothing under it moves when the
  // text comes, however late. The panel shows only what is kept under the
  // id of the person in it, so an answer that comes late never puts
  // somebody else's note under the name.
  let own = $state.raw<PanelMemory>(new Map());
  const memory = $derived(given ?? own);
  const keep = (change: (memory: PanelMemory) => PanelMemory): void => {
    if (onmemory) onmemory(change);
    else own = change(own);
  };
  /** The person whose last request failed (no answer since): no empty room for their note. */
  let failedFor = $state<string | null>(null);
  // 150 ms: well inside the 0.5 s glide of the tree, so that on a quick
  // connection the note is in before the eye turns to the panel.
  const ASK_AFTER_MS = 150;
  const rev = $derived(index.rev);
  $effect(() => {
    const id = focusId;
    const at = rev;
    if (!api || phone) return;
    let current = true;
    const timer = window.setTimeout(() => {
      api.person(id).then(
        (answer) => {
          // Kept even when the panel has moved on: it is about this person only.
          if (answer.person.id !== id) return;
          const facts = factsOf(answer, at);
          keep((kept) => remember(kept, id, facts));
          if (failedFor === id) failedFor = null;
          onrev?.(answer.rev);
        },
        (error: unknown) => {
          // A failed answer shows no note (and no line), as before nothing else.
          keep((kept) => forget(kept, id, at));
          if (!current) return;
          failedFor = id;
          if (errorCode(error) === 'not-signed-in') onsignedout?.();
        },
      );
    }, ASK_AFTER_MS);
    return () => {
      current = false;
      window.clearTimeout(timer);
    };
  });
  const shown = $derived(memory.get(focusId) ?? null);
  const shownChange = $derived(shown?.change ?? null);
  const note = $derived(
    panelNote(shown ?? undefined, person?.hasNote === true, rev, failedFor === focusId),
  );

  function chip(event: MouseEvent, personId: string): void {
    if (!plainClick(event)) return;
    event.preventDefault();
    onselect(personId);
  }
</script>

{#snippet panelActions()}
  {#if actions}{@render actions(focusId)}{/if}
{/snippet}

{#snippet panelChange()}
  {#if shownChange}<LastChangeLine change={shownChange} {lang} person={focusId} {undo} />{/if}
{/snippet}

<div class="screen" data-phone={phone}>
  <h1 class="visually-hidden" tabindex="-1">{format(lang, 'tree.title', { name })}</h1>
  <div class="tree">
    <TreeView
      {index}
      {focusId}
      {lang}
      textScale={large ? 1.25 : 1}
      {generations}
      engine={topolaEngine}
      {photoHref}
      personHref={treeHref}
      onfocus={onselect}
      {onadd}
      ongenerations={(next) => (generations = next)}
      everyone={everyone.on}
      oneveryone={setEveryone}
    />
  </div>
  {#if person}
    {#if phone}
      <div class="peek">
        <PeekBar
          {person}
          {lang}
          href={personHref(person.id)}
          {photoHref}
          onopen={inApp(() => onopen(person.id))}
        />
      </div>
    {:else}
      <div class="side">
        <SidePanel
          {person}
          {relatives}
          {lang}
          pageHref={personHref(person.id)}
          personHref={treeHref}
          {photoHref}
          onopen={inApp(() => onopen(person.id))}
          onselect={chip}
          actions={actions ? panelActions : undefined}
          addHref={addHref ? (parent) => addHref(person.id, parent) : undefined}
          onadd={onadd
            ? (event, parent) => {
                if (!plainClick(event)) return;
                event.preventDefault();
                onadd({ ghost: parent, childId: person.id, familyId: null });
              }
            : undefined}
          lastChange={shownChange ? panelChange : undefined}
          note={note.text}
          notePending={note.pending}
          onnote={inApp(() => onopen(person.id, 'note'))}
        />
      </div>
    {/if}
  {/if}
</div>

<style>
  .screen {
    display: grid;
    grid-template:
      'tree side' minmax(0, 1fr)
      / minmax(0, 1fr) var(--panel-width);
    height: 100%;
    min-height: 0;
  }

  .screen[data-phone='true'] {
    grid-template:
      'tree' minmax(0, 1fr)
      'peek' auto
      / minmax(0, 1fr);
  }

  .tree {
    grid-area: tree;
    min-width: 0;
    min-height: 0;
  }

  .side {
    display: grid;
    grid-area: side;
    grid-template: minmax(0, 1fr) / minmax(0, 1fr);
    min-width: 0;
    min-height: 0;
  }

  .peek {
    grid-area: peek;
  }

  /* The open "Nézet" sheet keeps the peek bar on screen, so that "Nézet"
     stays where it was pressed and a second press there closes the sheet
     (the sheet scrolls inside, TreeView.svelte). Only where even one row of
     the sheet would not show beside the edges and the tree's strip (under
     360 px wide, and under 545 px of height at A or 619 px at A+) does the
     peek bar step aside while the sheet is open; "Nézet" moves down there.
     Under 501 px the bars scroll with the page and the tree has its room. */
  @media (max-width: 359px) and (min-height: 501px) and (max-height: 544px) {
    .screen[data-phone='true']:has(:global(.bar[data-view='true'])) .peek {
      display: none;
    }
  }

  @media (max-width: 359px) and (min-height: 501px) and (max-height: 618px) {
    :global(:root[data-text-size='large'])
      .screen[data-phone='true']:has(:global(.bar[data-view='true']))
      .peek {
      display: none;
    }
  }
</style>
