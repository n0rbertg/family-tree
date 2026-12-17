<script lang="ts">
  // What is wrong with a field of an admin form, in words right beside it:
  // oxblood with the alert icon (never colour alone), as the family's forms
  // do it (components/form/FieldError.svelte). The field points to it with
  // aria-describedby and is marked aria-invalid; the message is announced.
  import AlertIcon from '../icons/AlertIcon.svelte';

  interface Props {
    id: string;
    text: string;
  }

  let { id, text }: Props = $props();
</script>

<p class="adm-error field-error" {id} role="alert"><AlertIcon /><span>{text}</span></p>

<style>
  .field-error {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    line-height: var(--leading-tight);
  }
</style>
