<script lang="ts">
  // What is wrong with a field, in words, right beside it (oxblood, with the
  // alert icon and a word: never colour alone). The field points to it with
  // aria-describedby; the form's summary is what is announced.
  import { format, type Lang } from '../../lib/i18n';
  import type { FieldMessage } from '../../lib/edit/form';
  import AlertIcon from '../icons/AlertIcon.svelte';

  interface Props {
    id: string;
    lang: Lang;
    message?: FieldMessage | undefined;
  }

  let { id, lang, message }: Props = $props();
</script>

{#if message}
  <p class="field-error" {id}>
    <AlertIcon /><span>{format(lang, message.key, message.values ?? {})}</span>
  </p>
{/if}

<style>
  .field-error {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    margin: 0;
    color: var(--color-danger);
    font-weight: var(--font-weight-strong);
    line-height: var(--leading-tight);
  }
</style>
