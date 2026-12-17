// Keyboard focus is never left under something that sticks to the edge of
// its scroll area (WCAG 2.4.11, "Focus Not Obscured"): the bar at the top of
// a page, the save row of a form, the buttons at the foot of the side panel.
//
// The browser scrolls a focused element into view, but it does not know
// what sticks over it. Everything that sticks carries `data-cover="top"` or
// `data-cover="bottom"` (counted only while it is sticky or fixed); after the browser has scrolled, the scroll area the
// focused element is in moves on by what is still covered.

/** Space kept between a focused element and what covers the area (room for the focus ring). */
export const FOCUS_CLEARANCE = 12;

interface Span {
  top: number;
  bottom: number;
}

/**
 * How far (px, positive is down) the scroll area has to move so that
 * `target` is clear of the covers: `above` are the lower edges of what
 * covers the top of the area, `below` the upper edges of what covers its
 * foot. A target taller than the room between them keeps its top in view.
 */
export function clearance(
  target: Span,
  above: readonly number[],
  below: readonly number[],
  gap = FOCUS_CLEARANCE,
): number {
  const top = Math.max(-Infinity, ...above);
  const bottom = Math.min(Infinity, ...below);
  if (target.bottom + gap > bottom) {
    const down = target.bottom + gap - bottom;
    // Never so far that the top goes under the upper cover.
    return Math.min(down, Math.max(0, target.top - gap - top));
  }
  if (target.top - gap < top) return target.top - gap - top;
  return 0;
}

function scrollParent(element: Element): Element {
  for (let node = element.parentElement; node; node = node.parentElement) {
    const { overflowY } = getComputedStyle(node);
    if ((overflowY === 'auto' || overflowY === 'scroll') && node.scrollHeight > node.clientHeight) {
      return node;
    }
  }
  return document.scrollingElement ?? document.documentElement;
}

/** The scroll area of `target` and the edges of what sticks over it there. */
function edges(target: Element): { area: Element; above: number[]; below: number[] } {
  const area = scrollParent(target);
  const box = target.getBoundingClientRect();
  // The top edge of the scroll area itself bounds it too: with nothing
  // sticking at the top (a short window, where the bars scroll away), a
  // field taller than the room above the Mentés row keeps its top in view.
  const scroller = document.scrollingElement ?? document.documentElement;
  const above: number[] = [area === scroller ? 0 : area.getBoundingClientRect().top];
  const below: number[] = [];
  for (const cover of document.querySelectorAll<HTMLElement>('[data-cover]')) {
    // Only what sticks in the same scroll area, and only while it is shown.
    if (scrollParent(cover) !== area) continue;
    const { position } = getComputedStyle(cover);
    if (position !== 'sticky' && position !== 'fixed') continue;
    const rect = cover.getBoundingClientRect();
    if (rect.height === 0 || rect.right <= box.left || rect.left >= box.right) continue;
    if (cover.dataset.cover === 'top') above.push(rect.bottom);
    else below.push(rect.top);
  }
  return { area, above, below };
}

/** The lower edge of a scroll area, in the window. */
function bottomOf(area: Element): number {
  const scroller = document.scrollingElement ?? document.documentElement;
  return area === scroller ? window.innerHeight : area.getBoundingClientRect().bottom;
}

function move(target: Element): void {
  if (!target.isConnected || target.closest('[data-cover]')) return;
  const { area, above, below } = edges(target);
  // The edges of the scroll area bound it too: the browser may scroll a
  // tall box (a note) just into view, its focus ring cut off by the edge.
  below.push(bottomOf(area));
  const shift = clearance(target.getBoundingClientRect(), above, below);
  if (shift !== 0) area.scrollBy({ top: shift, behavior: 'instant' });
}

/**
 * How far the scroll area has to move so that a focused field and the
 * words of what is wrong with it are in view together (the message may be
 * above the field or below it). When both do not fit between the covers,
 * the field alone is kept in view, whole.
 */
export function revealShift(
  target: Span,
  message: Span | null,
  above: readonly number[],
  below: readonly number[],
  gap = FOCUS_CLEARANCE,
): number {
  if (message === null) return clearance(target, above, below, gap);
  const both = {
    top: Math.min(target.top, message.top),
    bottom: Math.max(target.bottom, message.bottom),
  };
  const room = Math.min(Infinity, ...below) - Math.max(-Infinity, ...above) - 2 * gap;
  return both.bottom - both.top <= room
    ? clearance(both, above, below, gap)
    : clearance(target, above, below, gap);
}

/**
 * After the browser has scrolled a field that was just given the focus
 * into view: the field and its message (`.field-error`) are shown together,
 * clear of the save row and of the window's edges.
 */
export function revealWithMessage(target: Element, message: Element | null): void {
  requestAnimationFrame(() => {
    if (!target.isConnected) return;
    const { area, above, below } = edges(target);
    // The lower edge of the scroll area bounds it too (the browser's own
    // scrolling knows nothing of the message).
    below.push(bottomOf(area));
    const shift = revealShift(
      target.getBoundingClientRect(),
      message?.isConnected ? message.getBoundingClientRect() : null,
      above,
      below,
    );
    if (shift !== 0) area.scrollBy({ top: shift, behavior: 'instant' });
  });
}

/** What `keepFocusClear` needs of the browser; the tests give stand-ins. */
export interface FocusClearEnv {
  /** Runs `run` after the browser's next layout (its own scrolling into view). */
  schedule(run: () => void): unknown;
  cancel(handle: unknown): void;
  /** The element that has the focus now. */
  active(): Element | null;
  /** Moves the scroll area of `target` clear of what covers it. */
  move(target: Element): void;
}

const browserEnv: FocusClearEnv = {
  schedule: (run) => requestAnimationFrame(run),
  cancel: (handle) => cancelAnimationFrame(handle as number),
  active: () => document.activeElement,
  move,
};

/**
 * Watches keyboard focus in `root` for as long as the page lives (call once
 * at start; returns the function that stops it).
 *
 * Only the element that has the focus when the frame comes is moved clear:
 * a quick run of Tab presses can move the focus several times before the
 * next frame, and clearing an element that has lost the focus meanwhile
 * (one the browser has just scrolled under the bar to show the next) would
 * scroll the focused one out of the window again.
 */
export function keepFocusClear(
  root: Pick<Document, 'addEventListener' | 'removeEventListener'> = document,
  env: FocusClearEnv = browserEnv,
): () => void {
  let pending: unknown = null;
  const onFocus = (event: Event): void => {
    const target = event.target as Element | null;
    if (typeof target?.matches !== 'function' || !target.matches(':focus-visible')) return;
    if (pending !== null) env.cancel(pending);
    // After the browser's own scrolling into view.
    pending = env.schedule(() => {
      pending = null;
      if (env.active() === target) env.move(target);
    });
  };
  root.addEventListener('focusin', onFocus);
  return () => {
    root.removeEventListener('focusin', onFocus);
    if (pending !== null) env.cancel(pending);
    pending = null;
  };
}
