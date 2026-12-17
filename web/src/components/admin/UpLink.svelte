<script lang="ts">
  // The link up to the page above in the admin area ("Fiókok és meghívók"),
  // with the drawn arrow beside its word.
  import { inApp } from '../../lib/links';
  import BackIcon from '../icons/BackIcon.svelte';

  interface Props {
    label: string;
    href: string;
    onfollow: () => void;
  }

  let { label, href, onfollow }: Props = $props();
</script>

<a class="adm-up" {href} onclick={inApp(onfollow)} data-up><BackIcon /><span>{label}</span></a>
