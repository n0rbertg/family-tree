<script lang="ts">
  // One photo of a person, large (/person/{id}/photos/{photo}): the whole
  // picture (`GET /api/media/{id}`), which of how many it is, "Előző
  // fénykép" / "Következő fénykép" with their words, and "Bezárás" back to
  // the person's page. For an account that may edit: "Legyen ez a fő kép",
  // "Előrébb a sorban" / "Hátrébb a sorban" (buttons, never dragging) and
  // "Fénykép eltávolítása" with a question that says how it can be undone.
  // Each is one change of the tree through the change layer
  // (lib/change.svelte.ts): the page's copy takes the new main photo at
  // once, so every avatar of the person changes without a reload, and the
  // "Mentve · Visszavonás" bar offers the undo.
  //
  // The list is the server's (`GET /api/people/{id}/photos`), asked for again
  // whenever the tree's revision changes.
  import { tick, untrack } from 'svelte';
  import AlertIcon from '../components/icons/AlertIcon.svelte';
  import BackIcon from '../components/icons/BackIcon.svelte';
  import CloseIcon from '../components/icons/CloseIcon.svelte';
  import DeleteIcon from '../components/icons/DeleteIcon.svelte';
  import ForwardIcon from '../components/icons/ForwardIcon.svelte';
  import StarIcon from '../components/icons/StarIcon.svelte';
  import { errorCode, type Api, type Change, type PersonPhotos } from '../lib/api';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes, SavedKind } from '../lib/change.svelte';
  import { format, t, type Lang } from '../lib/i18n';
  import { inApp } from '../lib/links';
  import { changeFailureText, type Failure } from '../lib/messages';
  import { moved, neighbours } from '../lib/photos/order';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';

  interface Props {
    api: Pick<Api, 'personPhotos' | 'setMainPhoto' | 'removePhoto' | 'orderPhotos'>;
    app: AppState;
    changes: Changes;
    index: TreeIndex;
    personId: string;
    photoId: string;
    lang: Lang;
    phone: boolean;
    /** Editing controls (an editor or administrator). */
    canEdit: boolean;
    /** The address of a photo itself, and of the photo's own screen. */
    mediaHref: (photoId: string) => string;
    viewHref: (photoId: string) => string;
    personHref: string;
    /** Another photo of the person, in place of this one. */
    onphoto: (photoId: string) => void;
    /** Bezárás (and after the photo was removed): the person's page. */
    onclose: () => void;
    onsignedout: () => void;
  }

  let {
    api,
    app,
    changes,
    index,
    personId,
    photoId,
    lang,
    phone,
    canEdit,
    mediaHref,
    viewHref,
    personHref,
    onphoto,
    onclose,
    onsignedout,
  }: Props = $props();

  const titleId = $props.id();

  const person = $derived(index.persons.get(personId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');

  let list = $state.raw<PersonPhotos | null>(null);
  let loadFailed = $state(false);
  let attempt = $state(0);
  const rev = $derived(index.rev);

  $effect(() => {
    const id = personId;
    void rev;
    void attempt;
    let current = true;
    loadFailed = false;
    api.personPhotos(id).then(
      (answer) => {
        if (current) list = answer;
      },
      (error: unknown) => {
        if (!current) return;
        const code = errorCode(error);
        if (code === 'not-signed-in') onsignedout();
        else loadFailed = true;
      },
    );
    return () => {
      current = false;
    };
  });

  const ids = $derived(list?.photos.map((photo) => photo.id) ?? []);
  const place = $derived(neighbours(ids, photoId));
  const missing = $derived(list !== null && place.at < 0);

  // --- the picture --------------------------------------------------------------------------
  let loaded = $state(false);
  let broken = $state(false);
  /** Counts "Próbálja újra" of a picture that did not load: the image is made anew. */
  let reload = $state(0);
  $effect(() => {
    void photoId;
    void reload;
    loaded = false;
    broken = false;
  });

  // --- changes ------------------------------------------------------------------------------
  let failure = $state<Failure | null>(null);
  let asking = $state(false);
  let failureBox: HTMLElement | undefined = $state();
  let question: HTMLElement | undefined = $state();
  /** Which button was pressed last: the focus stays on it (or its neighbour) afterwards. */
  let pressed = $state<string | null>(null);

  const editable = $derived(canEdit && !app.readOnly);

  async function run(
    action: string,
    send: (rev: number) => Promise<Change>,
    kind: SavedKind,
    op: 'set-main-photo' | 'order-photos' | 'remove-photo',
  ): Promise<boolean> {
    if (changes.busy || list === null) return false;
    failure = null;
    pressed = action;
    const at = list.rev;
    // The operation goes with the bar, for the question before "Visszavonás"
    // (lib/undo-confirm.ts): a new main photo and a new order are said apart.
    const outcome = await changes.run(() => send(at), kind, name, undefined, {
      op,
      subject: { person: personId },
    });
    if (outcome === null) return false;
    if (outcome.ok) return true;
    failure = outcome.failure;
    if (outcome.failure.code === 'not-linked') attempt += 1;
    if (outcome.failure.code !== 'not-signed-in') {
      void tick().then(() => failureBox?.focus());
    }
    return false;
  }

  function makeMain(): void {
    void run('main', (at) => api.setMainPhoto(personId, at, photoId), 'photos', 'set-main-photo');
  }

  function move(step: -1 | 1): void {
    const next = moved(ids, photoId, step);
    if (next === null) return;
    void run(
      step < 0 ? 'earlier' : 'later',
      (at) => api.orderPhotos(personId, at, next),
      'photos',
      'order-photos',
    );
  }

  async function remove(): Promise<void> {
    if (
      await run(
        'remove',
        (at) => api.removePhoto(personId, at, photoId),
        'photoRemoved',
        'remove-photo',
      )
    ) {
      asking = false;
      onclose();
    }
  }

  function ask(): void {
    asking = true;
    failure = null;
    void tick().then(() => question?.focus());
  }

  function keep(): void {
    asking = false;
    void tick().then(() =>
      document.querySelector<HTMLElement>('[data-action="remove-photo"]')?.focus(),
    );
  }

  // After a move the button pressed may be gone (the photo is first or last
  // now): the focus goes to the one beside it.
  $effect(() => {
    void ids;
    const last = untrack(() => pressed);
    if (last !== 'earlier' && last !== 'later') return;
    void tick().then(() => {
      if (document.activeElement && document.activeElement !== document.body) return;
      const target =
        document.querySelector<HTMLElement>(`[data-action="${last}"]`) ??
        document.querySelector<HTMLElement>('[data-action="earlier"], [data-action="later"]');
      target?.focus();
    });
  });

  // "Következő fénykép" onto the last photo takes that button away: the
  // focus goes to the one that is left ("Előző fénykép"), not to the top.
  let shownPhoto = untrack(() => photoId);
  $effect(() => {
    const now = photoId;
    if (now === shownPhoto) return;
    shownPhoto = now;
    void tick().then(() => {
      const active = document.activeElement;
      if (active && active !== document.body && active.isConnected) return;
      document
        .querySelector<HTMLElement>('[data-action="next"], [data-action="previous"]')
        ?.focus();
    });
  });

  function errorText(fail: Failure): string {
    return fail.code === 'not-linked'
      ? t(lang, 'photo.error.notLinked')
      : changeFailureText(lang, fail);
  }
</script>

<section
  class="photo-view"
  data-photo-view={photoId}
  data-person={personId}
  data-place={place.at}
  aria-labelledby="{titleId}-title"
>
  <header class="head">
    <div class="title-row">
      <h1 id="{titleId}-title" class="title" tabindex="-1">
        {format(lang, 'photo.view.title', { name })}
      </h1>
      {#if !phone}
        <a class="d-btn close" href={personHref} onclick={inApp(onclose)} data-action="close">
          <CloseIcon /><span>{t(lang, 'person.close')}</span>
        </a>
      {/if}
    </div>
    {#if list !== null && !missing}
      <p class="lead" data-count={ids.length}>
        {format(lang, 'photo.view.count', { n: place.at + 1, count: ids.length })}
      </p>
    {/if}
  </header>

  {#if loadFailed && list === null}
    <div class="d-message" data-kind="error" role="alert">
      <span class="d-message-text"><AlertIcon /><span>{t(lang, 'person.offline')}</span></span>
      <button type="button" class="d-btn d-btn-primary" onclick={() => (attempt += 1)}>
        {t(lang, 'common.retry')}
      </button>
    </div>
  {:else if missing}
    <p class="d-message" role="status" data-gone>
      <span class="d-message-text">{format(lang, 'photo.view.gone', { name })}</span>
    </p>
    <div class="choice">
      <a class="d-btn d-btn-primary" href={personHref} onclick={inApp(onclose)}>
        {t(lang, 'panel.open')}
      </a>
    </div>
  {:else}
    <div class="frame" data-loaded={loaded} data-broken={broken}>
      {#key `${photoId}/${reload}`}
        {#if !broken}
          <img
            src={mediaHref(photoId)}
            alt={place.at >= 0 ? format(lang, 'photo.view.alt', { name, n: place.at + 1 }) : name}
            data-loaded={loaded}
            onload={() => (loaded = true)}
            onerror={() => (broken = true)}
          />
        {/if}
      {/key}
      {#if broken}
        <div class="broken" role="alert">
          <p>{t(lang, 'photo.view.broken')}</p>
          <button type="button" class="d-btn" onclick={() => (reload += 1)}>
            {t(lang, 'common.retry')}
          </button>
        </div>
      {:else if !loaded}
        <p class="loading" role="status">{t(lang, 'photo.view.loading')}</p>
      {/if}
    </div>

    {#if list !== null && ids.length > 1}
      <nav class="steps" aria-label={t(lang, 'person.photos')}>
        {#if place.previous}
          {@const previous = place.previous}
          <a
            class="d-btn"
            href={viewHref(previous)}
            onclick={inApp(() => onphoto(previous))}
            data-action="previous"
          >
            <BackIcon /><span>{t(lang, 'photo.view.prev')}</span>
          </a>
        {/if}
        {#if place.next}
          {@const next = place.next}
          <a
            class="d-btn"
            href={viewHref(next)}
            onclick={inApp(() => onphoto(next))}
            data-action="next"
          >
            <span>{t(lang, 'photo.view.next')}</span><ForwardIcon />
          </a>
        {/if}
      </nav>
    {/if}

    {#if editable && list !== null}
      <div class="edit" data-editing>
        {#if place.at === 0}
          <p class="is-main" data-main>
            <StarIcon /><span>{t(lang, 'photo.view.isMain')}</span>
          </p>
        {:else}
          <div class="choice">
            <button
              type="button"
              class="d-btn"
              aria-disabled={changes.busy ? 'true' : undefined}
              onclick={makeMain}
              data-action="main"
            >
              <StarIcon /><span>{t(lang, 'photo.view.makeMain')}</span>
            </button>
          </div>
        {/if}
        {#if ids.length > 1}
          <div class="order">
            <p class="soft">{t(lang, 'photo.view.orderHint')}</p>
            <div class="choice">
              {#if place.previous}
                <button
                  type="button"
                  class="d-btn"
                  aria-disabled={changes.busy ? 'true' : undefined}
                  onclick={() => move(-1)}
                  data-action="earlier"
                >
                  <BackIcon /><span>{t(lang, 'photo.view.earlier')}</span>
                </button>
              {/if}
              {#if place.next}
                <button
                  type="button"
                  class="d-btn"
                  aria-disabled={changes.busy ? 'true' : undefined}
                  onclick={() => move(1)}
                  data-action="later"
                >
                  <span>{t(lang, 'photo.view.later')}</span><ForwardIcon />
                </button>
              {/if}
            </div>
          </div>
        {/if}

        {#if asking}
          <div class="confirm" data-confirm="remove-photo">
            <p class="question" tabindex="-1" bind:this={question}>
              {format(lang, 'photo.remove.question', { name })}
            </p>
            <p>{t(lang, 'photo.remove.undo')}</p>
            <div class="choice">
              <button
                type="button"
                class="d-btn d-btn-danger"
                aria-disabled={changes.busy ? 'true' : undefined}
                onclick={remove}
                data-action="remove-yes"
              >
                <DeleteIcon /><span>{t(lang, 'photo.remove.yes')}</span>
              </button>
              <button
                type="button"
                class="d-btn d-btn-quiet"
                onclick={keep}
                data-action="remove-no"
              >
                {t(lang, 'photo.remove.no')}
              </button>
            </div>
          </div>
        {:else}
          <div class="danger">
            <button
              type="button"
              class="d-btn d-btn-danger"
              onclick={ask}
              data-action="remove-photo"
            >
              <DeleteIcon /><span>{t(lang, 'photo.view.remove')}</span>
            </button>
          </div>
        {/if}

        {#if failure}
          <p
            class="d-message"
            data-kind="error"
            role="alert"
            tabindex="-1"
            data-failure={failure.code}
            bind:this={failureBox}
          >
            <span class="d-message-text"><AlertIcon /><span>{errorText(failure)}</span></span>
          </p>
        {/if}
      </div>
    {:else if canEdit && app.readOnly}
      <p class="soft" data-read-only>{t(lang, 'edit.readOnly')}</p>
    {/if}
  {/if}
</section>

<style>
  .photo-view {
    display: grid;
    align-content: start;
    gap: var(--space-4);
    width: 100%;
    max-width: calc(var(--page-width) + 12rem);
    margin: 0 auto;
    padding: var(--pad-card);
  }

  .photo-view p {
    margin: 0;
  }

  .head {
    display: grid;
    gap: var(--space-2);
  }

  .title-row {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--space-3);
  }

  .title {
    flex: 1 1 16rem;
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-title);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
    overflow-wrap: break-word;
  }

  .title:focus,
  .question:focus {
    outline: none;
  }

  .lead {
    font-size: var(--text-lead);
  }

  .soft {
    color: var(--color-text-soft);
  }

  /* One height whatever the picture: loading, loaded or broken, nothing below moves. */
  .frame {
    display: grid;
    /* One cell the size of the frame, so a tall photo's max-height has
       something definite to be a share of: it is fitted, not spilled. */
    grid-template: minmax(0, 1fr) / minmax(0, 1fr);
    place-items: center;
    height: min(34rem, 62vh);
    height: min(34rem, 62dvh);
    min-height: 14rem;
    padding: var(--space-2);
    border: var(--border-width-rule) solid var(--color-border);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .frame > * {
    grid-area: 1 / 1;
  }

  .frame img {
    display: block;
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
  }

  .frame img[data-loaded='false'] {
    visibility: hidden;
  }

  .broken {
    display: grid;
    justify-items: center;
    gap: var(--space-3);
    max-width: 26rem;
    padding: var(--space-3);
    text-align: center;
  }

  .steps,
  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  .steps {
    justify-content: space-between;
  }

  .edit {
    display: grid;
    gap: var(--space-4);
    padding-top: var(--space-4);
    border-top: var(--border-width-rule) solid var(--color-border);
  }

  .is-main {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: var(--font-weight-strong);
  }

  .order {
    display: grid;
    gap: var(--space-2);
  }

  .confirm {
    display: grid;
    gap: var(--space-3);
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-danger);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
  }

  .question {
    font-weight: var(--font-weight-strong);
  }

  .danger {
    display: grid;
    justify-items: start;
  }

  @media (max-height: 500px) {
    .frame {
      height: 20rem;
    }
  }
</style>
