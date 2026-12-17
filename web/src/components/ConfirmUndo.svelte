<script lang="ts">
  // "Biztosan visszavonja?": the question every "Visszavonás" asks before
  // anything is sent (the "Mentve" bar, the "Utolsó módosítás" line). An undo
  // cannot itself be undone, and a press by mistake (say right after adding a
  // parent) would silently take back an entry, so it says what will be taken
  // back (lib/undo-confirm.ts) and that this cannot be reversed.
  //
  // A modal dialog of the browser's own (<dialog>, showModal): the rest of the
  // page cannot be reached while it is open (the focus stays inside), it is
  // named by its question, and Escape closes it like "Nem, maradjon így".
  // The safe answer comes first and has the focus, so a held-down Enter or a
  // second press of Space lands on it, never on "Igen, visszavonom"; the
  // dialog also ignores the repeats of a key held down. A double click or
  // double tap on "Visszavonás" cannot confirm either: the confirming button
  // does nothing for a moment after the dialog opens, and nothing with the
  // second click of a double click, wherever the dialog has put it.
  // Closing gives the focus back to the button that opened it.
  //
  // One dialog for the whole signed-in site (Shell): `ask` is handed to the
  // buttons, so that the dialog stands outside the line or bar they are in.
  import { tick } from 'svelte';
  import { t, type Lang } from '../lib/i18n';
  import { undoQuestion, type UndoSubject } from '../lib/undo-confirm';
  import UndoIcon from './icons/UndoIcon.svelte';

  interface Props {
    lang: Lang;
  }

  let { lang }: Props = $props();
  const id = $props.id();

  /** How long after opening the confirming button ignores a press (a double click's second half). */
  const GUARD_MS = 600;

  let dialog: HTMLDialogElement | undefined = $state();
  let safe: HTMLButtonElement | undefined = $state();
  let subject = $state<UndoSubject | null>(null);
  let opener: HTMLElement | null = null;
  let openedAt = 0;
  let confirmed = false;
  let answer: ((yes: boolean) => void) | null = null;
  /** The guard is over (data-armed, for the browser tests). */
  let armed = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;

  $effect(() => () => clearTimeout(timer));

  const words = $derived(subject ? undoQuestion(subject, lang) : null);

  /**
   * Asks about `about`; true once the user has said yes (the dialog is
   * closed by then and the focus is back on `from`), false for no, Escape,
   * or when a question is open already.
   */
  export async function ask(about: UndoSubject, from: HTMLElement | null): Promise<boolean> {
    if (dialog?.open || answer !== null) return false;
    subject = about;
    opener = from;
    confirmed = false;
    let resolve: (yes: boolean) => void = () => {};
    const answered = new Promise<boolean>((done) => (resolve = done));
    answer = resolve;
    await tick();
    if (!dialog) {
      answer = null;
      resolve(false);
      return answered;
    }
    dialog.showModal();
    openedAt = performance.now();
    armed = false;
    clearTimeout(timer);
    timer = setTimeout(() => (armed = true), GUARD_MS);
    safe?.focus();
    return answered;
  }

  function no(): void {
    dialog?.close();
  }

  function yes(event: MouseEvent): void {
    // The second half of a double click, or a press too soon after the
    // dialog came up: not a deliberate answer.
    if (event.detail > 1 || performance.now() - openedAt < GUARD_MS) return;
    confirmed = true;
    dialog?.close();
  }

  function keydown(event: KeyboardEvent): void {
    // A key held down on "Visszavonás" goes on repeating into the dialog.
    if (event.repeat && (event.key === 'Enter' || event.key === ' ')) {
      event.preventDefault();
      return;
    }
    // Escape is "Nem, maradjon így", and only that: the sheet or form
    // behind does not close with it (they leave a handled Escape alone).
    if (event.key === 'Escape') {
      event.preventDefault();
      dialog?.close();
    }
  }

  function closed(): void {
    const from = opener;
    const go = confirmed;
    opener = null;
    confirmed = false;
    armed = false;
    clearTimeout(timer);
    const tell = answer;
    answer = null;
    if (from?.isConnected) from.focus();
    tell?.(go);
  }
</script>

<dialog
  class="undo-confirm"
  aria-labelledby="{id}-title"
  aria-describedby="{id}-what {id}-after"
  data-confirm="undo"
  data-armed={armed}
  bind:this={dialog}
  onkeydown={keydown}
  onclose={closed}
>
  {#if words}
    <h2 id="{id}-title" class="title">{words.title}</h2>
    <p id="{id}-what" class="what" data-undo-what>{words.what}</p>
    <p id="{id}-after" class="after">{words.after}</p>
    <div class="choice">
      <button type="button" class="d-btn" data-answer="no" bind:this={safe} onclick={no}>
        {t(lang, 'undo.confirm.no')}
      </button>
      <button type="button" class="d-btn d-btn-danger" data-answer="yes" onclick={yes}>
        <UndoIcon /><span>{t(lang, 'undo.confirm.yes')}</span>
      </button>
    </div>
  {/if}
</dialog>

<style>
  .undo-confirm {
    box-sizing: border-box;
    width: min(36rem, 100% - 2 * var(--space-4));
    max-height: calc(100% - 2 * var(--space-4));
    overflow: auto;
    padding: var(--pad-card);
    border: var(--border-width) solid var(--color-danger);
    border-radius: var(--radius-panel);
    background: var(--color-surface);
    color: var(--color-text);
    box-shadow: var(--shadow-panel);
    font-size: var(--text-body);
    line-height: var(--leading-body);
  }

  .undo-confirm[open] {
    display: grid;
    gap: var(--space-3);
  }

  .undo-confirm::backdrop {
    background: var(--color-scrim);
  }

  .title {
    margin: 0;
    font-family: var(--font-heading);
    font-size: var(--text-heading);
    font-weight: var(--font-weight-heading);
    line-height: var(--leading-tight);
  }

  .title,
  .what,
  .after {
    overflow-wrap: anywhere;
  }

  .what {
    margin: 0;
    font-weight: var(--font-weight-strong);
  }

  .after {
    margin: 0;
  }

  /*
   * The two answers stay in view when the question is taller than the
   * window (a phone held sideways or with its keyboard open, A+): the words
   * scroll under them, so that "Igen, visszavonom" is never hidden below.
   * The row covers the dialog's own bottom padding with the same paper, so
   * that nothing shows through beneath it.
   */
  .choice {
    position: sticky;
    bottom: calc(-1 * var(--pad-card));
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-3);
    margin: 0 0 calc(-1 * var(--pad-card));
    padding: var(--space-2) 0 var(--pad-card);
    background: var(--color-surface);
  }

  /* A label too long for a narrow window wraps instead of pushing out of the frame. */
  .choice .d-btn {
    max-width: 100%;
  }

  .choice .d-btn span {
    overflow-wrap: anywhere;
  }

  /* On a phone the two answers stand one above the other, the safe one on top. */
  @media (max-width: 699px) {
    .choice {
      flex-direction: column;
    }
  }

  /* The narrowest phones (320 px, A+): less frame, so that the words and the answers fit. */
  @media (max-width: 379px) {
    .undo-confirm {
      width: calc(100% - 2 * var(--space-2));
      max-height: calc(100% - 2 * var(--space-2));
      padding: var(--space-3);
    }

    .choice {
      bottom: calc(-1 * var(--space-3));
      margin-bottom: calc(-1 * var(--space-3));
      padding-bottom: var(--space-3);
    }
  }
</style>
