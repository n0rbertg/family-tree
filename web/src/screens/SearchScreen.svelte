<script lang="ts">
  // Keresés: one screen with a box for a name and the A–Z list of everybody
  // in the tree. The list is cut into the letters of the Hungarian alphabet
  // (Cs, Gy, Sz … of their own) in Hungarian order, also when the page is in
  // English. Typing narrows it: accents, letter case and the order of the
  // names do not matter, and married names count (lib/search.ts). Searched in
  // the page's own copy of the tree: the name typed never leaves the browser.
  //
  // Choosing somebody centres the tree on them; their page is one press away
  // from there (the panel's name, the phone's peek bar). Namesakes are told
  // apart by their years and their parents.
  //
  // What was typed and how far the list was scrolled are kept with the
  // history entry of this screen (Router.remember), so that Back from the
  // tree finds the list as it was left.
  //
  // A tree of 2,000 people is a long list: the first rows come at once and
  // the rest follow in steps, one per frame, so that the page answers from
  // the start (measured in e2e/search-person.spec.ts).
  import { tick, untrack } from 'svelte';
  import SearchIcon from '../components/icons/SearchIcon.svelte';
  import { format, t, type Lang } from '../lib/i18n';
  import { inApp, plainClick } from '../lib/links';
  import {
    letterHeading,
    NAMELESS,
    OTHER,
    peopleList,
    searchEntries,
    rowText,
    sections,
    type Entry,
  } from '../lib/search';
  import type { TreeIndex } from '../lib/tree/model';

  interface Memory {
    recall(key: string): unknown;
    remember(key: string, value: unknown): void;
  }

  interface Props {
    index: TreeIndex;
    lang: Lang;
    phone: boolean;
    treeHref: (personId: string) => string;
    photoHref: (photoId: string) => string;
    aboutHref: string;
    /** Somebody was chosen: the tree centred on them. */
    onselect: (personId: string) => void;
    onabout: () => void;
    /** Where the screen keeps its search text and scroll position (the router). */
    memory: Memory;
  }

  let { index, lang, phone, treeHref, photoHref, aboutHref, onselect, onabout, memory }: Props =
    $props();

  /** The history entry's memory of this screen. */
  const KEY = 'ftSearch';
  interface Kept {
    q: string;
    /** How far the list was scrolled. */
    top: number;
    /** The row that was chosen, and how far below the top of the list's window it was. */
    chosen: string | null;
    offset: number;
  }

  /**
   * Rows drawn at once; the rest follow STEP rows per frame, so that no
   * frame is held up long enough to be felt, also on a slow phone. The
   * drawn rows are one stretch of the list, `from` up to `to`: it starts at
   * the top, or (Back from the tree, a jump to a letter) a little above the
   * row or letter wanted, and grows both ways from there.
   */
  const FIRST = 60;
  const STEP = 100;
  /** Rows drawn above a row that the list comes back to. */
  const ABOVE = 10;

  function readKept(value: unknown): Kept | null {
    if (typeof value !== 'object' || value === null) return null;
    const kept = value as Partial<Kept>;
    const number = (n: unknown): number => (typeof n === 'number' && Number.isFinite(n) ? n : 0);
    return {
      q: typeof kept.q === 'string' ? kept.q : '',
      top: Math.max(0, number(kept.top)),
      chosen: typeof kept.chosen === 'string' ? kept.chosen : null,
      offset: number(kept.offset),
    };
  }

  /** A letter's button ("Cs") or heading ("A, Á"); the two groups that are not letters by name. */
  function letterName(letter: string, heading: boolean): string {
    if (letter === OTHER) return t(lang, 'search.other');
    if (letter === NAMELESS) return t(lang, 'search.noName');
    return heading ? letterHeading(letter) : letter;
  }

  const kept = untrack(() => readKept(memory.recall(KEY)));
  let query = $state(kept?.q ?? '');
  let from = $state(0);
  let to = $state(FIRST);
  let lettersOpen = $state(false);

  const list = $derived(peopleList(index));
  const searching = $derived(query.trim() !== '');
  const found = $derived(searching ? searchEntries(list, query) : list.entries);
  const drawn = $derived(
    from === 0 && to >= found.length ? found : found.slice(from, Math.min(to, found.length)),
  );
  const groups = $derived(searching ? [{ letter: '', entries: drawn }] : sections(drawn));
  /** Every letter of the whole list, also those not drawn yet. */
  const letters = $derived(sections(list.entries).map((section) => section.letter));
  const showLetters = $derived(!searching && (!phone || lettersOpen));

  /** Draws the stretch of the list around the entry at `at`. */
  function drawAround(at: number, above: number): void {
    from = Math.max(0, at - above);
    to = at + FIRST;
  }

  // Back from the tree: the rows around the chosen one first.
  untrack(() => {
    if (kept?.chosen == null) return;
    const at = found.findIndex((entry) => entry.person.id === kept.chosen);
    if (at >= 0) drawAround(at, ABOVE);
  });

  let root: HTMLElement | undefined = $state();
  /** The scrolling area the list is in: the shell's main part. */
  const scroller = (): HTMLElement | null => root?.closest('main') ?? null;

  const rowOf = (personId: string): HTMLElement | null =>
    root?.querySelector<HTMLElement>(`a.row[data-person="${CSS.escape(personId)}"]`) ?? null;

  /** Draws STEP more rows above, keeping what is in the window where it is. */
  async function growUp(): Promise<void> {
    const area = scroller();
    const first = found[from];
    const before = first ? rowOf(first.person.id)?.getBoundingClientRect().top : undefined;
    from = Math.max(0, from - STEP);
    await tick();
    const after = first ? rowOf(first.person.id)?.getBoundingClientRect().top : undefined;
    if (area && before !== undefined && after !== undefined) area.scrollTop += after - before;
  }

  // The rest of a long list, one step per frame: above and below in turn.
  let upwards = true;
  $effect(() => {
    const length = found.length;
    if (from === 0 && to >= length) return;
    const frame = requestAnimationFrame(() => {
      const up = from > 0 && (upwards || to >= length);
      upwards = !upwards;
      if (up) void growUp();
      else to = Math.min(length, to + STEP);
    });
    return () => cancelAnimationFrame(frame);
  });

  /**
   * Where the list is to be brought once the rows it needs are drawn: back
   * to where it was left (Back from the tree), or to a letter.
   */
  type Goal = { kind: 'kept'; kept: Kept } | { kind: 'letter'; letter: string };
  let goal: Goal | null = kept ? { kind: 'kept', kept } : null;
  /** Counts the goals set, so that a new one is looked at at once. */
  let goals = $state(0);

  /** Brings the list to the goal if the rows it needs are drawn; otherwise waits for the next step. */
  function reach(): void {
    const area = scroller();
    if (!goal || !area || !root) return;
    const complete = from === 0 && to >= found.length;
    if (goal.kind === 'letter') {
      const heading = root.querySelector<HTMLElement>(
        `section[data-letter="${CSS.escape(goal.letter)}"] h2`,
      );
      if (!heading && !complete) return;
      goal = null;
      heading?.focus({ preventScroll: true });
      heading?.scrollIntoView({ block: 'start' });
      return;
    }
    const { top, chosen, offset } = goal.kept;
    const row = chosen === null ? null : rowOf(chosen);
    if (row) {
      goal = null;
      const at = row.getBoundingClientRect().top - area.getBoundingClientRect().top;
      area.scrollTop += at - offset;
      row.focus({ preventScroll: true });
      return;
    }
    if (!complete && (chosen !== null || area.scrollHeight < top + area.clientHeight)) return;
    goal = null;
    area.scrollTop = top;
  }

  // After every step of drawing (and when a goal is set), one frame later:
  // after the shell has put the focus on the heading of a new screen.
  $effect(() => {
    void drawn;
    void goals;
    if (!goal) return;
    void tick().then(() => requestAnimationFrame(reach));
  });

  let saveTimer: ReturnType<typeof setTimeout> | undefined;
  function save(chosen: string | null = null): void {
    clearTimeout(saveTimer);
    saveTimer = undefined;
    // Not while the list is still on its way back to where it was.
    if (goal?.kind === 'kept') return;
    const area = scroller();
    const row = chosen === null ? null : rowOf(chosen);
    const offset =
      row && area ? row.getBoundingClientRect().top - area.getBoundingClientRect().top : 0;
    memory.remember(KEY, {
      q: query,
      top: area?.scrollTop ?? 0,
      chosen,
      offset,
    } satisfies Kept);
  }

  // Keeps the scroll position while the list is scrolled (a moment after
  // it stops), and never writes to another screen's entry afterwards.
  $effect(() => {
    const area = scroller();
    if (!area) return;
    const scrolled = (): void => {
      clearTimeout(saveTimer);
      saveTimer = setTimeout(() => save(), 150);
    };
    area.addEventListener('scroll', scrolled, { passive: true });
    return () => {
      area.removeEventListener('scroll', scrolled);
      clearTimeout(saveTimer);
    };
  });

  function typed(event: Event & { currentTarget: HTMLInputElement }): void {
    query = event.currentTarget.value;
    from = 0;
    to = FIRST;
    goal = null;
    save();
  }

  function showAll(): void {
    query = '';
    from = 0;
    to = FIRST;
    goal = null;
    save();
    root?.querySelector<HTMLInputElement>('input[type="search"]')?.focus();
  }

  function choose(event: MouseEvent, personId: string): void {
    if (!plainClick(event)) return;
    event.preventDefault();
    goal = null;
    save(personId);
    onselect(personId);
  }

  function jump(letter: string): void {
    const at = found.findIndex((entry) => entry.letter === letter);
    // A letter outside the drawn stretch: the stretch starts at the letter.
    if (at >= 0 && (at < from || at >= to)) drawAround(at, 0);
    goal = { kind: 'letter', letter };
    goals += 1;
  }

  async function toLetters(): Promise<void> {
    goal = null;
    lettersOpen = true;
    await tick();
    const first = root?.querySelector<HTMLElement>('nav.letters button');
    const area = scroller();
    if (area) area.scrollTop = 0;
    first?.focus({ preventScroll: true });
  }
</script>

{#snippet row(entry: Entry)}
  <!-- Kept light: a list of 2,000 is drawn from these. The texts are worked
       out once per person (rowText); the name is spoken without the soft
       hyphens that only the eye needs. -->
  {@const person = entry.person}
  {@const text = rowText(index, list, entry, lang)}
  <li>
    <a
      class="row"
      href={treeHref(person.id)}
      data-person={person.id}
      aria-label={text.label}
      onclick={(event) => choose(event, person.id)}
    >
      {#if person.photo}
        <img class="avatar" src={photoHref(person.photo)} alt="" loading="lazy" />
      {:else}
        <span class="avatar initials">{text.initials}</span>
      {/if}
      <span class="text">
        <span class="line">
          <span class="name">{text.shown}</span>
          {#if text.years !== ''}<span class="years">{text.years}</span>{/if}
        </span>
        {#if text.married}<span class="more">{text.married}</span>{/if}
        {#if text.note}<span class="more" data-namesake>{text.note}</span>{/if}
      </span>
    </a>
  </li>
{/snippet}

<div class="page" bind:this={root}>
  <div class="head">
    <h1 tabindex="-1">{t(lang, 'search.title')}</h1>
    <a class="quiet-link" href={aboutHref} onclick={inApp(onabout)}>{t(lang, 'about.link')}</a>
  </div>

  <form
    class="field search"
    role="search"
    onsubmit={(event) => {
      event.preventDefault();
      // On a phone: the keyboard goes away and the list can be seen.
      event.currentTarget.querySelector('input')?.blur();
    }}
  >
    <label for="search-name">{t(lang, 'search.label')}</label>
    <span class="box">
      <SearchIcon />
      <input
        id="search-name"
        class="input"
        type="search"
        autocomplete="off"
        autocapitalize="words"
        spellcheck="false"
        enterkeyhint="search"
        aria-describedby="search-hint"
        value={query}
        oninput={typed}
      />
    </span>
    <p class="hint" id="search-hint">{t(lang, 'search.hint')}</p>
  </form>

  {#if !searching}
    {#if phone}
      <button
        type="button"
        class="quiet-button"
        aria-expanded={lettersOpen}
        aria-controls={showLetters ? 'search-letters' : undefined}
        onclick={() => (lettersOpen = !lettersOpen)}
      >
        {t(lang, 'search.letters.open')}
      </button>
    {/if}
    {#if showLetters}
      <nav class="letters" id="search-letters" aria-label={t(lang, 'search.letters')}>
        <ul>
          {#each letters as letter (letter)}
            <li>
              <button type="button" onclick={() => jump(letter)}>
                {letterName(letter, false)}
              </button>
            </li>
          {/each}
        </ul>
      </nav>
    {/if}
  {/if}

  <div class="summary">
    <p class="count" role="status">
      {#if !searching}
        {format(lang, 'search.all', { n: list.entries.length })}
      {:else if found.length === 0}
        {t(lang, 'search.none')}
      {:else}
        {format(lang, 'search.count', { n: found.length })}
      {/if}
    </p>
    {#if found.length > 0}
      <p class="hint">{t(lang, 'search.choose')}</p>
    {/if}
  </div>

  {#if searching && found.length === 0}
    <div class="empty">
      <p>{t(lang, 'search.none.hint')}</p>
      <button type="button" class="quiet-button" onclick={showAll}>
        {t(lang, 'search.showAll')}
      </button>
    </div>
  {/if}

  <div class="list" data-drawn={drawn.length} data-total={found.length}>
    {#each groups as group, at (group.letter)}
      {#if group.letter === ''}
        <ul class="rows">
          {#each group.entries as entry (entry.person.id)}{@render row(entry)}{/each}
        </ul>
      {:else}
        <section class="letter" data-letter={group.letter}>
          <div class="letter-head">
            <h2 tabindex="-1">
              {letterName(group.letter, true)}
            </h2>
            <!-- The first letter is right under the letters already. -->
            {#if at > 0}
              <button type="button" class="quiet-button" onclick={() => void toLetters()}>
                {t(lang, 'search.toLetters')}
              </button>
            {/if}
          </div>
          <ul class="rows">
            {#each group.entries as entry (entry.person.id)}{@render row(entry)}{/each}
          </ul>
        </section>
      {/if}
    {/each}
  </div>
</div>

<style>
  /* Rows drawn above the window are made up for by the page itself (growUp). */
  .page {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    overflow-anchor: none;
    align-content: start;
    gap: var(--space-4);
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card) var(--space-4) var(--space-6);
  }

  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-4);
  }

  h1 {
    margin: 0;
    font-size: var(--text-title);
  }

  .search {
    margin: 0;
  }

  .box {
    display: flex;
    position: relative;
    align-items: center;
  }

  .box :global(.icon) {
    position: absolute;
    left: var(--space-3);
    color: var(--color-text-soft);
    pointer-events: none;
  }

  .box .input {
    padding-left: calc(var(--space-3) + 1.5em + var(--space-2));
    border-color: var(--color-control-border);
    font-size: var(--text-lead);
  }

  /* The browser's own small "x" in the box is too small a target; the
     text is deleted like any other. */
  .box .input::-webkit-search-cancel-button {
    appearance: none;
  }

  .hint,
  .count {
    margin: 0;
  }

  .hint {
    color: var(--color-text-soft);
  }

  .count {
    font-weight: var(--font-weight-strong);
  }

  .summary {
    display: grid;
    gap: var(--space-1);
  }

  .quiet-link,
  .quiet-button,
  .letters button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: var(--target);
    min-height: var(--target);
    padding: var(--space-2) var(--space-4);
    border: var(--border-width) solid var(--color-border-quiet);
    border-radius: var(--radius-control);
    background: transparent;
    color: var(--color-control-text);
    font: inherit;
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-decoration: none;
    cursor: pointer;
  }

  .quiet-button {
    justify-self: start;
  }

  .letters ul {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .letters button {
    padding-inline: var(--space-2);
    border-color: var(--color-control-border);
    background: var(--color-control-bg);
    font-family: var(--font-tree);
    font-weight: var(--font-weight-heading);
  }

  .empty {
    display: grid;
    gap: var(--space-2);
  }

  .empty p {
    margin: 0;
  }

  /* Block layout, not a grid: adding rows at the end then lays out only the
     new rows, not the whole list again. */
  .list > * + * {
    margin-top: var(--space-5);
  }

  .letter-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2) var(--space-3);
    margin-bottom: var(--space-2);
    padding-bottom: var(--space-1);
    border-bottom: var(--border-width-rule) solid var(--color-border);
  }

  .letter-head h2 {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }

  .rows {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  /* 9 px between rows at A: room for an unsteady finger. */
  .rows li + li {
    margin-top: var(--space-2);
  }

  .row {
    display: flex;
    position: relative;
    align-items: center;
    gap: var(--space-3);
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

  /* The photo or the initials, as on the chips (components/Avatar.svelte). */
  .avatar {
    display: block;
    flex: none;
    width: var(--avatar-chip);
    height: var(--avatar-chip);
    border-radius: var(--radius-avatar);
    background: var(--color-avatar-bg);
    object-fit: cover;
    object-position: 50% 20%;
  }

  .initials {
    display: grid;
    place-items: center;
    color: var(--color-avatar-text);
    font-family: var(--font-tree);
    font-size: max(1rem, calc(var(--avatar-chip) * 0.38));
    font-weight: var(--font-weight-heading);
    line-height: 1;
  }

  .text {
    display: grid;
    gap: 0.15em;
    min-width: 0;
  }

  .line {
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

  .years {
    color: var(--color-text-soft);
    white-space: nowrap;
  }

  .more {
    color: var(--color-text-soft);
    overflow-wrap: break-word;
  }
</style>
