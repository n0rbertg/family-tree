<script lang="ts">
  // The tree: an hourglass around one person, drawn by our own components.
  // The layout engine (engine.ts) only says where the boxes and lines go;
  // d3-zoom does panning, pinching and the wheel. Everything a finger can do
  // by dragging also has a button: + / - / Fit / Centre, more or fewer
  // generations, and the "N more" edges on all four sides.
  //
  // Only the cards and lines near the window are in the page: the layout of
  // a wide family has hundreds of boxes, and what a re-centre costs must
  // depend on what is seen, not on how big the family is.
  import { select } from 'd3-selection';
  import 'd3-transition';
  import { zoom, zoomIdentity, zoomTransform, type D3ZoomEvent, type ZoomTransform } from 'd3-zoom';
  import { untrack } from 'svelte';
  import { format, t, type Lang } from '../i18n';
  import { createCardFits } from './card-fits';
  import {
    DEFAULT_CARD_TOKENS,
    badgeMetrics,
    cardMetrics,
    cardTokens,
    createCanvasMeasurer,
    fixedMeasurer,
    type CardTokens,
    type MeasureText,
  } from './card-metrics';
  import { rectOf, type GhostBox, type Rect, type TreeEngine, type TreeLayout } from './engine';
  import { loadWhole, loadedWhole, prefetchWhole, type WholeModule } from './everyone.svelte';
  import type { AddParentRequest, LayoutReport } from './events';
  import GhostCard from './GhostCard.svelte';
  import type { Arrival, Shown } from './whole/view';
  import type { WholeLayout } from './whole/types';
  import type { TreeIndex } from './model';
  import PersonCard from './PersonCard.svelte';
  import {
    MAX_SCALE,
    constrain,
    contains,
    drawnRect,
    ensureVisible,
    fitTransform,
    hiddenCards,
    homeTransform,
    intersects,
    minScale,
    revealTransform,
    shownRect,
    type Side,
    type Transform,
    type Viewport,
  } from './viewport';

  interface Props {
    index: TreeIndex;
    focusId: string;
    lang: Lang;
    /** 1 for the normal text size, 1.25 for A+. */
    textScale: number;
    engine: TreeEngine;
    /** Generations above and below the focus person; default by width. */
    generations?: number | undefined;
    photoHref: (photoId: string) => string;
    personHref: (personId: string) => string;
    onfocus: (personId: string) => void;
    /**
     * A dashed "+ add" card was pressed. Without it (a viewer, or before
     * editing exists) the tree shows no such cards.
     */
    onadd?: ((request: AddParentRequest) => void) | undefined;
    ongenerations?: ((generations: number) => void) | undefined;
    /** Told about every new layout once it is on the page. */
    onlayout?: ((report: LayoutReport) => void) | undefined;
    /** Told when the view starts to move (a glide, a drag) and when it rests. */
    onmotion?: ((moving: boolean) => void) | undefined;
    /**
     * "Mindenki a fán": everybody on one map (lib/tree/whole). The
     * switch is shown only where somebody listens to it (`oneveryone`).
     */
    everyone?: boolean | undefined;
    oneveryone?: ((on: boolean) => void) | undefined;
  }

  let {
    index,
    focusId,
    lang,
    textScale,
    engine,
    generations,
    photoHref,
    personHref,
    onfocus,
    onadd,
    ongenerations,
    onlayout,
    onmotion,
    everyone,
    oneveryone,
  }: Props = $props();

  const WIDE = 900;
  // Every 'tree.more.*Label' says what an edge button reveals, starting with its visible words.
  const EDGE_LABELS = {
    left: 'tree.more.leftLabel',
    right: 'tree.more.rightLabel',
    up: 'tree.more.upLabel',
    down: 'tree.more.downLabel',
  } as const;
  // English says "1 more generation", not "1 more generations".
  const EDGE_LABELS_ONE = {
    left: 'tree.more.leftLabel.one',
    right: 'tree.more.rightLabel.one',
    up: 'tree.more.upLabel.one',
    down: 'tree.more.downLabel.one',
  } as const;
  const MAX_GENERATIONS = 6;
  const GLIDE_MS = 500;
  /**
   * How far beyond the window cards are drawn, in px on the screen: enough
   * for the marks that stick out of cards and for a small move of a finger
   * without drawing anything new.
   */
  const DRAW_MARGIN = 48;
  const clipId = $props.id();

  let stage: HTMLDivElement | undefined = $state();
  let svg: SVGSVGElement | undefined = $state();
  let world: SVGGElement | undefined = $state();
  let width = $state(0);
  let height = $state(0);
  // The font of the cards and the design's numbers for them, read from the
  // page (src/styles/tokens.css). Empty until the font can be measured.
  let fontFamily = $state('');
  let tokens: CardTokens = $state.raw(DEFAULT_CARD_TOKENS);
  // Where the view rests. While it glides, only the <g> itself is moved
  // (see `zoomer`); this follows when the glide has ended.
  let transform: Transform = $state.raw({ x: 0, y: 0, k: 1 });
  let moving = false;

  const wide = $derived(width >= WIDE);
  const shownGenerations = $derived(generations ?? (wide ? 2 : 1));
  const metrics = $derived(cardMetrics({ textScale, viewportWidth: width, tokens }));
  const measure: MeasureText = $derived(
    fontFamily === '' ? fixedMeasurer : createCanvasMeasurer(fontFamily),
  );

  // What is on every card, and so how big it is. A new cache for new data,
  // another language, text size or font.
  const fits = $derived.by(() => {
    void index.rev;
    return createCardFits(lang, metrics, measure);
  });

  // How long the engine took for the layout below; only looked at when
  // somebody asked to be told (`onlayout`).
  let engineMs = 0;
  // Whether the tree has a size at all. The layout depends on the width (the
  // cards' size does) but not on the height: a window a pixel lower (the
  // phone's peek bar of another person) must not lay the tree out anew, which
  // would end a glide that is under way with a jump.
  const sized = $derived(width > 0 && height > 0);

  // --- "Mindenki a fán" ------------------------------------------------------
  // Its code is a chunk of its own (everyone.svelte.ts). The whole map is laid
  // out once per tree revision, language, text size and card width; a press
  // on a card only moves the view (withFocus marks the centred card).

  const switchable = $derived(oneveryone !== undefined);
  const wantWhole = $derived(switchable && everyone === true);
  // A tree shown anew while the switch is on (back from search or the person
  // page) has the chunk already: the whole map is its first layout, shown at
  // the centred card's "Középre" place like any other arrival.
  const arrived = loadedWhole();
  let wholeModule: WholeModule | null = $state.raw(arrived);
  // The chunk is in and the loading line has been painted: lay out.
  let wholeReady = $state(arrived !== null);
  // The switch was on when the tree was shown (a new page, or the chunk not
  // in yet): the whole map that follows the usual view of the first moments
  // is an arrival, not the switch being turned on (P1), and goes to the
  // centred card's "Középre" place. Cleared once the whole map is shown.
  let wholeFromStart = untrack(() => wantWhole);
  // The loading line shows and the switch waits.
  let wholeBusy = $state(false);
  let wholeFailed = $state(false);
  // What the live region says last ("Most mindenki a fán van…").
  let announcement = $state('');

  $effect(() => {
    if (!wantWhole) {
      wholeFromStart = false;
      wholeReady = false;
      wholeBusy = false;
      return;
    }
    // Shown anew with the chunk in (see `arrived`): nothing to wait for.
    if (untrack(() => wholeReady && wholeModule !== null)) return;
    let cancelled = false;
    wholeFailed = false;
    // A large family, or a chunk that is slow to arrive: the line says what
    // is going on, and the switch waits until it is done.
    if (untrack(() => index.persons.size) > 300) wholeBusy = true;
    const slow = window.setTimeout(() => (wholeBusy = true), 150);
    loadWhole().then(
      (loaded) => {
        window.clearTimeout(slow);
        if (cancelled) return;
        wholeModule = loaded;
        const start = (): void => {
          if (cancelled) return;
          if (bar) loaded.freezeBar(bar);
          wholeReady = true;
        };
        // Two frames, so that the line is on the screen before the work.
        if (untrack(() => wholeBusy)) requestAnimationFrame(() => requestAnimationFrame(start));
        else start();
      },
      () => {
        window.clearTimeout(slow);
        if (!cancelled) wholeFailure();
      },
    );
    return () => {
      cancelled = true;
      window.clearTimeout(slow);
    };
  });

  // A press on a card (or the panel, or Keresés) goes on: so does the message.
  $effect(() => {
    void focusId;
    untrack(() => (wholeFailed = false));
  });

  function wholeFailure(): void {
    wholeFailed = true;
    wholeBusy = false;
    oneveryone?.(false);
  }

  // The whole map, made anew only when what it depends on changes (whole/view.ts).
  let wholeMap: ReturnType<WholeModule['wholeMaps']> | undefined;
  const wholeBase = $derived.by(() => {
    const loaded = wholeModule;
    if (!wantWhole || !wholeReady || !loaded || !sized || fontFamily === '') return null;
    wholeMap ??= loaded.wholeMaps();
    try {
      return wholeMap(index, lang, textScale, measure, metrics, fits);
    } catch {
      return null;
    }
  });
  $effect(() => {
    // The layout failed: back to the usual view, with a message.
    if (wantWhole && wholeReady && wholeModule && sized && fontFamily !== '' && !wholeBase) {
      untrack(wholeFailure);
    }
  });
  const whole: WholeLayout | null = $derived.by(() =>
    wholeBase && wholeModule ? wholeModule.withFocus(wholeBase.layout, focusId) : null,
  );

  function isWhole(candidate: TreeLayout): candidate is WholeLayout {
    return 'rowIndex' in candidate;
  }

  // How far the view may be moved (`constrain`); on the whole map also
  // wherever the centred card shows (whole/keep.ts), so that the switch
  // never moves that card (P1).
  function limit(wanted: Transform, of: TreeLayout, area: Viewport): Transform {
    return isWhole(of) && wholeModule
      ? wholeModule.keepInView(
          wanted,
          of,
          untrack(() => focusId),
          area,
        )
      : constrain(wanted, of.bounds, area);
  }

  const layout: TreeLayout | null = $derived.by(() => {
    if (!sized || fontFamily === '') return null;
    if (whole) return whole;
    const timed = untrack(() => onlayout) !== undefined;
    const started = timed ? performance.now() : 0;
    const result = engine.layout(index, focusId, {
      generationsUp: shownGenerations,
      generationsDown: shownGenerations,
      cardSize: (subject) => fits.size(subject),
      textScale,
      ghostParents: onadd !== undefined,
      partnerAncestors: false,
      siblings: true,
    });
    if (timed) engineMs = performance.now() - started;
    return result;
  });

  // The buttons have a bar of their own below the tree, so nothing ever
  // lies on top of a card. Room is kept at the top only for the marks of
  // people who are in the tree twice, which stick out above their cards.
  const viewport: Viewport = $derived({
    width,
    height,
    inset: {
      // Nobody is on the whole map twice.
      top:
        !whole && layout?.boxes.some((box) => box.kind === 'person' && box.copies > 1)
          ? badgeMetrics(metrics).overhang
          : 0,
      right: 0,
      bottom: 0,
      left: 0,
    },
  });

  const hidden = $derived(
    whole && wholeModule
      ? wholeModule.hidden(whole, transform, viewport)
      : layout
        ? hiddenCards(layout, transform, viewport)
        : { left: 0, right: 0, up: 0, down: 0 },
  );

  function linkPath(points: readonly { x: number; y: number }[]): string {
    return points.map((p, i) => `${i === 0 ? 'M' : 'L'}${p.x} ${p.y}`).join(' ');
  }

  /** Where the view is at this moment, also in the middle of a glide. */
  function now(): Transform {
    if (!svg) return transform;
    const { x, y, k } = zoomTransform(svg);
    return { x, y, k };
  }

  // --- where a new layout is shown, and what of it is drawn -------------------

  // The layout and focus person that were shown last (not reactive: it is
  // only read when the next layout arrives). `anchored` and `home`: see
  // whole/view.ts.
  let shown: Shown | undefined;

  // Whenever the layout changes, the view goes to the "Centre" view of the
  // new one. If the new focus person was on the screen already, that card
  // first stays where it is (`start`) and then glides to its place
  // (`target`); otherwise the view jumps. This is worked out before the new
  // layout is drawn, so that it is drawn for the right part of the tree.
  // Where the whole map has a part in it ("Mindenki a fán" turned on or off,
  // a whole map shown or re-laid out), whole/view.ts decides.
  const arrival: Arrival | null = $derived.by(() => {
    const next = layout;
    const area = viewport;
    if (!next) return null;
    return untrack(() => {
      const target = homeTransform(next, area);
      const before = shown;
      const special = wholeModule?.arrive({
        next,
        before,
        focusId,
        view: now(),
        area,
        target,
        moving,
        fromStart: wholeFromStart,
        limit,
      });
      if (special) return special;
      // The same layout in a window of another size: on to its new place,
      // still gliding if the view was gliding there.
      if (before && before.layout === next && before.focusId === focusId) {
        return { layout: next, start: now(), target, glide: moving };
      }
      const old =
        before && before.focusId !== focusId
          ? before.layout.boxes.find((box) => box.kind === 'person' && box.personId === focusId)
          : undefined;
      const jump = { layout: next, start: target, target, glide: false };
      if (!old) return jump;
      // Only from where it could be seen: a glide from far outside the
      // window would cross (and draw) a part of the tree nobody is looking at.
      const { x, y, k } = now();
      if (!intersects(old, shownRect({ x, y, k }, area))) return jump;
      // The new layout has the centre of that card at (0, 0).
      const start = { k, x: x + (old.x + old.width / 2) * k, y: y + (old.y + old.height / 2) * k };
      return { layout: next, start, target, glide: true };
    });
  });

  // The part of the layout that is drawn: what the window shows, what it
  // will show at the end of the glide that is under way, and a margin. Set
  // by hand when the view moves (`cover`); a new layout starts with what
  // its arrival needs.
  let covered: { layout: TreeLayout; rect: Rect } | null = $state.raw(null);
  const drawn: Rect | null = $derived.by(() => {
    if (!arrival) return null;
    if (covered?.layout === arrival.layout) return covered.rect;
    return drawnRect(arrival.start, arrival.target, viewport, DRAW_MARGIN);
  });

  function cover(from: Transform, to: Transform): void {
    if (!layout) return;
    const rect = drawnRect(from, to, viewport, DRAW_MARGIN);
    if (drawn && contains(drawn, rect) && contains(rect, drawn)) return;
    covered = { layout, rect };
  }

  // The whole map is too big to look at every box: its row index finds what
  // is near the window.
  const found = $derived(whole && drawn && wholeModule ? wholeModule.cull(whole, drawn) : null);
  const linkRects = $derived(
    layout && !whole
      ? layout.links.map((link) =>
          rectOf(link.points.map((point) => ({ ...point, width: 0, height: 0 }))),
        )
      : [],
  );
  const drawnBoxes = $derived(
    found
      ? found.boxes
      : layout && drawn
        ? layout.boxes.filter((box) => intersects(box, drawn))
        : [],
  );
  const drawnLinks = $derived(
    found
      ? found.links
      : layout && drawn
        ? layout.links.filter((_, i) => {
            const rect = linkRects[i];
            return rect !== undefined && intersects(rect, drawn);
          })
        : [],
  );

  // --- pan and zoom ---------------------------------------------------------

  type View = [number, number, number];

  // A glide goes straight to its place. (The default of d3-zoom flies: it
  // zooms out and in again on the way, which is restless to look at.)
  function straight(from: View, to: View): (t: number) => View {
    return (t) => [
      from[0] + (to[0] - from[0]) * t,
      from[1] + (to[1] - from[1]) * t,
      from[2] * Math.pow(to[2] / from[2], t),
    ];
  }

  function setMoving(next: boolean): void {
    if (moving === next) return;
    moving = next;
    onmotion?.(next);
  }

  // While one call of `show` leads straight into the next, the first must
  // not narrow what is drawn.
  let chained = false;

  const zoomer = zoom<SVGSVGElement, unknown>()
    .interpolate(straight)
    // The size is known here. d3-zoom would otherwise ask the <svg> for it,
    // which makes the browser lay the page out in the middle of a click.
    .extent(() => [
      [0, 0],
      [untrack(() => width), untrack(() => height)],
    ])
    .on('start', (event: D3ZoomEvent<SVGSVGElement, unknown>) => {
      setMoving(true);
      // Moved (by anybody): no longer at its "Középre" place, and the
      // usual view after the switch is the usual view again.
      if (shown) shown.home = shown.anchored = false;
      // Somebody moves the map: the message about the whole map has been read.
      if (event.sourceEvent) wholeFailed = false;
    })
    .on('zoom', (event: D3ZoomEvent<SVGSVGElement, unknown>) => {
      const { x, y, k } = event.transform;
      // Every frame of a glide moves one attribute and nothing else. The
      // rest of the view (the "N more" edges) follows a finger at once, a
      // glide of our own when it has ended.
      world?.setAttribute('transform', `translate(${x} ${y}) scale(${k})`);
      if (event.sourceEvent) transform = { x, y, k };
      // More is drawn only when the window leaves what is drawn already: a
      // finger does that after a while, a glide knows its way in advance.
      const view = { x, y, k };
      const area = untrack(() => drawn);
      if (
        area &&
        !contains(
          area,
          shownRect(
            view,
            untrack(() => viewport),
          ),
        )
      ) {
        untrack(() => cover(view, view));
      }
    })
    .on('end', (event: D3ZoomEvent<SVGSVGElement, unknown>) => {
      const { x, y, k } = event.transform;
      if (chained) return;
      transform = { x, y, k };
      // What a glide passed on its way stays drawn until the window leaves
      // it: taking cards away costs time too, and nobody sees the gain.
      setMoving(false);
    })
    .constrain((wanted: ZoomTransform): ZoomTransform => {
      const current = untrack(() => layout);
      if (!current) return wanted;
      const limited = limit(
        { x: wanted.x, y: wanted.y, k: wanted.k },
        current,
        untrack(() => viewport),
      );
      return zoomIdentity.translate(limited.x, limited.y).scale(limited.k);
    });

  function reducedMotion(): boolean {
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  }

  function show(target: Transform, glide: boolean): void {
    if (!svg) return;
    const selection = select(svg);
    const next = zoomIdentity.translate(target.x, target.y).scale(target.k);
    if (glide && !reducedMotion()) {
      // What the glide will pass is drawn before it starts.
      cover(now(), target);
      selection.transition().duration(GLIDE_MS).call(zoomer.transform, next);
      setMoving(true);
    } else {
      selection.interrupt().call(zoomer.transform, next);
    }
  }

  // Letters of both halves of a self-hosted font (latin and latin-ext), so
  // that both files are there before a name is measured.
  const FONT_SAMPLE = 'Őszi űrhajó †';

  $effect(() => {
    if (!stage) return;
    // The tokens may give other numbers for A+ (the attribute on <html> has
    // to be set before the text scale changes here).
    void textScale;
    const style = getComputedStyle(stage);
    const family = style.fontFamily;
    const next = cardTokens((property) => style.getPropertyValue(property));
    const apply = (): void => {
      const current = untrack(() => tokens);
      if ((Object.keys(next) as (keyof CardTokens)[]).some((key) => next[key] !== current[key])) {
        tokens = next;
      }
      fontFamily = family;
    };
    // Text is measured with a canvas, and a web font that has not arrived
    // yet would be measured as its fallback: wait for it. System fonts (and
    // fonts that are loaded already) pass the check at once; a font that
    // fails to load ends the wait as well, and the fallback is measured.
    const specs = [next.nameWeight, next.textWeight].map(
      (weight) => `${weight} ${next.fontPx}px ${family}`,
    );
    if (specs.every((spec) => document.fonts.check(spec, FONT_SAMPLE))) {
      apply();
      return;
    }
    let cancelled = false;
    void Promise.allSettled(specs.map((spec) => document.fonts.load(spec, FONT_SAMPLE))).then(
      () => {
        if (!cancelled) apply();
      },
    );
    return () => {
      cancelled = true;
    };
  });

  $effect(() => {
    if (!svg) return;
    const selection = select(svg);
    // Double-click is no action anywhere in the app (older users click twice by habit).
    selection.call(zoomer).on('dblclick.zoom', null);
    return () => {
      selection.interrupt().on('.zoom', null);
    };
  });

  $effect(() => {
    zoomer.scaleExtent([minScale(textScale), MAX_SCALE]);
  });

  $effect(() => {
    const next = arrival;
    if (!next || !svg) return;
    untrack(() => {
      const report = shown?.layout !== next.layout;
      const wasWhole = shown ? isWhole(shown.layout) : false;
      shown = { layout: next.layout, focusId, anchored: false, home: false };
      if (wholeModule && isWhole(next.layout) !== wasWhole) {
        if (!wasWhole) wholeFromStart = wholeBusy = false;
        announcement = wholeModule.announce(lang, next.layout);
      }
      if (next.glide) {
        chained = true;
        show(next.start, false);
        chained = false;
      }
      show(next.target, next.glide);
      // After the move above, which (like every move) clears them.
      shown.home = next.home === true;
      shown.anchored = next.anchored === true;
      if (report) {
        onlayout?.({ layout: next.layout, engineMs, drawn: drawnBoxes.length });
        warm();
      }
    });
  });

  // The first re-centre after the page has loaded would be the slowest:
  // the engine's code has not run yet for any but the first person. Once
  // the browser is idle, one layout around a relative is made and thrown
  // away, so that the first press costs what every later one does.
  let warmed = false;
  function warm(): void {
    if (warmed || typeof window === 'undefined') return;
    warmed = true;
    const run = (): void => {
      // The whole map has no re-centre to make fast.
      if (wantWhole) return;
      const person = index.persons.get(focusId);
      const familyId = person?.famc[0] ?? person?.fams[0];
      const family = familyId === undefined ? undefined : index.families.get(familyId);
      const other = [...(family?.partners ?? []), ...(family?.children ?? [])].find(
        (id) => id !== null && id !== focusId,
      );
      if (!other) return;
      engine.layout(index, other, {
        generationsUp: shownGenerations,
        generationsDown: shownGenerations,
        cardSize: (subject) => fits.size(subject),
        textScale,
        ghostParents: onadd !== undefined,
        partnerAncestors: false,
        siblings: true,
      });
    };
    if ('requestIdleCallback' in window) window.requestIdleCallback(run, { timeout: 2000 });
    else setTimeout(run, 300);
  }

  function zoomBy(factor: number): void {
    if (!svg) return;
    const selection = select(svg);
    if (reducedMotion()) {
      selection.call(zoomer.scaleBy, factor);
    } else {
      selection.transition().duration(200).call(zoomer.scaleBy, factor);
      setMoving(true);
    }
  }

  function reveal(side: Side): void {
    if (layout) show(revealTransform(layout, now(), viewport, side), true);
  }

  function fit(): void {
    if (layout) show(fitTransform(layout, viewport, textScale), true);
  }

  function centre(): void {
    if (layout) show(homeTransform(layout, viewport), true);
  }

  function stepGenerations(step: -1 | 1): void {
    const next = Math.min(MAX_GENERATIONS, Math.max(1, shownGenerations + step));
    if (next !== shownGenerations) ongenerations?.(next);
  }

  // A card reached with the keyboard (Tab) is brought into the window: the
  // tree glides just far enough that the whole card shows (WCAG 2.4.11).
  // Only cards near the window are in the page, so Tab never jumps far; the
  // rest is reached through the edge buttons. A click is left alone: it
  // re-centres the tree anyway.
  function onCardFocus(event: FocusEvent): void {
    const target = event.target;
    if (!(target instanceof Element) || !layout || !stage) return;
    if (!target.matches(':focus-visible')) return;
    // The card of the person who is gliding to the centre (the page puts
    // the focus on it after a re-centre from the keyboard): the glide shows
    // it whole when it ends, and a pan now would stop it half-way.
    if (moving && target.closest('[aria-current="true"]')) return;
    const key = target.closest('[data-key]')?.getAttribute('data-key');
    const box = key ? layout.boxes.find((candidate) => candidate.key === key) : undefined;
    if (!box) return;
    // The stage clips; the browser may have scrolled it to show the card.
    // The view pans instead.
    stage.scrollTop = 0;
    stage.scrollLeft = 0;
    // The mark of somebody who is in the tree twice sticks out above the card.
    const overhang = box.kind === 'person' && box.copies > 1 ? badgeMetrics(metrics).overhang : 0;
    const rect = { x: box.x, y: box.y - overhang, width: box.width, height: box.height + overhang };
    const from = now();
    const to = ensureVisible(from, rect, viewport);
    if (Math.abs(to.x - from.x) > 0.5 || Math.abs(to.y - from.y) > 0.5) show(to, true);
  }

  function add(box: GhostBox): void {
    onadd?.({ ghost: box.ghost, childId: box.childId, familyId: box.familyId });
  }

  // On a phone, zoom and the generations are behind one "Nézet" button, so
  // that the buttons take one row and the tree most of the screen.
  let viewOpen = $state(false);
  const viewPanelId = `${clipId}-view`;

  function toggleView(): void {
    viewOpen = !viewOpen;
    // As in the usual view, the bar's new height moves the card to its new
    // "Középre" place, also after the switch was turned off.
    if (shown) shown.anchored = false;
    // The switch is in there: its code may be wanted soon.
    if (viewOpen && switchable) prefetchWhole();
  }

  // The bar, whose look the whole map keeps (whole/view.ts, `freezeBar`).
  let bar: HTMLDivElement | undefined = $state();

  function busyClick(event: MouseEvent): void {
    // While the work runs the switch waits; it stays focusable (a disabled
    // control would drop the keyboard focus to the page).
    if (wholeBusy) event.preventDefault();
  }

  function switchEveryone(event: Event & { currentTarget: HTMLInputElement }): void {
    oneveryone?.(event.currentTarget.checked);
  }

  function retryWhole(): void {
    // The chunk of a version that is no longer on the server cannot come
    // back: the page is loaded anew (with the switch on, from sessionStorage).
    oneveryone?.(true);
    location.reload();
  }

  /** "még 3" split into its word and its number, for the phone's two-line edges. */
  const edgeWord = $derived(
    t(lang, 'tree.more.count')
      .split('{n}')
      .map((part) => part.trim())
      .filter((part) => part !== '')
      .join(' '),
  );
</script>

<div
  class="tree"
  data-engine={layout?.engine}
  data-focus={focusId}
  data-generations={shownGenerations}
  data-scale={transform.k}
  data-whole={wholeBase?.run}
>
  <div class="stage" bind:this={stage} bind:clientWidth={width} bind:clientHeight={height}>
    <svg
      bind:this={svg}
      class="canvas"
      role="group"
      aria-label={whole && wholeModule ? wholeModule.summary(lang, whole) : t(lang, 'site.name')}
      onfocusin={onCardFocus}
    >
      <defs>
        <clipPath id={clipId} clipPathUnits="objectBoundingBox">
          <rect width="1" height="1" rx={metrics.avatarRadius} />
        </clipPath>
      </defs>
      <!-- The transform of this group is set by `zoomer`, not here. -->
      <g class="world" bind:this={world}>
        {#if layout}
          {#if whole && wholeModule}
            <!-- Headings over the separate branches of the family. -->
            <wholeModule.Labels labels={whole.labels} {lang} />
          {/if}
          <g class="links" aria-hidden="true">
            <!-- By place, not by key: a line is one attribute, and a path
                 that is there already is cheaper to change than to replace.
                 On the whole map a line keeps its key: it never moves. -->
            {#each drawnLinks as link, i (whole ? link.key : i)}
              <path
                class="link {link.kind}"
                class:tentative={link.tentative}
                d={linkPath(link.points)}
                data-key={link.key}
              />
            {/each}
          </g>
          <g class="cards">
            {#each drawnBoxes as box (box.key)}
              {#if box.kind === 'person'}
                {@const person = index.persons.get(box.personId)}
                {#if person}
                  <PersonCard
                    {box}
                    {person}
                    fit={fits.person(person)}
                    {metrics}
                    {measure}
                    {lang}
                    href={personHref(person.id)}
                    photoHref={person.photo === null ? null : photoHref(person.photo)}
                    {clipId}
                    onselect={onfocus}
                  />
                {/if}
              {:else if box.kind === 'ghost'}
                <GhostCard {box} fit={fits.ghost(box.ghost)} {metrics} onadd={add} />
              {:else if box.kind === 'reference'}
                {#if wholeModule && wholeBase}
                  <wholeModule.Reference
                    {box}
                    {index}
                    sizes={wholeBase.sizes}
                    {metrics}
                    {measure}
                    {lang}
                    {personHref}
                    onselect={onfocus}
                  />
                {/if}
              {:else}
                <g class="unknown" transform="translate({box.x} {box.y})" data-key={box.key}>
                  <title>{t(lang, 'tree.unknownName')}</title>
                  <rect width={box.width} height={box.height} rx={metrics.cornerRadius} />
                  <text
                    x={box.width / 2}
                    y={box.height / 2}
                    font-size={metrics.fontPx}
                    text-anchor="middle"
                    dominant-baseline="central"
                  >
                    ?
                  </text>
                </g>
              {/if}
            {/each}
          </g>
        {/if}
      </g>
    </svg>
  </div>

  <!-- Arrows are drawn, not typed: none of the site's fonts has ← → ↑ ↓,
       and a system font would draw them in another weight and size. -->
  {#snippet arrow(side: Side)}
    <svg class="arrow" data-side={side} viewBox="0 0 24 24" aria-hidden="true">
      <path d="M19 12H5M11 6l-6 6 6 6" />
    </svg>
  {/snippet}

  {#snippet edge(side: Side, count: number)}
    <button
      type="button"
      class="more more-{side}"
      class:idle={count === 0}
      disabled={count === 0}
      aria-label={whole && wholeModule
        ? wholeModule.edgeLabel(lang, side, count)
        : format(lang, (count === 1 ? EDGE_LABELS_ONE : EDGE_LABELS)[side], { n: count })}
      onclick={() => reveal(side)}
    >
      <!-- Wide: "← még 3" on one line. Phone: "még" over "← 3". On the
           whole map a word instead (whole/EdgeWord.svelte). -->
      {#if whole && wholeModule}
        <wholeModule.EdgeWord {side} {wide} {lang} {arrow} />
      {:else if wide}
        <span class="one-line">
          {#if side !== 'right'}{@render arrow(side)}{/if}
          <span class="word">{format(lang, 'tree.more.count', { n: count })}</span>
          {#if side === 'right'}{@render arrow(side)}{/if}
        </span>
      {:else}
        <span class="two-lines">
          <span class="word">{edgeWord}</span>
          <span class="count">
            {#if side !== 'right'}{@render arrow(
                side,
              )}{/if}{count}{#if side === 'right'}{@render arrow(side)}{/if}
          </span>
        </span>
      {/if}
    </button>
  {/snippet}

  {#snippet everyoneSwitch()}
    <!-- A native checkbox: Space ticks it, and screen readers say whether
         it is ticked. The whole label is the target. -->
    <label class="everyone" onpointerenter={prefetchWhole}>
      <input
        type="checkbox"
        checked={wantWhole}
        aria-disabled={wholeBusy || undefined}
        onfocus={prefetchWhole}
        onclick={busyClick}
        onchange={switchEveryone}
      />
      <span class="everyone-text">{t(lang, 'tree.everyone')}</span>
    </label>
  {/snippet}

  {#if switchable}
    <!-- Over the top of the tree, so that the tree keeps its size (and the
         centred card its place) while a message comes and goes. -->
    <div class="whole-note" aria-live="polite">
      {#if wholeFailed}
        <p class="message failed">
          <span>{t(lang, 'tree.everyone.failed')}</span>
          <button type="button" class="retry" onclick={retryWhole}>
            {t(lang, 'common.retry')}
          </button>
          <button type="button" class="dismiss" onclick={() => (wholeFailed = false)}>
            {t(lang, 'tree.everyone.close')}
          </button>
        </p>
      {:else if wholeBusy}
        <p class="message">{t(lang, 'tree.everyone.loading')}</p>
      {:else if announcement !== ''}
        <p class="visually-hidden">{announcement}</p>
      {/if}
    </div>
  {/if}

  <div
    class="bar"
    bind:this={bar}
    data-wide={wide}
    data-view={viewOpen}
    data-who={switchable || undefined}
    data-whole={whole ? true : undefined}
  >
    <!-- The edges keep their place when there is nothing further out, so the
         bar, and with it the room for the tree, never changes height. -->
    {@render edge('left', hidden.left)}
    {@render edge('up', hidden.up)}
    {@render edge('down', hidden.down)}
    {#if wide && switchable}
      {@render everyoneSwitch()}
    {/if}
    {#if !wide}
      <button
        type="button"
        class="view"
        aria-expanded={viewOpen}
        aria-controls={viewPanelId}
        onclick={toggleView}
      >
        {#if wantWhole}
          <!-- A word, not a colour alone, says that everybody is shown. -->
          <span class="two-lines">
            <span>{t(lang, 'tree.view')}</span>
            <span class="mark">{t(lang, 'tree.everyone.mark')}</span>
          </span>
        {:else}
          {t(lang, 'tree.view')}
        {/if}
      </button>
    {/if}
    <div
      class="options"
      id={viewPanelId}
      role="group"
      aria-label={t(lang, 'tree.view.label')}
      hidden={!wide && !viewOpen}
    >
      {#if !wide && switchable}
        <div class="cluster who">{@render everyoneSwitch()}</div>
      {/if}
      <!-- The whole map has every generation already. Hidden once it is
           shown, not before: the bar changes in one step, with the edges. -->
      <div class="cluster generations" class:off={whole !== null}>
        <!-- On a phone a button that cannot be pressed now is left out, not
             shown dotted: the row is short. -->
        {#if wide || shownGenerations > 1}
          <button
            type="button"
            class="fewer"
            disabled={shownGenerations <= 1}
            onclick={() => stepGenerations(-1)}
          >
            {t(lang, 'tree.generations.fewer')}
          </button>
        {/if}
        {#if wide || shownGenerations < MAX_GENERATIONS}
          <button
            type="button"
            class="further"
            disabled={shownGenerations >= MAX_GENERATIONS}
            onclick={() => stepGenerations(1)}
          >
            {t(lang, 'tree.generations.more')}
          </button>
        {/if}
      </div>
      <!-- Two groups: the signs, and the two buttons with words. On a
           phone the words go under the signs when the row is too short for
           all four (CSS below); the order stays − + then the words. -->
      <div class="cluster zoom">
        <span class="signs">
          <button
            type="button"
            class="glyph zoom-out"
            aria-label="− {t(lang, 'tree.zoom.out')}"
            onclick={() => zoomBy(1 / 1.25)}
          >
            −
          </button>
          <button
            type="button"
            class="glyph zoom-in"
            aria-label="+ {t(lang, 'tree.zoom.in')}"
            onclick={() => zoomBy(1.25)}
          >
            +
          </button>
        </span>
        <span class="named">
          <!-- Its name is its words: a longer spoken name would have to
               promise that every card fits, which the 16 px name floor does
               not keep on a big map. Showing everybody is "Mindenki a fán". -->
          <button type="button" class="zoom-fit" onclick={fit}>
            {t(lang, 'tree.zoom.fit')}
          </button>
          <button type="button" class="zoom-centre" onclick={centre}>
            {t(lang, 'tree.zoom.centre')}
          </button>
        </span>
      </div>
    </div>
    {@render edge('right', hidden.right)}
  </div>
</div>

<style>
  /* Colours, fonts, widths of lines and shapes of buttons are tokens of
     src/styles/tokens.css. The bar arranges itself by the width of the tree,
     not of the window: beside a side panel the tree is the narrower one. */
  /* The bar never grows out of the tree's box (under the phone's peek bar):
     when the open "Nézet" sheet is taller than the room left, the tree gives
     up its height down to a strip and then the sheet scrolls inside (below),
     so that "Nézet", the one way to close it, and the edges stay in view.
     The strip shows what the zoom buttons do, and a tree of no height is not
     laid out at all (`sized`), so "Mindenki a fán" would never be shown. */
  .tree {
    display: grid;
    grid-template-rows: minmax(0, 1fr) minmax(0, auto);
    width: 100%;
    height: 100%;
    font-family: var(--font-tree);
    container-type: inline-size;
  }

  .tree:has(> .bar[data-view='true']) {
    grid-template-rows: minmax(3rem, 1fr) minmax(0, auto);
  }

  .stage {
    grid-area: 1 / 1;
    min-height: 0;
    overflow: hidden;
    background: var(--tree-bg);
  }

  .canvas {
    display: block;
    width: 100%;
    height: 100%;
    /* d3-zoom handles every gesture itself. */
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    cursor: grab;
  }

  .canvas:active {
    cursor: grabbing;
  }

  .link {
    fill: none;
    stroke: var(--tree-line);
    stroke-width: var(--tree-line-width);
    stroke-linejoin: round;
  }

  .link.tentative,
  .link.remarriage {
    stroke-dasharray: 6 5;
  }

  .link.tentative {
    stroke: var(--tree-line-soft);
  }

  .unknown rect {
    fill: var(--tree-ghost-bg);
    stroke: var(--tree-ghost-border);
    stroke-width: var(--tree-line-width);
    stroke-dasharray: 8 6;
  }

  .unknown text {
    fill: var(--tree-ghost-text);
    font-weight: var(--tree-name-weight);
  }

  .cards :global(.card),
  .cards :global(.ghost),
  .unknown {
    animation: appear 0.3s ease-out;
  }

  @keyframes appear {
    from {
      opacity: 0;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .cards :global(.card),
    .cards :global(.ghost),
    .unknown {
      animation: none;
    }
  }

  /* One row on a wide screen: the edges at the two ends, up and down next
     to the left one. The two generation buttons take what is left and break
     their label into two lines when that is little, so the bar never grows
     or overflows when a count gains a digit. The words follow the text size
     (A / A+) like every other button; the rows stay 56 px high, so that a
     phone at A+ keeps its room for two rows of cards. */
  .bar {
    display: grid;
    grid-row: 2;
    grid-template-columns: auto auto auto minmax(0, 1fr) auto;
    grid-template-areas: 'left up down options right';
    align-items: center;
    gap: max(8px, 0.5rem);
    padding: 8px;
    border-top: var(--border-width-rule) solid var(--color-border);
    background: var(--color-bg);
    font-family: var(--font-body);
  }

  /* With the "Mindenki a fán" switch: it stands between the edges and the
     zoom buttons. */
  .bar[data-who] {
    grid-template-columns: auto auto auto auto minmax(0, 1fr) auto;
    grid-template-areas: 'left up down who options right';
  }

  .everyone {
    display: inline-flex;
    grid-area: who;
    align-items: center;
    gap: 0.5rem;
    min-width: 0;
    min-height: 56px;
    padding: 0 0.7rem;
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: 1.1;
    cursor: pointer;
  }

  .everyone input {
    flex: none;
    width: 28px;
    height: 28px;
    margin: 0;
    accent-color: var(--color-action);
    cursor: inherit;
  }

  .everyone:has(input:focus-visible) {
    outline: var(--focus-ring-width) solid var(--color-focus);
    outline-offset: 2px;
  }

  .everyone:has(input[aria-disabled='true']) {
    border-style: dotted;
    cursor: default;
  }

  /* Two lines at A+ stay within the 56 px of the row (the bar keeps its height). */
  .everyone-text {
    line-height: 1;
  }

  /* Hidden but keeping its room, so the sheet (and the tree) keep their size. */
  .generations.off {
    visibility: hidden;
  }

  /* A phone with the sheet open: the whole map's words take a row of their
     own below the sheet (below), so the sheet gives up the generations' row
     for it, and the bar (with the switch at its top) keeps its height. The
     rows of the sheet are 0.5rem apart, those of the bar 8 px, and the
     generations' row may be higher than the 56 px of the new row (a word of
     its buttons wrapped at A+): the margin makes up both differences. Under
     360 px "Nézet" has a row of its own anyway: the generations go and their
     room stays as empty space at the end of the sheet, so that the zoom
     buttons follow the switch at once in a sheet that has to scroll. */
  @container (min-width: 360px) {
    .bar[data-wide='false'] .generations.off {
      display: none;
    }

    .bar[data-wide='false'][data-whole] .options {
      margin-bottom: calc(max(8px, 0.5rem) - 8px + var(--generations-row, 56px) - 56px);
    }
  }

  @container (max-width: 359px) {
    .bar[data-wide='false'] .generations.off {
      display: none;
    }

    /* Content of the scrolling sheet, not padding: padding would be the
       sheet's least height and push it over "Nézet" in a short window. */
    .bar[data-wide='false'][data-whole] .options::after {
      content: '';
      flex: none;
      height: var(--generations-row, 56px);
    }
  }

  /* A phone with the whole map: the words of the edges need a row of their
     own. The four share it equally while they can; a word longer than its
     quarter ("Jobbra" at A+ in a window under 360 px) widens its own button
     and the others give up the room, so no word stands out of its frame. */
  .bar[data-wide='false'][data-whole] {
    grid-template-columns: repeat(4, minmax(min-content, 1fr));
    grid-template-areas:
      'view view view view'
      'left up down right';
  }

  /* Only the edges' words size those columns: the sheet and "Nézet" span all
     four and take the width they are given. */
  .bar[data-wide='false'][data-whole] :is(.options, .view) {
    contain: inline-size;
  }

  .bar[data-wide='false'][data-whole][data-view='true'] {
    grid-template-areas:
      'options options options options'
      'view view view view'
      'left up down right';
  }

  /* At the bottom of the tree, away from the centred card (which stands in
     the upper part of the window). */
  .whole-note {
    z-index: 1;
    position: relative;
    grid-row: 1;
    grid-column: 1;
    align-self: end;
    justify-self: center;
    max-width: calc(100% - 16px);
    margin-bottom: 8px;
    pointer-events: none;
    font-family: var(--font-body);
  }

  .message {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 0;
    padding: 8px 12px;
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-text);
    pointer-events: auto;
  }

  .mark {
    font-weight: var(--font-weight-body);
  }

  /* One line always (the forms' `.options` of app.css wrap theirs): a
     label that runs short of room breaks into two lines inside its button,
     so the bar never gains a row. */
  .options {
    display: flex;
    flex-wrap: nowrap;
    grid-area: options;
    justify-content: flex-end;
    gap: max(8px, 0.5rem);
    min-width: 0;
  }

  .options[hidden] {
    display: none;
  }

  .more-left {
    grid-area: left;
    justify-self: start;
  }

  .more-right {
    grid-area: right;
    justify-self: end;
  }

  .more-up {
    grid-area: up;
  }

  .more-down {
    grid-area: down;
  }

  .view {
    grid-area: view;
  }

  .one-line {
    display: inline-flex;
    align-items: center;
    gap: 0.3em;
  }

  /* Room for three digits, so that a count does not move the other buttons. */
  .more-left,
  .more-right {
    min-width: 7.5em;
  }

  /* The whole map's words are narrower than "még 3": the edges keep the
     widths they had (whole/view.ts, `freezeBar`), so that the switch beside
     them does not move. */
  .bar[data-wide='true'][data-whole] .more {
    min-width: var(--edge-width, 56px);
  }

  .bar[data-wide='true'][data-whole] :is(.more-left, .more-right) {
    min-width: var(--edge-width, 7.5em);
  }

  .generations {
    justify-content: flex-end;
    min-width: 0;
  }

  /* A label on two lines keeps its button 56 px high at A+ too. */
  .generations button,
  .zoom button {
    flex: 0 1 auto;
    min-width: 56px;
    line-height: 1;
    white-space: normal;
  }

  /* "Képernyőre igazítás" is the label that gives way first: the zoom
     buttons shrink four times as readily as the generation buttons, and of
     them only its words break into two lines. "Középre" is one word and
     never shrinks. */
  .zoom {
    flex: 0 4 auto;
    justify-content: flex-end;
  }

  .signs,
  .named {
    display: flex;
    gap: max(8px, 0.5rem);
  }

  .zoom :is(.zoom-fit, .zoom-centre) {
    /* No narrower than its longest word. */
    min-width: auto;
  }

  .zoom .zoom-centre {
    flex-shrink: 0;
  }

  /* In between: two rows. The width follows the text size (rem): one row
     needs about 1,380 px at A and 1,660 px at A+ ("Képernyőre igazítás"
     and the generation buttons each on two lines at most). */
  @container (max-width: 77.99rem) {
    .bar[data-wide='true'] {
      grid-template-columns: auto auto auto minmax(0, 1fr) auto;
      grid-template-areas:
        'left up down . right'
        'options options options options options';
    }

    .bar[data-wide='true'][data-who] {
      grid-template-areas:
        'left up down who right'
        'options options options options options';
    }

    .everyone {
      justify-self: start;
    }

    .options {
      justify-content: space-between;
    }

    .generations {
      justify-content: flex-start;
    }

    /* The second row has room for the generation buttons on one line each
       and "Képernyőre igazítás" on two (a 1280 px PC with the panel at A+):
       only the zoom buttons give way, down to 920 px of tree. */
    .bar[data-wide='true'] .generations {
      flex-shrink: 0;
    }
  }

  @container (max-width: 919px) {
    .bar[data-wide='true'] .generations {
      flex-shrink: 1;
    }
  }

  /* A phone: one row of five buttons. Zoom and generations are behind
     "Nézet", above the row while it is open; the four edges say "még" over
     an arrow and their count. */
  .bar[data-wide='false'] {
    grid-template-columns: auto repeat(4, minmax(0, 1fr));
    grid-template-areas: 'view left up down right';
    gap: 8px;
  }

  /* The sheet's row is the one that gives way when the window is short (it
     scrolls, below); "Nézet" and the edges keep their full height. */
  .bar[data-wide='false'][data-view='true'] {
    grid-template-rows: minmax(0, auto);
    grid-template-areas:
      'options options options options options'
      'view left up down right';
  }

  /* Narrower than any phone (a PC window zoomed to 400 %, 320 px at A+):
     five buttons do not fit one row; "Nézet" takes a row of its own. */
  @container (max-width: 359px) {
    .bar[data-wide='false'] {
      grid-template-columns: repeat(4, minmax(0, 1fr));
      grid-template-areas:
        'view view view view'
        'left up down right';
    }

    .bar[data-wide='false'][data-view='true'] {
      grid-template-areas:
        'options options options options'
        'view view view view'
        'left up down right';
    }
  }

  /* A sheet taller than its row scrolls inside. The padding keeps the focus
     ring of a button at its edge inside the scrolling box; above and at the
     sides the negative margin gives it back (nothing moves), below it stays,
     so that a button cut off by the scrolling ends 8 px above "Nézet". */
  .bar[data-wide='false'] .options {
    --ring-room: calc(var(--focus-ring-width) + var(--focus-ring-offset));
    flex-direction: column;
    align-items: stretch;
    /* As high as its row, not as its contents (the bar centres the others). */
    align-self: stretch;
    margin: calc(-1 * var(--ring-room)) calc(-1 * var(--ring-room)) 0;
    padding: var(--ring-room);
    overflow-y: auto;
    overscroll-behavior: contain;
  }

  .bar[data-wide='false'] .everyone {
    flex: 1 1 auto;
    justify-content: center;
  }

  .bar[data-wide='false'] .more {
    justify-self: stretch;
    min-width: 56px;
    padding: 3px 2px;
  }

  /* At A+ in a 360 px window "Nézet" gives the four edges their room: they
     are 59 px wide with it (their "more" needs 54), not squeezed under 56 px
     and closer than 8 px. 17rem is 374 px at A+ (306 px at A). */
  @container (max-width: 17rem) {
    .bar[data-wide='false'] .view {
      padding-inline: 4px;
    }
  }

  .two-lines {
    display: grid;
    justify-items: center;
    line-height: 1;
  }

  .count {
    display: inline-flex;
    align-items: center;
    gap: 0.15em;
  }

  .bar[data-wide='false'] .view[aria-expanded='true'] {
    border-color: var(--color-action);
    background: var(--color-toggle-on-bg);
    box-shadow: inset 0 0 0 2px var(--color-action);
    color: var(--color-toggle-on-text);
  }

  /* Two long words side by side: each button takes half. A label that
     needs two lines keeps 3 px clear of the frame. */
  .bar[data-wide='false'] .cluster {
    justify-content: center;
  }

  .bar[data-wide='false'] .generations button {
    flex: 1 1 0;
    padding: 3px 4px;
    line-height: 1;
  }

  /* The sheet's zoom row: the signs and the two named buttons, all four on
     one row when their shortest forms fit, else the signs on one row and the
     named buttons on the row below (a phone at A+). The groups start from
     nothing (basis 0), so the row breaks only when the longest words do not
     fit, not when "Képernyőre igazítás" would merely need two lines. */
  .bar[data-wide='false'] .zoom {
    flex-wrap: wrap;
    gap: 8px;
  }

  .bar[data-wide='false'] .zoom :is(.signs, .named) {
    flex: 1 1 0;
    gap: 8px;
  }

  .bar[data-wide='false'] .zoom .named {
    flex-grow: 2;
  }

  /* 1 px above and below: a name on two lines at A+ stays inside 56 px, so
     the sheet is no taller than with one line. */
  .bar[data-wide='false'] .zoom button {
    flex: 1 1 auto;
    padding: 1px 4px;
    line-height: 1;
  }

  .bar[data-wide='false'] .zoom .zoom-centre {
    flex: 1 0 auto;
  }

  .cluster {
    display: flex;
    gap: max(8px, 0.5rem);
  }

  button {
    /* Targets are at least 56 px, for unsteady hands. */
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.3em;
    min-width: 56px;
    min-height: 56px;
    padding: 0 0.7rem;
    border: var(--border-width) solid var(--color-control-border);
    border-radius: var(--radius-control);
    background: var(--color-control-bg);
    color: var(--color-control-text);
    font: inherit;
    font-size: var(--text-control);
    font-weight: var(--font-weight-strong);
    line-height: 1.1;
    white-space: nowrap;
    cursor: pointer;
  }

  /* Cannot be pressed now: a dotted frame (a shape, not only a paler colour). */
  button:disabled {
    border-style: dotted;
    border-color: var(--color-control-off-border);
    background: transparent;
    color: var(--color-control-off-text);
    font-weight: var(--font-weight-body);
    cursor: default;
  }

  button:focus-visible {
    outline: var(--focus-ring-width) solid var(--color-focus);
    outline-offset: 2px;
  }

  .arrow {
    flex: none;
    width: 1.2em;
    height: 1.2em;
    fill: none;
    stroke: currentColor;
    stroke-width: 2.25;
    stroke-linecap: round;
    stroke-linejoin: round;
  }

  .arrow[data-side='right'] {
    transform: rotate(180deg);
  }

  .arrow[data-side='up'] {
    transform: rotate(90deg);
  }

  .arrow[data-side='down'] {
    transform: rotate(-90deg);
  }

  .glyph {
    padding: 0;
    font-size: calc(var(--text-control) * 1.4);
    line-height: 1;
  }

  .more.idle {
    visibility: hidden;
  }
</style>
