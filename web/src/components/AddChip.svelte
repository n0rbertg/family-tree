<script lang="ts">
  // "+ Apa hozzáadása" as a chip: drawn exactly like the dashed card of the
  // tree (the --tree-ghost-* tokens), so that one invitation has one look.
  interface Props {
    href: string;
    text: string;
    /** A plain click opens the form without loading a page. */
    onclick?: ((event: MouseEvent) => void) | undefined;
  }

  let { href, text, onclick }: Props = $props();
</script>

<a class="add" {href} {onclick} data-add-chip>{text}</a>

<style>
  .add {
    display: flex;
    align-items: center;
    min-height: var(--target);
    padding: var(--space-1) var(--space-3);
    border: var(--border-width) dashed var(--tree-ghost-border);
    border-radius: var(--radius-chip);
    background: var(--tree-ghost-bg);
    color: var(--tree-ghost-text);
    font-family: var(--font-tree);
    font-weight: var(--tree-name-weight);
    line-height: var(--leading-tight);
    text-decoration: none;
  }
</style>
