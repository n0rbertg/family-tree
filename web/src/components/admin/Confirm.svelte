<script lang="ts">
  // A question before something that is hard to take back (signing a device
  // out, disabling an account, ending an invite): what will happen in words,
  // then "Mégse" and the one button that does it. The question takes the
  // focus, so a screen reader says it and a second press of Enter does not
  // carry it out by itself. Mégse gives the focus back to the button that
  // asked (`trigger`, its data-action), which comes back in the question's
  // place; without one, to the first button there.
  import { onMount, tick } from 'svelte';
  import { t, type Lang } from '../../lib/i18n';

  interface Props {
    lang: Lang;
    question: string;
    /** The sentences that say what will happen. */
    lines?: readonly string[];
    confirm: string;
    busy?: boolean;
    onconfirm: () => void;
    oncancel: () => void;
    /** The data-action of the button that opened the question. */
    trigger?: string;
  }

  let {
    lang,
    question,
    lines = [],
    confirm,
    busy = false,
    onconfirm,
    oncancel,
    trigger,
  }: Props = $props();

  let asked: HTMLElement | undefined = $state();
  let root: HTMLElement | undefined = $state();
  /** Where the question stands: its parent and the element before it. */
  let place: HTMLElement | null = null;
  let before: Element | null = null;
  onMount(() => {
    place = root?.parentElement ?? null;
    before = root?.previousElementSibling ?? null;
    asked?.focus();
  });

  async function cancel(): Promise<void> {
    const where = place;
    const after = before;
    oncancel();
    await tick();
    if (!where?.isConnected) return;
    const pressable = 'button:not([disabled]), a[href]';
    const next = after?.isConnected ? after.nextElementSibling : where.firstElementChild;
    const back =
      (trigger ? where.querySelector<HTMLElement>(`[data-action="${trigger}"]`) : null) ??
      (next?.matches(pressable) ? (next as HTMLElement) : null) ??
      next?.querySelector<HTMLElement>(pressable);
    back?.focus();
  }
</script>

<div class="adm-confirm" data-confirm bind:this={root}>
  <p tabindex="-1" bind:this={asked}>{question}</p>
  {#each lines as line (line)}
    <p>{line}</p>
  {/each}
  <div class="adm-actions">
    <button type="button" class="d-btn" onclick={() => void cancel()}>
      {t(lang, 'common.cancel')}
    </button>
    <button
      type="button"
      class="d-btn d-btn-danger"
      disabled={busy}
      onclick={onconfirm}
      data-action="confirm"
    >
      {confirm}
    </button>
  </div>
</div>
