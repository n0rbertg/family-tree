<script lang="ts">
  // Two choices side by side, one of them on: Magyar | English, A | A+.
  interface Choice {
    value: string;
    /** What the button says. */
    text: string;
    /** What a screen reader says, where the text is a sign like "A+". */
    label?: string;
    /** The language of the text, where it is not the page's. */
    lang?: string;
  }

  interface Props {
    /** What the pair is for, for screen readers. */
    label: string;
    choices: readonly Choice[];
    value: string;
    /** Less padding, for the phone's strip, where two pairs share 360 px. */
    compact?: boolean;
    onchoose: (value: string) => void;
  }

  let { label, choices, value, compact = false, onchoose }: Props = $props();
</script>

<div class="switch" role="group" aria-label={label} data-compact={compact}>
  {#each choices as choice (choice.value)}
    <button
      type="button"
      aria-pressed={choice.value === value}
      aria-label={choice.label}
      lang={choice.lang}
      data-choice={choice.value}
      onclick={() => onchoose(choice.value)}
    >
      {choice.text}
    </button>
  {/each}
</div>

<style>
  /* Two buttons with a gap between them (for an unsteady hand), each with its
     own frame. The chosen one is drawn like every chosen thing of the site:
     straw paper, a thick green frame and bold words, so that it is told by
     shape and weight, not by colour alone. */
  .switch {
    display: inline-flex;
    flex: none;
    gap: var(--space-2);
  }

  button {
    min-width: var(--target);
    min-height: var(--target);
    padding: 0 var(--space-3);
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font: inherit;
    font-size: var(--text-bar);
    font-weight: var(--font-weight-body);
    line-height: var(--leading-tight);
    white-space: nowrap;
    cursor: pointer;
  }

  /* Still 56 px wide and as high as every target. */
  .switch[data-compact='true'] button {
    min-width: 56px;
    padding: 0 var(--space-2);
  }

  button[aria-pressed='true'] {
    border-color: var(--color-action);
    background: var(--color-toggle-on-bg);
    box-shadow: inset 0 0 0 2px var(--color-action);
    color: var(--color-toggle-on-text);
    font-weight: var(--font-weight-strong);
  }

  /* High contrast (Windows "Contrast themes"): the browser puts its own
     colours on every frame and drops the inner shadow, so the chosen one
     would be told by its weight alone. It takes the system's colours of a
     selected item instead, which every contrast theme keeps apart. */
  @media (forced-colors: active) {
    button[aria-pressed='true'] {
      border-color: SelectedItem;
      background: SelectedItem;
      color: SelectedItemText;
    }
  }
</style>
