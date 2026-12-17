<script lang="ts">
  // "Mentve.", "A meghívó megszűnt." and the like: said once, in the green
  // frame of the saved message, and read out by a screen reader.
  import CheckIcon from '../icons/CheckIcon.svelte';

  let { text }: { text: string } = $props();
</script>

<div class="d-message" role="status" data-done>
  <p class="d-message-text"><CheckIcon /><span>{text}</span></p>
</div>
