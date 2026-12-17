<script lang="ts">
  // A download of the admin area (the tree as GEDCOM or ZIP, a kept state of
  // the tree): a real link to the API's GET route, which answers with
  // `Content-Disposition: attachment`, so the browser saves the file itself,
  // streamed to disk however large it is. A GET needs no X-FT-Request header
  // (docs/API.md, "Conventions"), and a download is not a fetch, so the CSP's
  // connect-src does not apply; no blob: URL and nothing held in memory.
  //
  // The route needs the admin window. A link cannot show the password prompt
  // when the answer is 403, so before the browser follows it the page asks
  // whether the window is open (and for more than a minute); if not, the
  // prompt comes first and the download starts after the right password.
  import { ApiError } from '../../lib/api';
  import { adminContext, attempt } from '../../lib/admin/context.svelte';
  import type { Failure } from '../../lib/messages';
  import { adminFailureText } from '../../lib/admin/words';
  import DownIcon from '../icons/DownIcon.svelte';

  interface Props {
    href: string;
    label: string;
    /** Extra words for a screen reader: which file (the date of a kept state). */
    describedby?: string;
    action?: string;
  }

  let { href, label, describedby, action }: Props = $props();

  const ctx = adminContext();
  let link: HTMLAnchorElement | undefined = $state();
  let fail = $state<Failure | null>(null);
  let checking = $state(false);
  /** The window was checked just now: the next click goes through. */
  let cleared = false;

  async function windowOpen(): Promise<void> {
    const stepUp = await ctx.api.stepUp();
    ctx.state.seen(stepUp);
    if (!stepUp.active || (stepUp.remaining ?? 0) < 60) {
      throw new ApiError(403, 'step-up-required');
    }
  }

  async function click(event: MouseEvent): Promise<void> {
    if (cleared) {
      cleared = false;
      return;
    }
    if (event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) {
      return;
    }
    event.preventDefault();
    if (checking) return;
    checking = true;
    fail = null;
    const outcome = await attempt(ctx.state, windowOpen);
    checking = false;
    if (!outcome.done) {
      fail = outcome.failure;
      return;
    }
    cleared = true;
    link?.click();
  }
</script>

<a
  class="d-btn"
  {href}
  download
  bind:this={link}
  onclick={click}
  aria-describedby={describedby}
  aria-disabled={checking ? 'true' : undefined}
  data-action={action}
>
  <DownIcon /><span>{label}</span>
</a>
{#if fail}
  <p class="adm-error" role="alert">{adminFailureText(ctx.lang, fail)}</p>
{/if}
