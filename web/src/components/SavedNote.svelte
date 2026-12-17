<script lang="ts">
  // "Mentve: Kovács János adatai. · Visszavonás" (no mistake is final:
  // every save can be taken back): after every save, the straw message with its
  // undo button, which stays until the next save, whatever screen is shown
  // meanwhile. It names whose change it is, so that it is never taken for
  // the screen now shown. Once taken back it says so, without the button,
  // and the keyboard focus goes to what it says. An undo that the server
  // refuses leaves the bar in place with the reason; when pressing again
  // cannot help, the button goes. "Visszavonás" asks first (ConfirmUndo:
  // what will be taken back, and that an undo cannot be undone); nothing is
  // sent before "Igen, visszavonom".
  import { tick, untrack } from 'svelte';
  import type { Changes } from '../lib/change.svelte';
  import { format, t, type Lang } from '../lib/i18n';
  import { undoFailureText } from '../lib/messages';
  import { subjectOfSaved, type AskUndo, type NameOf } from '../lib/undo-confirm';
  import CheckIcon from './icons/CheckIcon.svelte';
  import UndoIcon from './icons/UndoIcon.svelte';

  interface Props {
    changes: Changes;
    lang: Lang;
    /** The account may undo (not after it became a viewer, not while the tree is read-only). */
    canUndo: boolean;
    /** "Biztosan visszavonja?" (the page's one ConfirmUndo). */
    confirm: AskUndo;
    /** The names of the people of the tree, for the question. */
    names: NameOf;
  }

  let { changes, lang, canUndo, confirm, names }: Props = $props();
  const id = $props.id();

  const saved = $derived(changes.saved);

  const words = $derived.by(() => {
    if (!saved) return '';
    if (saved.undone) return t(lang, 'saved.undone');
    if (saved.name === '') return t(lang, 'saved.text');
    switch (saved.kind) {
      case 'deleted':
        return format(lang, 'saved.deleted', { name: saved.name });
      case 'added':
        return format(lang, 'saved.added', { name: saved.name });
      case 'linked':
        return format(lang, 'saved.linked', { name: saved.name });
      case 'relations':
        return format(lang, 'saved.relations', { name: saved.name });
      case 'photo':
        return format(lang, 'saved.photo', { name: saved.name });
      case 'photos':
        return format(lang, 'saved.photos', { name: saved.name });
      case 'photoRemoved':
        return format(lang, 'saved.photoRemoved', { name: saved.name });
      default:
        return format(lang, 'saved.edited', { name: saved.name });
    }
  });

  let message: HTMLElement | undefined = $state();

  // An undo that went through (here or on the "Utolsó módosítás" line): the
  // button pressed goes, so the keyboard goes to what the bar says now
  // (a status message, WCAG 4.1.3), unless the screen moved on and its
  // heading has the focus already.
  let seen = untrack(() => changes.undos);
  $effect(() => {
    const count = changes.undos;
    if (count === seen) return;
    seen = count;
    void tick().then(() =>
      requestAnimationFrame(() => {
        const active = document.activeElement;
        if (!(active instanceof HTMLHeadingElement) || !active.isConnected) message?.focus();
      }),
    );
  });

  // An undo that was refused: the reason has the focus, since the button
  // pressed may go with the fresh copy of the tree.
  let reason: HTMLElement | undefined = $state();
  $effect(() => {
    if (!changes.saved?.failure) return;
    void tick().then(() =>
      requestAnimationFrame(() => {
        if (!(document.activeElement instanceof HTMLHeadingElement)) reason?.focus();
      }),
    );
  });

  let button: HTMLButtonElement | undefined = $state();

  async function undo(): Promise<void> {
    if (!saved || changes.busy) return;
    const asked = saved.seq;
    if (!(await confirm(subjectOfSaved(saved, names, lang), button ?? null))) return;
    // Still the change that was asked about, and not taken back meanwhile.
    const now = changes.saved;
    if (!now || changes.busy || now.seq !== asked || now.undone) return;
    await changes.undo(now.seq, now.name);
  }
</script>

{#if saved}
  <div class="saved" data-saved={saved.seq} data-undone={saved.undone}>
    {#if saved.undone || !saved.line}
      <div class="d-message" role="status">
        <span class="d-message-text" id="{id}-words" tabindex="-1" bind:this={message}>
          <CheckIcon /><span data-saved-words>{words}</span>
        </span>
        {#if !saved.undone && !saved.final && canUndo}
          <button
            type="button"
            class="d-btn"
            aria-disabled={changes.busy ? 'true' : undefined}
            aria-describedby="{id}-words"
            aria-haspopup="dialog"
            data-undo-bar
            bind:this={button}
            onclick={undo}
          >
            <UndoIcon /><span>{t(lang, changes.busy ? 'undo.busy' : 'action.undo')}</span>
          </button>
        {/if}
      </div>
    {/if}
    {#if saved.failure && !saved.undone}
      <p
        class="d-message"
        data-kind="error"
        role="alert"
        tabindex="-1"
        data-undo-failure={saved.failure.code}
        bind:this={reason}
      >
        <span class="d-message-text">{undoFailureText(lang, saved.failure)}</span>
      </p>
    {/if}
  </div>
{/if}

<style>
  .saved {
    display: grid;
    gap: var(--space-2);
    margin: var(--space-2) var(--space-3);
  }

  .saved p {
    margin: 0;
  }
</style>
