<script lang="ts" module>
  import { wordWidths } from '../lib/hyphenate';

  // One canvas and one table of widths for every name on the page.
  let canvas: CanvasRenderingContext2D | null | undefined;
  const widthOf = wordWidths(
    (font, word) => {
      canvas ??= document.createElement('canvas').getContext('2d');
      if (!canvas) return 0;
      canvas.font = font;
      return canvas.measureText(word).width;
    },
    () => document.fonts.status === 'loaded',
  );
</script>

<script lang="ts">
  // A name that may break at Hungarian syllables, but only where it has to:
  // soft hyphens go into the words that are wider than the line the name
  // stands in (measured here, in the name's own font), so that a name whose
  // words fit wraps between whole words. Screen readers and voice control
  // get the name without soft hyphens: "Erzsébet", not "Er-zsé-bet" (WCAG
  // 2.5.3, the name that is spoken has to be the name that is shown).
  import { hyphenateToFit } from '../lib/hyphenate';

  interface Props {
    text: string;
  }

  let { text }: Props = $props();

  let shown: HTMLSpanElement | undefined = $state();
  /** The width of the line the name wraps in; 0 until measured. */
  let lineWidth = $state(0);
  let font = $state('');

  function wordWidth(word: string): number {
    return widthOf(font, word);
  }

  $effect(() => {
    const element = shown;
    const line = element?.parentElement;
    if (!element || !line) return;
    const measure = (): void => {
      const style = getComputedStyle(line);
      const padding = Number.parseFloat(style.paddingLeft) + Number.parseFloat(style.paddingRight);
      // The width the text may take: the line's box less its padding.
      lineWidth = Math.max(0, line.clientWidth - padding);
      const own = getComputedStyle(element);
      font = `${own.fontStyle} ${own.fontWeight} ${own.fontSize} ${own.fontFamily}`;
    };
    // Measured when the browser has laid the page out anyway (the observer
    // is told the size of every new box before it is painted), not at once:
    // a side panel full of names would otherwise make the browser lay the
    // page out once for every name, on every press of a card.
    const observer = new ResizeObserver(measure);
    observer.observe(line);
    // A web font that arrives later is wider or narrower than its stand-in.
    // (Listened for, not asked: reading `document.fonts.ready` makes the
    // browser bring its styles up to date there and then, for every name.)
    document.fonts.addEventListener('loadingdone', measure);
    return () => {
      observer.disconnect();
      document.fonts.removeEventListener('loadingdone', measure);
    };
  });

  const broken = $derived(font === '' ? text : hyphenateToFit(text, lineWidth, wordWidth));
</script>

<span aria-hidden="true" bind:this={shown}>{broken}</span><span class="spoken">{text}</span>

<style>
  .spoken {
    /* Pinned to the corner of what it is positioned in: left where it
       stands, a copy deep inside a scrolled panel would make the page
       itself scroll. */
    position: absolute;
    top: 0;
    left: 0;
    width: 1px;
    height: 1px;
    margin: -1px;
    padding: 0;
    overflow: hidden;
    clip-path: inset(50%);
    border: 0;
    white-space: nowrap;
  }
</style>
