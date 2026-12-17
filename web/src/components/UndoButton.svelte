<script lang="ts">
  // "Visszavonás" beside "Utolsó módosítás: Ön, ma 10:42": takes back the
  // caller's own latest change (POST /api/undo), after asking first
  // (ConfirmUndo: what will be taken back, from the change's `op` and
  // `subject`, or from the "Mentve" bar when it holds the same change).
  // Nothing is sent before "Igen, visszavonom". What it did, or why it
  // could not, is said on the "Mentve" bar (SavedNote), which stays when
  // this line changes with the fresh copy of the tree; "Visszavonva." then
  // has the keyboard focus.
  import type { LastChange } from '../lib/api';
  import type { Changes } from '../lib/change.svelte';
  import { t, type Lang } from '../lib/i18n';
  import { subjectOfLastChange, type AskUndo, type NameOf } from '../lib/undo-confirm';
  import UndoIcon from './icons/UndoIcon.svelte';

  interface Props {
    changes: Changes;
    lang: Lang;
    change: LastChange;
    /** The person whose line it is (their id). */
    person: string;
    /** The names of the people of the tree, for the question. */
    names: NameOf;
    /** "Biztosan visszavonja?" (the page's one ConfirmUndo). */
    confirm: AskUndo;
  }

  let { changes, lang, change, person, names, confirm }: Props = $props();

  let button: HTMLButtonElement | undefined = $state();

  async function undo(): Promise<void> {
    if (changes.busy) return;
    const seq = change.seq;
    const owner = { id: person, name: names(person) ?? '' };
    const subject = subjectOfLastChange(change, owner, names, lang, changes.saved);
    if (!(await confirm(subject, button ?? null))) return;
    if (changes.busy) return;
    await changes.undo(seq);
  }
</script>

<button
  type="button"
  class="d-btn undo"
  data-undo={change.seq}
  aria-disabled={changes.busy ? 'true' : undefined}
  aria-haspopup="dialog"
  bind:this={button}
  onclick={undo}
>
  <UndoIcon /><span>{t(lang, 'action.undo')}</span>
</button>

<style>
  .undo {
    flex: none;
    padding-inline: var(--space-3);
  }
</style>
