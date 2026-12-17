<script lang="ts">
  // The page of one person: large photo, name and
  // married name, born and died with their places, the note, the relatives
  // as chips in groups (a marriage's date under the spouse), the photos, and
  // who changed the person last. On a wide screen it is a card under the
  // bar; on a phone it fills the full sheet. Names and years come from the
  // tree the page holds, so the page is whole at once; dates, places, the
  // note, the photos and the last change from `GET /api/people/{id}`, asked
  // for when the page opens. On a phone the note stands right under the
  // dates, before the buttons, so that it is in view when the sheet opens;
  // on a wide screen it is under the
  // card's head, above the relatives.
  //
  // Editing comes from outside: `actions` is where Szerkesztés · Fénykép
  // hozzáadása · Rokon hozzáadása go, `undo` the button beside the last
  // change, and Relatives takes `addHref` for the "+ Apa hozzáadása" chips.
  import { tick, untrack, type Snippet } from 'svelte';
  import Avatar from '../components/Avatar.svelte';
  import Gallery from '../components/Gallery.svelte';
  import Hyphenated from '../components/Hyphenated.svelte';
  import LastChange from '../components/LastChange.svelte';
  import Relatives from '../components/Relatives.svelte';
  import TreeIcon from '../components/icons/TreeIcon.svelte';
  import { errorCode, type Api, type LastChange as Change, type PersonDetails } from '../lib/api';
  import { DAGGER, formatDate } from '../lib/dates';
  import { format, t, type Lang } from '../lib/i18n';
  import { inApp, plainClick } from '../lib/links';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';
  import { marriageLines } from '../lib/person';
  import { marriedName, relativesOf } from '../lib/tree/relatives';

  interface Props {
    api: Pick<Api, 'person'>;
    index: TreeIndex;
    personId: string;
    /** 'note': opened with "Tovább" under the note in the side panel; the page lands on the note. */
    at?: 'note' | null;
    lang: Lang;
    phone: boolean;
    personHref: (personId: string) => string;
    treeHref: (personId: string) => string;
    photoHref: (photoId: string) => string;
    portraitHref: (photoId: string) => string;
    /** A relative was chosen: the page goes to theirs. */
    onperson: (personId: string) => void;
    /** "Megnézem a családfán": the tree centred on this person. */
    ontree: (personId: string) => void;
    /** The session ended (401). */
    onsignedout: () => void;
    /**
     * Every answer about the person (`asked`: the tree's revision when it was
     * asked for): the side panel keeps its note and last change, and an answer
     * about a newer revision has the tree fetched again.
     */
    ondetails?: ((answer: PersonDetails, asked: number) => void) | undefined;
    /** The server no longer knows this person: the page's copy of the tree is out of date. */
    onmissing?: (() => void) | undefined;
    /** The person's buttons (Szerkesztés …), for accounts that may edit. */
    actions?: Snippet<[string]> | undefined;
    /** The undo button beside the last change. */
    undo?: Snippet<[Change, string]> | undefined;
    /** Where a "+ Apa hozzáadása" chip leads (accounts that may edit); without it there is none. */
    addHref?: ((personId: string, parent: 'father' | 'mother') => string) | undefined;
    /** "+ Apa hozzáadása" pressed. */
    onadd?: ((personId: string, parent: 'father' | 'mother') => void) | undefined;
    /** The address of one of the person's photos, large; without it the photos open nothing. */
    viewHref?: ((personId: string, photoId: string) => string) | undefined;
    /** A photo pressed. */
    onview?: ((personId: string, photoId: string) => void) | undefined;
    /** Where the dashed "Fénykép hozzáadása" tile leads (accounts that may edit); without it there is none. */
    photoAddHref?: ((personId: string) => string) | undefined;
    onphotoadd?: ((personId: string) => void) | undefined;
  }

  let {
    api,
    index,
    personId,
    at = null,
    lang,
    phone,
    personHref,
    treeHref,
    photoHref,
    portraitHref,
    onperson,
    ontree,
    onsignedout,
    ondetails,
    onmissing,
    actions,
    undo,
    addHref,
    onadd,
    viewHref,
    onview,
    photoAddHref,
    onphotoadd,
  }: Props = $props();

  const person = $derived(index.persons.get(personId));
  const relatives = $derived(relativesOf(index, personId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');
  const married = $derived(person ? marriedName(person) : null);

  let details = $state.raw<PersonDetails | null>(null);
  /** What went wrong with the details: no connection, the person is gone, or anything else. */
  let failed = $state<'network' | 'not-found' | 'other' | null>(null);
  /** Pressing "Próbálja újra" asks again. */
  let attempt = $state(0);

  /**
   * The details are asked for again when the tree's revision changes, not
   * whenever a new copy of the tree object arrives (the same revision
   * fetched again changes nothing on the page).
   */
  const rev = $derived(index.rev);

  $effect(() => {
    const id = personId;
    const asked = rev;
    void attempt;
    let current = true;
    failed = null;
    untrack(() => {
      if (details?.person.id !== id) details = null;
    });
    api.person(id).then(
      (answer) => {
        if (answer.person.id === id) ondetails?.(answer, asked);
        if (current) details = answer;
      },
      (error: unknown) => {
        if (!current) return;
        const code = errorCode(error);
        if (code === 'not-signed-in') {
          onsignedout();
        } else if (code === 'not-found') {
          failed = 'not-found';
          onmissing?.();
        } else {
          failed = code === 'network' || code === 'unavailable' ? 'network' : 'other';
        }
      },
    );
    return () => {
      current = false;
    };
  });

  /** "1946. március 3., Kecskemét": date and place, whichever is known. */
  function when(date: string, place: string): string {
    return [date, place.trim()].filter((part) => part !== '').join(', ');
  }

  const facts = $derived(details?.person.id === personId ? details.person : null);
  const dead = $derived(person ? person.deceased || person.deathYear !== null : false);
  // Before the details arrive, the years of the tree stand in for the dates.
  const bornShown = $derived(
    facts
      ? when(formatDate(facts.birth, lang), facts.birthPlace)
      : person?.birthYear
        ? String(person.birthYear)
        : '',
  );
  /**
   * The date of death with the dagger against it ("†1999. március 3.",
   * "after †2000"), cut at the dagger so that only the eye gets it (the
   * label "Elhunyt" says it); '' when the date is not known.
   */
  const deathDate = $derived(
    facts
      ? formatDate(facts.death, lang, DAGGER)
      : person?.deathYear
        ? `${DAGGER}${person.deathYear}`
        : '',
  );
  const deathParts = $derived.by((): [string, string, string] => {
    const at = deathDate.indexOf(DAGGER);
    return at < 0
      ? ['', '', deathDate]
      : [deathDate.slice(0, at), DAGGER, deathDate.slice(at + DAGGER.length)];
  });
  const deathPlace = $derived(facts?.deathPlace.trim() ?? '');
  const note = $derived(facts?.note.trim() ?? '');
  const photo = $derived(person?.photo ?? null);
  /** Every photo of the person, in their order (the main one first). */
  const photos = $derived(facts?.photos.map((shown) => shown.id) ?? []);
  const change = $derived(details?.person.id === personId ? (details.lastChange ?? null) : null);

  // Opened at the note: once its text is in, the note is focused and
  // scrolled to the top of the window (after the page's heading took the
  // focus on arrival), once per person.
  let noteBlock: HTMLElement | undefined = $state();
  let landedFor: string | null = null;
  $effect(() => {
    const block = noteBlock;
    const id = personId;
    if (at !== 'note' || !block || landedFor === id) return;
    landedFor = id;
    void tick().then(() => {
      if (!block.isConnected) return;
      block.focus({ preventScroll: true });
      block.scrollIntoView({ block: 'start' });
    });
  });

  /** "Házasságkötés: 1938. május 4." under each spouse whose marriage has a date. */
  const marriages = $derived(
    marriageLines(details?.person.id === personId ? details.families : undefined, lang),
  );

  function chip(event: MouseEvent, id: string): void {
    if (!plainClick(event)) return;
    event.preventDefault();
    onperson(id);
  }
</script>

{#snippet noteSection()}
  {#if note !== ''}
    <section class="note-block" data-note bind:this={noteBlock} tabindex="-1">
      <h2 class="label">{t(lang, 'person.note')}</h2>
      <p class="note-text">{note}</p>
    </section>
  {/if}
{/snippet}

{#if person}
  <div class="frame" data-card={!phone}>
    <article
      class="page"
      data-layout={phone ? 'one-column' : 'two-column'}
      data-person={person.id}
      data-details={facts ? 'loaded' : failed !== null ? 'failed' : 'loading'}
    >
      <div class="portrait">
        {#if photo && viewHref}
          {@const shown = photo}
          <a
            class="portrait-link"
            href={viewHref(person.id, shown)}
            onclick={inApp(() => onview?.(person.id, shown))}
          >
            <img
              class="photo"
              src={portraitHref(shown)}
              alt={format(lang, 'person.photo', { name })}
            />
          </a>
        {:else if photo}
          <img class="photo" src={portraitHref(photo)} alt="" />
        {:else}
          <Avatar {person} {lang} size="page" {photoHref} />
        {/if}
      </div>

      <div class="about">
        <h1 class="name" tabindex="-1"><Hyphenated text={name} /></h1>
        {#if married}
          <p class="married">
            <span class="soft">{t(lang, 'person.marriedName')}:</span>
            {married}
          </p>
        {/if}
        <dl class="facts">
          {#if bornShown !== ''}
            <div data-fact="born">
              <dt class="soft">{t(lang, 'person.born')}</dt>
              <dd>{bornShown}</dd>
            </div>
          {/if}
          {#if dead}
            <div data-fact="died">
              <dt class="soft">{t(lang, 'person.died')}</dt>
              <dd>
                {#if deathDate !== ''}
                  <!-- One form for the dagger everywhere: set against the date it marks ("†1999. március"). -->
                  {deathParts[0]}<span aria-hidden="true">{deathParts[1]}</span>{when(
                    deathParts[2],
                    deathPlace,
                  )}
                {:else if deathPlace !== ''}
                  {deathPlace}
                {:else}
                  {t(lang, 'person.diedUnknown')}
                {/if}
              </dd>
            </div>
          {/if}
        </dl>

        <!-- On a phone (one column) the note comes right under the dates, before the buttons. -->
        {#if phone}{@render noteSection()}{/if}

        {#if failed !== null}
          <div class="problem" role="status">
            {#if failed === 'not-found'}
              <p>{t(lang, 'missing.person.title')}</p>
            {:else}
              <p>{t(lang, failed === 'network' ? 'person.offline' : 'person.loadFailed')}</p>
              <button type="button" class="button" onclick={() => (attempt += 1)}>
                {t(lang, 'common.retry')}
              </button>
            {/if}
          </div>
        {/if}

        <div class="links">
          <a class="button" href={treeHref(person.id)} onclick={inApp(() => ontree(person.id))}>
            <TreeIcon /><span>{t(lang, 'person.showTree')}</span>
          </a>
        </div>
        {#if actions}<div class="actions">{@render actions(person.id)}</div>{/if}
        {#if change}<LastChange {change} {lang} person={personId} {undo} />{/if}
      </div>

      {#if !phone}{@render noteSection()}{/if}

      <section class="relatives">
        <Relatives
          {relatives}
          {lang}
          columns="many"
          level={2}
          {personHref}
          {photoHref}
          onselect={chip}
          details={marriages}
          addHref={addHref ? (parent) => addHref(person.id, parent) : undefined}
          onadd={onadd
            ? (event, parent) => {
                if (!plainClick(event)) return;
                event.preventDefault();
                onadd(person.id, parent);
              }
            : undefined}
        />
      </section>

      {#if facts && (photos.length > 0 || photoAddHref)}
        <div class="photos">
          <Gallery
            {lang}
            {photos}
            thumbHref={portraitHref}
            viewHref={(photoId) =>
              viewHref ? viewHref(person.id, photoId) : portraitHref(photoId)}
            onview={onview
              ? (event, photoId) => {
                  if (!plainClick(event)) return;
                  event.preventDefault();
                  onview(person.id, photoId);
                }
              : undefined}
            addHref={photoAddHref?.(person.id)}
            onadd={onphotoadd
              ? (event) => {
                  if (!plainClick(event)) return;
                  event.preventDefault();
                  onphotoadd(person.id);
                }
              : undefined}
          />
        </div>
      {/if}
    </article>
  </div>
{/if}

<style>
  /* On a wide screen the page is a card of sheet paper on the paper of the page. */
  .frame[data-card='true'] {
    width: 100%;
    padding: var(--space-5) var(--space-4);
  }

  .frame[data-card='true'] .page {
    border: var(--border-width-rule) solid var(--color-border);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
    box-shadow: var(--shadow-panel);
  }

  .page {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-5);
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card) var(--space-4);
  }

  /* The photo in a column of its own, everything else beside and below it. */
  .page[data-layout='two-column'] {
    grid-template-columns: auto minmax(0, 1fr);
    column-gap: var(--space-6);
    max-width: calc(var(--page-width) + var(--avatar-page) + var(--space-6));
  }

  .page[data-layout='two-column'] .relatives,
  .page[data-layout='two-column'] .note-block,
  .page[data-layout='two-column'] .photos {
    grid-column: 1 / -1;
  }

  .page[data-layout='one-column'] .portrait {
    justify-self: center;
  }

  .photo {
    display: block;
    width: var(--avatar-page);
    height: calc(var(--avatar-page) * 1.25);
    border-radius: var(--radius-avatar);
    background: var(--color-avatar-bg);
    object-fit: cover;
    object-position: 50% 20%;
  }

  /* One column that never grows past the page: a long name is measured
     against the real width and broken at its syllables. */
  .about {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    align-content: start;
    gap: var(--space-3);
    min-width: 0;
  }

  .name {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-title);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
    hyphens: manual;
    overflow-wrap: break-word;
  }

  .married {
    margin: 0;
    font-size: var(--text-lead);
  }

  .soft {
    color: var(--color-text-soft);
  }

  .facts {
    display: grid;
    gap: var(--space-2);
    margin: 0;
  }

  /* "Született" and its date side by side; in a window too narrow for the
     date's longest part that is kept together ("1939. október 9.,", at A+
     in 320 px), the date goes under its word instead of sticking out. */
  .facts div {
    display: flex;
    flex-wrap: wrap;
    column-gap: var(--space-3);
  }

  .facts dt {
    flex: 0 0 7.5rem;
  }

  .facts dd {
    flex: 1 1 0;
    margin: 0;
    font-weight: var(--font-weight-strong);
  }

  .problem {
    display: grid;
    justify-items: start;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    border: var(--border-width) solid var(--color-danger);
    border-radius: var(--radius-control);
    background: var(--color-surface);
  }

  .problem p {
    margin: 0;
    color: var(--color-danger);
    font-weight: var(--font-weight-strong);
  }

  .links {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin-top: var(--space-2);
  }

  .button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    min-width: var(--target);
    min-height: var(--target);
    padding: var(--space-2) var(--space-4);
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font: inherit;
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
    text-decoration: none;
    cursor: pointer;
  }

  .actions {
    max-width: 24rem;
    margin-top: var(--space-2);
  }

  /* One column that never grows past the page: a long word or address in
     the note breaks to fit instead of making the page scroll sideways. */
  .note-block {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-2);
    min-width: 0;
  }

  /* Landed on with "Tovább": clear of the phone sheet's "Bezárás", which stays on top. */
  .page[data-layout='one-column'] .note-block {
    scroll-margin-top: calc(var(--target) + var(--space-5));
  }

  .label {
    margin: 0;
    font-size: var(--text-subheading);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }

  .note-text {
    margin: 0;
    white-space: pre-line;
    overflow-wrap: anywhere;
  }

  .portrait-link {
    display: block;
    border-radius: var(--radius-avatar);
  }
</style>
