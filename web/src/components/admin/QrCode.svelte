<script lang="ts">
  // The QR code of a text, drawn as one SVG path by the page itself
  // (lib/admin/qr.ts): no image file, no data: address, no inline style, so
  // the strict CSP holds. Dark ink on the field's white, with the quiet zone
  // of four modules that scanners need.
  import { encodeQr, qrPath } from '../../lib/admin/qr';

  interface Props {
    text: string;
    /** What it is, for screen readers. */
    label: string;
  }

  let { text, label }: Props = $props();

  const MARGIN = 4;
  const code = $derived.by(() => {
    try {
      return encodeQr(text);
    } catch {
      return null;
    }
  });
  const side = $derived(code === null ? 0 : code.size + 2 * MARGIN);
</script>

{#if code}
  <svg
    class="qr"
    viewBox="0 0 {side} {side}"
    role="img"
    aria-label={label}
    data-qr-side={side}
    data-qr-version={code.version}
  >
    <rect class="paper" x="0" y="0" width={side} height={side} />
    <path class="ink" d={qrPath(code, MARGIN)} />
  </svg>
{/if}

<style>
  .qr {
    display: block;
    width: min(100%, 18rem);
    height: auto;
    shape-rendering: crispEdges;
    border: var(--border-width-rule) solid var(--color-border);
  }

  .paper {
    fill: var(--color-field);
  }

  .ink {
    fill: var(--color-text);
  }

  @media print {
    .qr {
      width: 7cm;
      border: 0;
    }
  }
</style>
