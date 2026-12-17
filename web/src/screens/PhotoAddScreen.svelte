<script lang="ts">
  // "Fénykép hozzáadása" (/person/{id}/photo): on a
  // phone or tablet "Fénykép készítése most" (the camera straight away) and
  // "Fénykép kiválasztása" (the gallery), on a desktop the second alone (two
  // real file inputs); then the picture as it will be added, with Forgatás,
  // Mentés and Mégse in view beside or under it; worded progress while it is
  // sent and while the server works; "A fénykép felkerült." with the picture
  // when it is done, and the "Mentve · Visszavonás" bar above
  // (lib/change.svelte.ts).
  //
  // The work is done by the page's one Uploader (lib/photos/uploader.svelte.ts),
  // which outlives this screen: leaving it keeps the chosen file and an
  // upload under way, and coming back shows them again. Every refusal says
  // in words what happened and what to do (lib/photos/words.ts); a failure
  // that sending again can mend keeps the file for "Próbálja újra".
  import { tick, untrack } from 'svelte';
  import AlertIcon from '../components/icons/AlertIcon.svelte';
  import CheckIcon from '../components/icons/CheckIcon.svelte';
  import ForwardIcon from '../components/icons/ForwardIcon.svelte';
  import PhotoIcon from '../components/icons/PhotoIcon.svelte';
  import PictureIcon from '../components/icons/PictureIcon.svelte';
  import RotateIcon from '../components/icons/RotateIcon.svelte';
  import type { AppState } from '../lib/app.svelte';
  import type { Changes } from '../lib/change.svelte';
  import { format, t, type Lang } from '../lib/i18n';
  import { revealWithMessage } from '../lib/focus-clear';
  import { inApp } from '../lib/links';
  import { drawTurned, openPicture, toJpeg } from '../lib/photos/picture';
  import { ACCEPT } from '../lib/photos/sniff';
  import type { Uploader } from '../lib/photos/uploader.svelte';
  import { failureKey, progressWords, remedy, waitOf, type Progress } from '../lib/photos/words';
  import type { TreeIndex } from '../lib/tree/model';
  import { fullName } from '../lib/tree/names';

  interface Props {
    uploader: Uploader;
    app: AppState;
    changes: Changes;
    index: TreeIndex;
    personId: string;
    lang: Lang;
    phone: boolean;
    personHref: string;
    /** The address of a photo's small version. */
    thumbHref: (photoId: string) => string;
    /** "Adatlap megnyitása" after the photo was added. */
    onopen: () => void;
    /** Mégse: back to where the screen was opened from. */
    onleave: () => void;
    /** The session ended while the photo was on its way: "Rendben" goes on to signing in. */
    onsignedout: () => void;
    /** The session ended at an earlier visit of this screen, so the file chosen then is gone. */
    lost?: boolean;
    /** "Fénykép hozzáadása" of another person (an unfinished upload of theirs). */
    addHref: (personId: string) => string;
    onopenadd: (personId: string) => void;
  }

  let {
    uploader,
    app,
    changes,
    index,
    personId,
    lang,
    phone,
    personHref,
    thumbHref,
    onopen,
    onleave,
    onsignedout,
    lost = false,
    addHref,
    onopenadd,
  }: Props = $props();

  const id = $props.id();

  const person = $derived(index.persons.get(personId));
  const name = $derived(person ? fullName(person, lang) || t(lang, 'tree.unknownName') : '');

  /** The uploader is working for this person. */
  const mine = $derived(uploader.heldFor(personId));
  /** An upload for somebody else is under way: one at a time. */
  const elsewhere = $derived(
    !mine && uploader.person !== null && (uploader.busy || uploader.stage === 'waiting'),
  );
  /**
   * An upload for somebody else failed and holds what "Próbálja újra"
   * needs (the file, or a photo the server keeps): it is not dropped
   * without asking.
   */
  const heldElsewhere = $derived(!mine && uploader.person !== null && uploader.unfinished);
  const elsewhereName = $derived.by(() => {
    const other = uploader.person === null ? undefined : index.persons.get(uploader.person);
    return other ? fullName(other, lang) || t(lang, 'tree.unknownName') : '';
  });
  const stage = $derived(mine ? uploader.stage : 'empty');

  // A file chosen for somebody else and not sent, or a photo added earlier:
  // this screen starts afresh. (An upload under way stays: it is said.)
  untrack(() => {
    if (
      uploader.stage === 'done' ||
      (!uploader.heldFor(personId) &&
        !uploader.busy &&
        uploader.stage !== 'waiting' &&
        !uploader.unfinished)
    ) {
      uploader.clear();
    }
  });

  /**
   * A phone or tablet (its main pointer is a finger): the camera gets a
   * button of its own, so nobody has to find it inside the system's chooser
   * ("Take a photo now" beside "Choose from this device").
   */
  const touch =
    typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches;

  let input: HTMLInputElement | undefined = $state();
  let camera: HTMLInputElement | undefined = $state();

  function choose(): void {
    if (uploader.busy || elsewhere || heldElsewhere) return;
    input?.click();
  }

  function takePhoto(): void {
    if (uploader.busy || elsewhere || heldElsewhere) return;
    camera?.click();
  }

  function picked(from: HTMLInputElement | undefined): void {
    const file = from?.files?.[0];
    // The same file may be chosen again later (after a refusal).
    if (from) from.value = '';
    if (file) void uploader.choose(personId, file);
  }

  /** "Elvetem, és itt választok": the other person's unfinished upload is dropped. */
  function dropHeld(): void {
    uploader.clear();
  }

  // A file dragged onto the screen on a desktop (never the only way).
  function dragover(event: DragEvent): void {
    if (event.dataTransfer?.types.includes('Files')) event.preventDefault();
  }
  function drop(event: DragEvent): void {
    const file = event.dataTransfer?.files[0];
    if (!file) return;
    event.preventDefault();
    if (!uploader.busy && !elsewhere && !heldElsewhere && stage !== 'done') {
      void uploader.choose(personId, file);
    }
  }

  // --- the picture as it will be added ----------------------------------------------------
  const previewFile = $derived(
    mine && !['empty', 'checking', 'refused', 'done'].includes(uploader.stage)
      ? uploader.file
      : null,
  );
  let picture = $state.raw<HTMLImageElement | null>(null);
  /** This browser cannot show it. */
  let noPreview = $state(false);
  $effect(() => {
    const file = previewFile;
    picture = null;
    noPreview = false;
    if (file === null) return;
    let current = true;
    void openPicture(file).then((image) => {
      if (!current) return;
      if (image) {
        picture = image;
      } else {
        noPreview = true;
        uploader.unreadable();
      }
    });
    return () => {
      current = false;
    };
  });

  let canvas: HTMLCanvasElement | undefined = $state();
  $effect(() => {
    if (canvas && picture) drawTurned(canvas, picture, uploader.rotation, phone ? 340 : 480);
  });

  // --- words ------------------------------------------------------------------------------
  const progress = $derived.by((): Progress | null => {
    switch (stage) {
      case 'checking':
      case 'converting':
      case 'processing':
      case 'attaching':
        return { stage };
      case 'sending':
        return { stage: 'sending', sent: uploader.sent, total: uploader.total };
      default:
        return null;
    }
  });
  const progressText = $derived.by(() => {
    if (!progress) return '';
    const words = progressWords(progress);
    return format(lang, words.key, words.values);
  });
  const percent = $derived(
    progress?.stage === 'sending' ? (progressWords(progress).values.n ?? 0) : null,
  );
  /**
   * What a screen reader is told: the stage only, once per stage. The
   * percentage and the seconds of a wait change all the time; they are on
   * the screen and in the progress bar, not read out at every step.
   */
  const spoken = $derived.by(() => {
    if (stage === 'waiting' && failure) {
      return t(
        lang,
        failure.code === 'rate-limited' ? 'photo.wait.rateSaid' : 'photo.wait.busySaid',
      );
    }
    if (!progress) return '';
    if (progress.stage === 'sending') return t(lang, 'photo.progress.sendingSaid');
    return progressText;
  });

  const failure = $derived(mine ? uploader.failure : null);
  const what = $derived(failure ? remedy(failure) : null);
  const failureText = $derived(
    failure ? format(lang, failureKey(failure), { n: waitOf(failure) }) : '',
  );
  const waitText = $derived(
    stage === 'waiting' && failure
      ? format(lang, failure.code === 'rate-limited' ? 'photo.wait.rate' : 'photo.wait.busy', {
          n: uploader.wait,
        })
      : '',
  );

  /** Taken back with "Visszavonás" while this screen still says it was added. */
  const undone = $derived(
    stage === 'done' &&
      uploader.seq > 0 &&
      changes.saved?.seq === uploader.seq &&
      changes.saved.undone,
  );

  function save(): void {
    if (uploader.busy) return;
    void uploader.send(() => (picture ? toJpeg(picture) : Promise.resolve(null)));
  }

  function cancel(): void {
    if (stage === 'processing' || stage === 'attaching') return;
    uploader.cancel();
    onleave();
  }

  // --- where the keyboard focus goes --------------------------------------------------------
  let caption: HTMLElement | undefined = $state();
  let actions: HTMLElement | undefined = $state();
  let message: HTMLElement | undefined = $state();
  let doneHeading: HTMLElement | undefined = $state();
  let shown = untrack(() => stage);
  $effect(() => {
    const now = stage;
    const before = shown;
    shown = now;
    if (now === before) return;
    void tick().then(() => {
      if (now === 'ready' && before === 'checking') showChosen();
      else if ((now === 'refused' || now === 'failed') && failure) showFailure();
      else if (now === 'done') doneHeading?.focus();
    });
  });

  /**
   * Something went wrong: the message takes the focus, and the page moves
   * so that the message and the buttons it names (Próbálja újra, Mégse)
   * are in view together, as with a chosen picture.
   */
  function showFailure(): void {
    if (!message) return;
    message.focus({ preventScroll: true });
    revealWithMessage(message, actions ?? null);
  }

  /**
   * A picture was chosen: its caption takes the focus, and the page moves
   * so that the caption, the picture, Forgatás, Mentés and Mégse are in
   * view together (clear of the bars that stick to the window's edges).
   */
  function showChosen(): void {
    if (!caption) return;
    caption.focus({ preventScroll: true });
    revealWithMessage(caption, actions ?? null);
  }

  const sending = $derived(
    stage === 'sending' ||
      stage === 'processing' ||
      stage === 'attaching' ||
      stage === 'converting',
  );
</script>

{#snippet status()}
  <!-- The stage alone is read out (once); the percentage and the seconds are
       seen, and the bar carries its value. -->
  <p class="visually-hidden" aria-live="polite" data-spoken>{spoken}</p>
  {#if progress || waitText !== ''}
    <div class="status" data-progress={progress?.stage ?? ''}>
      {#if progress}
        <p class="progress-words" aria-hidden="true">{progressText}</p>
        {#if percent !== null}
          <progress max="100" value={percent} aria-label={t(lang, 'photo.progress.label')}
          ></progress>
        {:else}
          <progress aria-label={t(lang, 'photo.progress.label')}></progress>
        {/if}
      {/if}
      {#if waitText !== ''}
        <p class="d-message" data-waiting={uploader.wait} aria-hidden="true">
          <span class="d-message-text">{waitText}</span>
        </p>
      {/if}
    </div>
  {/if}
{/snippet}

{#snippet failed()}
  {#if failure && (stage === 'failed' || stage === 'refused')}
    <p
      class="d-message"
      data-kind="error"
      role="alert"
      tabindex="-1"
      data-failure={failure.code}
      data-remedy={what}
      bind:this={message}
    >
      <span class="d-message-text"><AlertIcon /><span>{failureText}</span></span>
    </p>
  {/if}
{/snippet}

{#snippet buttons()}
  <div class="choice" bind:this={actions}>
    {#if what === 'signin' && stage === 'failed'}
      <button type="button" class="d-btn d-btn-primary" onclick={onsignedout} data-action="signin">
        {t(lang, 'photo.signedOut.ok')}
      </button>
      <button type="button" class="d-btn d-btn-quiet" onclick={cancel} data-action="cancel">
        {t(lang, 'common.cancel')}
      </button>
    {:else if stage === 'empty' || stage === 'checking' || stage === 'refused'}
      {#if touch}
        <button
          type="button"
          class="d-btn {stage === 'refused' ? '' : 'd-btn-primary'} pick"
          aria-disabled={stage === 'checking' ? 'true' : undefined}
          onclick={takePhoto}
          data-action="camera"
        >
          <PhotoIcon /><span>{t(lang, 'photo.add.camera')}</span>
        </button>
      {/if}
      <button
        type="button"
        class="d-btn {stage === 'refused' || touch ? '' : 'd-btn-primary'} pick"
        aria-disabled={stage === 'checking' ? 'true' : undefined}
        onclick={choose}
        data-action="choose"
      >
        <PictureIcon /><span>
          {t(lang, stage === 'refused' ? 'photo.add.chooseOther' : 'photo.add.choose')}
        </span>
      </button>
      <button type="button" class="d-btn d-btn-quiet" onclick={cancel} data-action="cancel">
        {t(lang, 'common.cancel')}
      </button>
    {:else}
      {#if stage === 'ready' || stage === 'waiting' || sending || (stage === 'failed' && what === 'retry')}
        <button
          type="button"
          class="d-btn d-btn-primary"
          aria-disabled={sending ? 'true' : undefined}
          onclick={save}
          data-action="save"
        >
          {t(lang, sending ? 'edit.saving' : stage === 'ready' ? 'photo.add.save' : 'common.retry')}
        </button>
      {/if}
      {#if stage !== 'processing' && stage !== 'attaching'}
        <button type="button" class="d-btn d-btn-quiet" onclick={cancel} data-action="cancel">
          {t(lang, 'common.cancel')}
        </button>
      {/if}
      {#if !sending}
        <button type="button" class="d-btn" onclick={choose} data-action="choose">
          <PictureIcon /><span>{t(lang, 'photo.add.chooseOther')}</span>
        </button>
      {/if}
    {/if}
  </div>
{/snippet}

<section
  class="photo-add"
  data-photo-add={personId}
  data-stage={stage}
  aria-labelledby="{id}-title"
  ondragover={dragover}
  ondrop={drop}
>
  <header class="head">
    <h1 id="{id}-title" class="title" tabindex="-1">{t(lang, 'photo.add.title')}</h1>
    {#if name !== ''}<p class="lead">{format(lang, 'photo.add.lead', { name })}</p>{/if}
  </header>

  <input
    bind:this={input}
    type="file"
    accept={ACCEPT}
    hidden
    tabindex="-1"
    data-photo-input
    onchange={() => picked(input)}
  />
  {#if touch}
    <!-- The camera itself: what it takes is a JPEG. -->
    <input
      bind:this={camera}
      type="file"
      accept={ACCEPT}
      capture="environment"
      hidden
      tabindex="-1"
      data-camera-input
      onchange={() => picked(camera)}
    />
  {/if}

  {#if app.readOnly && (stage === 'empty' || stage === 'checking' || stage === 'refused')}
    <p class="d-message" data-kind="error" role="status" data-read-only>
      <span class="d-message-text">
        <AlertIcon /><span>{t(lang, 'photo.error.readOnly')}</span>
      </span>
    </p>
    <div class="choice">
      <a class="d-btn" href={personHref} onclick={inApp(onleave)}>{t(lang, 'panel.open')}</a>
    </div>
  {:else if elsewhere}
    <p class="d-message" role="status" data-busy-elsewhere>
      <span class="d-message-text">
        {format(lang, 'photo.add.busyElsewhere', { name: elsewhereName })}
      </span>
    </p>
    <div class="choice">
      <a class="d-btn" href={personHref} onclick={inApp(onleave)}>{t(lang, 'panel.open')}</a>
    </div>
  {:else if heldElsewhere && uploader.person !== null}
    {@const other = uploader.person}
    <p class="d-message" role="status" data-held-elsewhere={other}>
      <span class="d-message-text">
        {format(lang, 'photo.add.heldElsewhere', { name: elsewhereName })}
      </span>
    </p>
    <div class="choice">
      <a
        class="d-btn d-btn-primary"
        href={addHref(other)}
        onclick={inApp(() => onopenadd(other))}
        data-action="held-back"
      >
        <ForwardIcon /><span>{t(lang, 'photo.add.heldBack')}</span>
      </a>
      <button type="button" class="d-btn" onclick={dropHeld} data-action="held-drop">
        {t(lang, 'photo.add.heldDrop')}
      </button>
    </div>
  {:else if stage === 'done'}
    <div class="done" data-done={uploader.photo} data-undone={undone}>
      {#if undone}
        <p class="done-title" tabindex="-1" bind:this={doneHeading}>
          {t(lang, 'photo.done.undone')}
        </p>
      {:else}
        {#if uploader.photo}
          <img
            class="done-photo"
            src={thumbHref(uploader.photo)}
            alt={format(lang, 'person.photo', { name })}
          />
        {/if}
        <div class="done-words">
          <h2 class="done-title" tabindex="-1" bind:this={doneHeading}>
            <CheckIcon /><span>{t(lang, 'photo.done')}</span>
          </h2>
          <p>{format(lang, 'photo.done.lead', { name })}</p>
        </div>
      {/if}
    </div>
    <div class="choice">
      <a class="d-btn d-btn-primary" href={personHref} onclick={inApp(onopen)} data-action="open">
        {t(lang, 'panel.open')}
      </a>
      <button type="button" class="d-btn" onclick={() => uploader.clear()} data-action="another">
        <PhotoIcon /><span>{t(lang, 'photo.done.another')}</span>
      </button>
    </div>
  {:else if previewFile}
    <!-- The picture, and beside it (under it on a phone) what can be done
         with it: Forgatás, Mentés and Mégse stay in view with it. -->
    <div class="work">
      <figure class="preview" data-rotation={uploader.rotation}>
        <figcaption class="caption" tabindex="-1" bind:this={caption}>
          {t(lang, 'photo.add.preview')}
        </figcaption>
        <div class="frame">
          {#if picture}
            <!-- Named by the figure's caption above it. -->
            <canvas bind:this={canvas} aria-hidden="true" data-preview></canvas>
          {:else if noPreview}
            <p class="no-preview">{t(lang, 'photo.add.noPreview')}</p>
          {:else}
            <p class="soft">{t(lang, 'photo.view.loading')}</p>
          {/if}
        </div>
      </figure>
      <div class="side">
        {#if !noPreview}
          <button
            type="button"
            class="d-btn rotate"
            aria-disabled={sending || stage === 'waiting' ? 'true' : undefined}
            aria-describedby="{id}-rotate"
            onclick={() => uploader.rotate()}
            data-action="rotate"
          >
            <RotateIcon /><span>{t(lang, 'photo.rotate')}</span>
          </button>
        {/if}
        {@render status()}
        {@render failed()}
        {@render buttons()}
        {#if !noPreview}
          <p class="soft" id="{id}-rotate">{t(lang, 'photo.rotate.hint')}</p>
        {/if}
      </div>
    </div>
  {:else}
    {#if lost && stage === 'empty'}
      <p class="d-message" role="status" data-lost>
        <span class="d-message-text">{t(lang, 'photo.add.lost')}</span>
      </p>
    {/if}
    {#if stage !== 'checking'}
      <p class="soft hint">{t(lang, 'photo.add.hint')}</p>
    {/if}
    {@render status()}
    {@render failed()}
    {@render buttons()}
  {/if}
</section>

<style>
  .photo-add {
    display: grid;
    align-content: start;
    gap: var(--space-5);
    width: 100%;
    max-width: var(--page-width);
    margin: 0 auto;
    padding: var(--pad-card);
  }

  .photo-add p {
    margin: 0;
  }

  .head {
    display: grid;
    gap: var(--space-2);
  }

  .title {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-title);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }

  .title:focus,
  .caption:focus,
  .done-title:focus {
    outline: none;
  }

  .lead {
    font-size: var(--text-lead);
  }

  .soft {
    color: var(--color-text-soft);
  }

  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
  }

  /* The big "Fénykép kiválasztása": as wide as a phone's screen, a little more on a desktop. */
  .pick {
    min-width: min(100%, 20rem);
  }

  .preview {
    display: grid;
    gap: var(--space-2);
    margin: 0;
  }

  .caption {
    font-weight: var(--font-weight-strong);
  }

  /* The picture and what can be done with it. On a phone one under the
     other; the picture is kept short enough that Forgatás, Mentés and Mégse
     fit under it in the window. Wider: the buttons beside the picture. */
  .work {
    display: grid;
    gap: var(--space-4);
    align-items: start;
  }

  .side {
    display: grid;
    gap: var(--space-3);
    justify-items: start;
  }

  @media (min-width: 700px) {
    .work {
      grid-template-columns: minmax(0, 1fr) minmax(14rem, 20rem);
    }
  }

  /* The box keeps its height while the picture is opened and turned: the
     buttons do not jump. */
  .frame {
    display: grid;
    place-items: center;
    min-height: min(16rem, 30dvh);
    padding: var(--space-3);
    border: var(--border-width-rule) solid var(--color-border);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .frame canvas {
    display: block;
    width: auto;
    height: auto;
    max-width: 100%;
    max-height: max(8rem, min(26rem, calc(100dvh - 30rem)));
    border-radius: var(--radius-chip);
  }

  @media (min-width: 700px) {
    .frame canvas {
      max-height: max(10rem, min(26rem, calc(100dvh - 18rem)));
    }
  }

  .no-preview {
    max-width: 30rem;
  }

  .status {
    display: grid;
    gap: var(--space-2);
  }

  .status:empty {
    display: none;
  }

  .progress-words {
    font-weight: var(--font-weight-strong);
  }

  progress {
    width: 100%;
    height: 1rem;
    accent-color: var(--color-action);
  }

  .done {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-4);
    padding: var(--space-4);
    border: var(--border-width) solid var(--color-action);
    border-radius: var(--radius-panel);
    background: var(--color-surface-strong);
  }

  .done-photo {
    display: block;
    width: 9rem;
    height: 11.25rem;
    border-radius: var(--radius-chip);
    background: var(--color-avatar-bg);
    object-fit: cover;
    object-position: 50% 20%;
  }

  .done-words {
    display: grid;
    flex: 1 1 14rem;
    gap: var(--space-2);
  }

  .done-title {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }
</style>
