<script lang="ts">
  // The side panel of the selected person on a wide screen, beside the tree
  // (the one main screen): photo, name, years, relatives as big chips; the
  // name and photo lead to the person's own page, and say so in words
  // ("Adatlap megnyitása"), as the phone's peek bar does. The name is the
  // panel's heading; the groups of relatives are headings under it.
  //
  // The panel scrolls as one piece, and what is at its foot stays in view
  // while it does: the person's buttons and the last change where the panel
  // is tall enough (44rem, so it depends on the text size too), the buttons
  // alone where it is not. Above them a line says which groups of relatives
  // are further down ("Lejjebb: 3 gyermek, 2 testvér"): every group whose
  // first chip is not wholly in view.
  //
  // Where the panel is so low for its text size (38rem: A+ in a window of
  // 800 px) that the buttons would leave room for less than one relative,
  // the buttons do not stick: they come right under the name and its note,
  // as on the phone's sheet, and the relatives follow; only the "Lejjebb"
  // line sticks. (They are in the page twice, and only
  // the one that fits is shown, so that the order of the page and of the
  // Tab key is the order on the screen.)
  //
  // The buttons (Szerkesztés · Fénykép hozzáadása · Rokon hozzáadása) and the
  // last change come through `actions` and `lastChange`; without them the
  // foot holds only the "Lejjebb" line, when there is one.
  //
  // The person's note ("Megjegyzés") stands
  // right under the name, above the relatives (and above the buttons of a low
  // panel), as on the phone's sheet: its first three lines (two at A+ and
  // in a low panel), and "Tovább" beside the heading, which opens the person
  // page at the whole note. "Tovább" is there only when the browser really
  // cut the text (measured, not guessed from its length: again when the
  // fonts are in, the panel changes size or the text size changes). The
  // block always has the same height (the heading row as high as "Tovább",
  // the lines of the text kept even for a shorter note), and the tree says
  // who has a note before the text comes (`notePending`), so the relatives
  // under it never move when the text comes or "Tovább" appears. No note, or
  // only white space: nothing at all, not even the heading.
  //
  // In a low panel the buttons are under the name and the foot does not
  // stick; its "Lejjebb: …" line still does, whenever a group of relatives
  // starts below the panel's edge.
  import type { Snippet } from 'svelte';
  import { format, t, type Lang, type MessageKey } from '../lib/i18n';
  import type { Person } from '../lib/tree/model';
  import { fullName, yearsText } from '../lib/tree/names';
  import { marriedName, type Relatives as RelativesOfPerson } from '../lib/tree/relatives';
  import Avatar from './Avatar.svelte';
  import Hyphenated from './Hyphenated.svelte';
  import DownIcon from './icons/DownIcon.svelte';
  import OpenIcon from './icons/OpenIcon.svelte';
  import Relatives from './Relatives.svelte';
  import Years from './Years.svelte';

  interface Props {
    person: Person;
    relatives: RelativesOfPerson;
    lang: Lang;
    /** The address of the person's own page. */
    pageHref: string;
    personHref: (personId: string) => string;
    photoHref: (photoId: string) => string;
    /** A plain click on the name or photo opens the person page without loading a page. */
    onopen?: ((event: MouseEvent) => void) | undefined;
    /** A plain click on a relative's chip. */
    onselect?: ((event: MouseEvent, personId: string) => void) | undefined;
    /** Which side of the tree the panel stands on (its rule is on the other). */
    side?: 'right' | 'left';
    /** The photo beside the name, or above it. */
    photo?: 'beside' | 'above';
    look?: 'photo' | 'text';
    /** Where "+ Apa hozzáadása" leads; without it there is no such chip. */
    addHref?: string | ((parent: 'father' | 'mother') => string) | undefined;
    /** A plain click on a "+ … hozzáadása" chip. */
    onadd?: ((event: MouseEvent, parent: 'father' | 'mother') => void) | undefined;
    /** The person's buttons. */
    actions?: Snippet | undefined;
    /** "Utolsó módosítás: …" with its "Visszavonás". */
    lastChange?: Snippet | undefined;
    /** The person's note, as text ('' for none: nothing is shown). */
    note?: string;
    /** The person has a note whose text is not in yet: its room is kept, empty. */
    notePending?: boolean;
    /** A plain click on "Tovább" under a cut note: the person page at the note. */
    onnote?: ((event: MouseEvent) => void) | undefined;
  }

  let {
    person,
    relatives,
    lang,
    pageHref,
    personHref,
    photoHref,
    onopen,
    onselect,
    side = 'right',
    photo = 'beside',
    look = 'photo',
    addHref,
    onadd,
    actions,
    lastChange,
    note = '',
    notePending = false,
    onnote,
  }: Props = $props();

  const name = $derived(fullName(person, lang) || t(lang, 'tree.unknownName'));
  const years = $derived(yearsText(person));
  const married = $derived(marriedName(person));

  const noteShown = $derived(note.trim());

  // Whether the note is cut: measured on the clamped paragraph, whenever
  // its text, its size or its font can have changed. Set before the browser
  // paints (effects and ResizeObserver both run before), so the note and
  // its "Tovább" come in the same frame.
  let noteText: HTMLParagraphElement | undefined = $state();
  let cut = $state(false);
  $effect(() => {
    const element = noteText;
    void noteShown;
    if (!element) {
      cut = false;
      return;
    }
    const measure = (): void => {
      // A pixel of rounding is not a cut line.
      cut = element.scrollHeight > element.clientHeight + 1;
    };
    measure();
    const resized = new ResizeObserver(measure);
    resized.observe(element);
    const fonts = document.fonts;
    let live = true;
    void fonts?.ready.then(() => {
      if (live) measure();
    });
    fonts?.addEventListener('loadingdone', measure);
    return () => {
      live = false;
      resized.disconnect();
      fonts?.removeEventListener('loadingdone', measure);
    };
  });

  let scroller: HTMLDivElement | undefined = $state();
  let foot: HTMLDivElement | undefined = $state();
  let noteBlock: HTMLElement | undefined = $state();
  let hidden: string[] = $state([]);

  type Count = [MessageKey, MessageKey, MessageKey, number];

  /** Groups of relatives whose first chip is not wholly above the foot. */
  $effect(() => {
    if (!scroller || !foot) return;
    const area = scroller;
    const line = foot;
    const counts: Count[] = [
      ['person.parents', 'count.parents', 'count.parents.one', relatives.parents.length],
      [
        relatives.partners.length > 1 ? 'person.partners' : 'person.partner',
        'count.partners',
        'count.partners.one',
        relatives.partners.length,
      ],
      ['person.children', 'count.children', 'count.children.one', relatives.children.length],
      ['person.siblings', 'count.siblings', 'count.siblings.one', relatives.siblings.length],
    ];
    const language = lang;
    // The note moves the relatives when it comes, and when it grows or shrinks.
    void noteShown;
    void cut;
    const block = noteBlock;
    const update = (): void => {
      // A foot that does not stick (a very low panel) hides nothing.
      const sticks = (element: Element | null): boolean =>
        element !== null && getComputedStyle(element).position === 'sticky';
      const sticky = sticks(line) || sticks(line.parentElement);
      const top = sticky ? line.getBoundingClientRect().top : Infinity;
      const next = counts.flatMap(([key, many, one, count]) => {
        const group = area.querySelector(`[data-group="${key}"]`);
        if (!group || count === 0) return [];
        const first = group.querySelector('li') ?? group;
        // Half a pixel of rounding is not a hidden chip.
        if (first.getBoundingClientRect().bottom <= top + 0.5) return [];
        return [format(language, count === 1 ? one : many, { n: count })];
      });
      if (next.join('|') !== hidden.join('|')) hidden = next;
    };
    update();
    const resized = new ResizeObserver(update);
    resized.observe(area);
    resized.observe(line);
    if (block) resized.observe(block);
    area.addEventListener('scroll', update, { passive: true });
    return () => {
      resized.disconnect();
      area.removeEventListener('scroll', update);
    };
  });
</script>

<aside
  class="panel"
  aria-label={t(lang, 'person.panel')}
  data-photo={photo}
  data-side={side}
  data-actions={actions !== undefined}
>
  <div class="scroll" bind:this={scroller}>
    <a class="who" href={pageHref} onclick={onopen} data-person={person.id}>
      <Avatar {person} {lang} size="panel" {photoHref} />
      <div class="text">
        <h2 class="name"><Hyphenated text={name} /></h2>
        {#if married}<span class="married">{married}</span>{/if}
        {#if years !== ''}<span class="years"><Years {person} {lang} /></span>{/if}
        <span class="open"><OpenIcon /><span>{t(lang, 'panel.open')}</span></span>
      </div>
    </a>
    {#if noteShown !== '' || notePending}
      <section
        class="note-block"
        data-note
        data-state={noteShown !== '' ? 'loaded' : 'loading'}
        aria-busy={noteShown === ''}
        bind:this={noteBlock}
      >
        <h3 class="label">{t(lang, 'person.note')}</h3>
        <p class="note-text" bind:this={noteText} data-cut={cut}>{noteShown}</p>
        {#if cut}
          <a
            class="more"
            href={pageHref}
            onclick={onnote}
            aria-label={t(lang, 'panel.note.moreLabel')}
            data-action="note-more"
          >
            <OpenIcon /><span>{t(lang, 'panel.note.more')}</span>
          </a>
        {/if}
      </section>
    {/if}
    {#if actions}<div class="early">{@render actions()}</div>{/if}
    <div class="relatives">
      <Relatives
        {relatives}
        {lang}
        {look}
        columns="one"
        level={3}
        {personHref}
        {photoHref}
        {onselect}
        {addHref}
        {onadd}
      />
    </div>
    <div class="foot" data-cover="bottom" data-empty={!actions && hidden.length === 0}>
      <div class="actions" bind:this={foot} data-cover="bottom" data-hint={hidden.length > 0}>
        {#if hidden.length > 0}
          <p class="below"><DownIcon />{t(lang, 'panel.below')} {hidden.join(', ')}</p>
        {/if}
        {#if actions}<div class="buttons">{@render actions()}</div>{/if}
      </div>
      {#if lastChange}<div class="change">{@render lastChange()}</div>{/if}
    </div>
  </div>
</aside>

<style>
  .panel {
    /* The panel's own size decides how it is laid out (see the queries below). */
    container-type: size;
    min-width: 0;
    min-height: 0;
    border-inline-start: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
    box-shadow: var(--shadow-panel);
  }

  .panel[data-side='left'] {
    border-inline-start: 0;
    border-inline-end: var(--border-width-rule) solid var(--color-border);
  }

  .scroll {
    display: flex;
    flex-direction: column;
    height: 100%;
    overflow-y: auto;
  }

  /* The head link keeps 8 px or more off the first button under it (A+),
     and off the panel's edges: a tree card cut by the edge of the tree
     lies right beside the panel, so the link's frame starts a margin in
     (the words stay where the panel's padding puts them). */
  .who {
    display: flex;
    flex: none;
    align-items: center;
    gap: var(--space-3);
    min-height: var(--target);
    margin: var(--space-2);
    padding: calc(var(--pad-panel) - var(--space-2));
    color: var(--color-text);
    text-decoration: none;
  }

  .panel[data-photo='above'] .who {
    flex-direction: column;
    align-items: center;
    text-align: center;
  }

  .text {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    min-width: 0;
    line-height: var(--leading-tight);
  }

  .name {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
    hyphens: manual;
    overflow-wrap: break-word;
  }

  /* The words that say where the name leads; the whole head is the link. */
  .open {
    display: inline-flex;
    justify-self: start;
    align-items: center;
    gap: var(--space-2);
    margin-top: var(--space-2);
    padding: var(--space-1) var(--space-3);
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font-weight: var(--font-weight-strong);
  }

  .panel[data-photo='above'] .open {
    justify-self: center;
  }

  .married {
    color: var(--color-text-soft);
  }

  .years {
    font-size: var(--text-lead);
    white-space: nowrap;
  }

  .actions {
    display: grid;
    gap: var(--space-2);
  }

  .below {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0;
    color: var(--color-text-soft);
    line-height: var(--leading-tight);
  }

  /* The note: a heading as those of the relatives, with "Tovább" beside it
     (the row as high as "Tovább" whether it is there or not), then the text
     in the panel's own size with its line breaks, a long word or address
     broken to fit, always as high as its lines (three at A, two at A+ and in
     a low panel), so the block keeps one height. "Tovább" follows the text
     in the page (and for the Tab key) and stands beside the heading. */
  .note-block {
    --note-lines: 3;
    display: flex;
    flex: none;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-2) var(--space-3);
    padding: 0 var(--pad-panel) var(--space-4);
  }

  :global(:root[data-text-size='large']) .note-block {
    --note-lines: 2;
  }

  .label {
    display: flex;
    flex: 1 0 auto;
    align-items: center;
    min-height: var(--target);
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  .note-text {
    display: -webkit-box;
    flex: 1 0 100%;
    order: 2;
    min-width: 0;
    min-height: calc(var(--note-lines) * 1lh);
    margin: 0;
    overflow: hidden;
    line-height: var(--leading-body);
    white-space: pre-line;
    overflow-wrap: anywhere;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: var(--note-lines);
    line-clamp: var(--note-lines);
  }

  /* "Tovább": a framed control of full height, as "Adatlap megnyitása". */
  .more {
    display: inline-flex;
    order: 1;
    flex: none;
    align-items: center;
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

  .relatives {
    flex: 1 0 auto;
    padding: 0 var(--pad-panel) var(--pad-panel);
  }

  .foot {
    position: sticky;
    bottom: 0;
    display: grid;
    flex: none;
    gap: var(--space-3);
    padding: var(--space-3) var(--pad-panel);
    border-top: var(--border-width-rule) solid var(--color-border);
    background: var(--color-surface);
  }

  /* Nothing to show at the foot: no empty band either. */
  .foot[data-empty='true'] {
    padding-block: 0;
    border-top: 0;
  }

  .buttons {
    display: contents;
  }

  /* A narrow panel for its text size: the photo above the name, so that a
     long name has the whole width. */
  @container (max-width: 18rem) {
    .who {
      flex-direction: column;
      align-items: flex-start;
    }
  }

  /* Narrower still (A+ in a window of 1024 px): "Tovább" without its icon,
     so that it stays beside the heading. */
  @container (max-width: 16rem) {
    .more {
      padding-inline: var(--space-3);
    }

    .more :global(svg) {
      display: none;
    }
  }

  /* A low panel for its text size: only the buttons stay in view; the last
     change is at the end of what scrolls. */
  @container (max-height: 44rem) {
    .foot {
      display: contents;
    }

    .actions {
      position: sticky;
      bottom: 0;
      flex: none;
      padding: var(--space-3) var(--pad-panel);
      border-top: var(--border-width-rule) solid var(--color-border);
      background: var(--color-surface);
    }

    .foot[data-empty='true'] .actions {
      padding-block: 0;
      border-top: 0;
    }

    .change {
      flex: none;
      padding: 0 var(--pad-panel) var(--space-3);
      background: var(--color-surface);
    }
  }

  .early {
    display: none;
  }

  /* So low that the buttons would hide the relatives: they scroll with the
     panel, right under the name. (Without buttons the foot is the one line
     "Lejjebb: …" and keeps its place.) */
  @container (max-height: 38rem) {
    .note-block,
    :global(:root[data-text-size='large']) .note-block {
      --note-lines: 2;
    }

    .early {
      display: block;
      flex: none;
      padding: 0 var(--pad-panel) var(--space-4);
    }

    /* The buttons are under the name; what sticks is the "Lejjebb" line
       alone, when there is one. */
    .panel[data-actions='true'] .buttons {
      display: none;
    }

    .panel[data-actions='true'] .actions[data-hint='false'] {
      padding-block: 0;
      border-top: 0;
    }

    .change {
      padding: var(--space-3) var(--pad-panel);
      border-top: var(--border-width-rule) solid var(--color-border);
    }
  }

  /* A very low panel (a short window, a PC zoomed far in): nothing sticks,
     so that the foot never lies over the name or a chip. */
  @container (max-height: 24rem) {
    .foot,
    .actions {
      position: static;
    }
  }

  .who:focus-visible {
    outline-offset: calc(-1 * var(--focus-ring-width) - 2px);
  }
</style>
