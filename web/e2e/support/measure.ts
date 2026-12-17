// The comfort numbers for everything the family sees (the site is made for
// readers of every age, the oldest included), measured on the real page as it
// is in the window, not eyeballed:
//
//   - text of 18 px or more (years in a tree card may go to 16 px), every
//     target 56 x 56 px or more, no part outside the window, no word cut off
//     in its box: `inspectScreen` (support/inspect.ts);
//   - text contrast of 7:1 or more against the colour really behind it (the
//     painted background of the element or its ancestors, and in the tree the
//     fill of the card, mark or initials tile the text lies on);
//   - every target with an accessible name that holds its first visible word,
//     and 8 px or more between neighbouring targets (measured on the part of
//     each that can be seen);
//   - an icon never without a word beside it;
//   - nothing that sticks out of its box: text cut off by a box that clips, a
//     part of a button or link outside its frame;
//   - the tree's own button bar (support/tree.ts `barProblems`);
//   - a full Tab walk: every stop in the window, not covered, with a visible
//     focus indicator whose ring nothing cuts off.
//
// `auditPage` and `lookAtFocus` are sent to the browser as they are
// (page.evaluate), so they use nothing from outside their own bodies.
import type { Page } from '@playwright/test';
import { inspectScreen, type Inspection } from './inspect';
import { barProblems } from './tree';

export interface PageAudit {
  problems: string[];
  /** The lowest text contrast found, as "ratio text". */
  lowestContrast: string;
  /** The smallest gap between two targets, as "px a / b". */
  smallestGap: string;
  texts: number;
  targets: number;
}

export function auditPage(): PageAudit {
  const MIN_CONTRAST = 7;
  const MIN_GAP = 8;
  const problems: string[] = [];
  const width = window.innerWidth;
  const height = window.innerHeight;
  const round = (n: number): number => Math.round(n * 100) / 100;
  const describe = (element: Element): string => {
    const text = (element.textContent ?? '')
      .replace(/­/g, '')
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 40);
    const classes =
      element
        .getAttribute('class')
        ?.split(/\s+/)
        .filter((c) => !c.startsWith('svelte-'))
        .slice(0, 2)
        .join('.') ?? '';
    return `<${element.tagName.toLowerCase()}${classes ? `.${classes}` : ''}> "${text}"`;
  };
  const shown = (element: Element): boolean => {
    const box = element.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) return false;
    if (element.closest('[hidden], .visually-hidden')) return false;
    const style = getComputedStyle(element);
    // Copies for screen readers only (.visually-hidden, Hyphenated's .spoken).
    if (style.clipPath.startsWith('inset(50%')) return false;
    return style.visibility !== 'hidden' && style.display !== 'none';
  };
  /** The part of a box that can be seen: cut by the window and every clipping box around it. */
  const visible = (element: Element, box: DOMRect = element.getBoundingClientRect()): DOMRect => {
    let { left, top, right, bottom } = box;
    for (let at = element.parentElement; at; at = at.parentElement) {
      const style = getComputedStyle(at);
      if (style.overflowX === 'visible' && style.overflowY === 'visible') continue;
      const clip = at.getBoundingClientRect();
      if (style.overflowX !== 'visible') {
        left = Math.max(left, clip.left);
        right = Math.min(right, clip.right);
      }
      if (style.overflowY !== 'visible') {
        top = Math.max(top, clip.top);
        bottom = Math.min(bottom, clip.bottom);
      }
    }
    // A bar that sticks over the scroll area (data-cover, as in
    // src/lib/focus-clear.ts) hides what scrolls beneath it: a relative's
    // chip under the side panel's buttons is seen only down to the bar.
    if (!element.closest('[data-cover]')) {
      for (const cover of document.querySelectorAll<HTMLElement>('[data-cover]')) {
        const { position } = getComputedStyle(cover);
        if (position !== 'sticky' && position !== 'fixed') continue;
        const rect = cover.getBoundingClientRect();
        if (rect.height === 0 || rect.right <= left || rect.left >= right) continue;
        if (rect.bottom <= top || rect.top >= bottom) continue;
        // (A box that begins above the window, or ends below it, is cut
        // by the window first: what is left of it starts at the window's edge.)
        if (cover.dataset['cover'] === 'top' && rect.top <= Math.max(top, 0)) {
          top = Math.max(top, rect.bottom);
        }
        if (cover.dataset['cover'] === 'bottom' && rect.bottom >= Math.min(bottom, height)) {
          bottom = Math.min(bottom, rect.top);
        }
      }
    }
    left = Math.max(left, 0);
    top = Math.max(top, 0);
    right = Math.min(right, width);
    bottom = Math.min(bottom, height);
    return new DOMRect(left, top, Math.max(0, right - left), Math.max(0, bottom - top));
  };
  const seen = (box: DOMRect): boolean => box.width > 1 && box.height > 1;

  // --- colours ---------------------------------------------------------------------
  const parse = (value: string): number[] | null => {
    const match = /rgba?\(([^)]+)\)/.exec(value);
    if (!match) return null;
    const parts = (match[1] ?? '')
      .split(/[\s,/]+/)
      .filter(Boolean)
      .map(Number);
    return [parts[0] ?? 0, parts[1] ?? 0, parts[2] ?? 0, parts[3] ?? 1];
  };
  /** A colour laid over another (alpha compositing). */
  const over = (top: number[], below: number[]): number[] => {
    const a = top[3] ?? 1;
    return [0, 1, 2].map((i) => (top[i] ?? 0) * a + (below[i] ?? 0) * (1 - a)).concat(1);
  };
  const luminance = (colour: number[]): number => {
    const channel = (value: number): number => {
      const c = value / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    };
    return (
      0.2126 * channel(colour[0] ?? 0) +
      0.7152 * channel(colour[1] ?? 0) +
      0.0722 * channel(colour[2] ?? 0)
    );
  };
  const ratio = (a: number[], b: number[]): number => {
    const x = luminance(a);
    const y = luminance(b);
    // Rounded down, as the design harness does: 6.996 is not 7.
    return Math.floor(((Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)) * 100) / 100;
  };
  /** The painted background behind an HTML element: its own and its ancestors', laid over each other. */
  const backgroundOf = (element: Element | null): number[] => {
    const layers: number[][] = [];
    for (let at = element; at; at = at.parentElement) {
      const colour = parse(getComputedStyle(at).backgroundColor);
      if (colour && (colour[3] ?? 0) > 0) {
        layers.push(colour);
        if ((colour[3] ?? 0) >= 1) break;
      }
    }
    let result = [255, 255, 255, 1];
    for (const layer of layers.reverse()) result = over(layer, result);
    return result;
  };
  /** In the tree, text lies on a shape: the card, the mark, the initials tile. */
  const svgBackground = (text: SVGElement): number[] => {
    const shape =
      text.closest('.twice')?.querySelector('rect') ??
      (text.classList.contains('initials')
        ? text.parentElement?.querySelector('.initials-box')
        : null) ??
      text.closest('a.card, .ghost')?.querySelector('.frame') ??
      text.closest('.unknown')?.querySelector('rect') ??
      null;
    const below = backgroundOf(text.ownerSVGElement?.parentElement ?? null);
    if (!shape) return below;
    const fill = parse(getComputedStyle(shape).fill);
    return fill ? over(fill, below) : below;
  };

  // --- text: contrast ---------------------------------------------------------------
  let lowest = { ratio: Infinity, text: '' };
  let texts = 0;
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const parent = node.parentElement;
    const words = (node.nodeValue ?? '').trim();
    if (!parent || words === '' || parent.closest('script, style, noscript, title')) continue;
    if (!shown(parent)) continue;
    const range = document.createRange();
    range.selectNodeContents(node);
    const box = visible(parent, range.getBoundingClientRect());
    if (!seen(box)) continue;
    // Text under something else (a sticky bar over a scrolled list) is not seen.
    const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
    if (hit && !parent.contains(hit) && !hit.contains(parent)) continue;
    const style = getComputedStyle(parent);
    const svg = parent instanceof SVGElement;
    const fg = parse(svg ? style.fill : style.color);
    if (!fg) continue;
    const bg = svg ? svgBackground(parent) : backgroundOf(parent);
    const value = ratio(over(fg, bg), bg);
    texts += 1;
    if (value < lowest.ratio) lowest = { ratio: value, text: words.slice(0, 30) };
    if (value < MIN_CONTRAST) {
      problems.push(`text contrast ${value}:1 (under 7:1): ${describe(parent)}`);
    }
  }

  // --- targets: names, gaps -----------------------------------------------------------
  const TARGETS =
    'a[href], button, input:not([type="hidden"]), select, textarea, summary, [role="button"], [tabindex]:not([tabindex="-1"])';
  const targets = [...document.querySelectorAll(TARGETS)]
    .map((element) =>
      element instanceof HTMLInputElement && ['radio', 'checkbox'].includes(element.type)
        ? (element.closest('label') ?? element)
        : element,
    )
    .filter((element, i, all) => all.indexOf(element) === i && shown(element))
    // While a modal dialog is open (the question before an undo), the page
    // behind it cannot be reached: only the dialog's own targets count.
    .filter((element) => {
      const modal = document.querySelector('dialog:modal');
      return modal === null || modal.contains(element);
    });
  /** Visible words of an element, without what is hidden from everybody. */
  const wordsOf = (element: Element): string => {
    let text = '';
    const inner = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = inner.nextNode(); node; node = inner.nextNode()) {
      const parent = node.parentElement;
      if (!parent || parent.closest('title, .visually-hidden') || !shown(parent)) continue;
      text += ` ${node.nodeValue ?? ''}`;
    }
    return text.replace(/[­…]/g, '').replace(/\s+/g, ' ').trim();
  };
  const accessibleName = (element: Element): string => {
    const by = element.getAttribute('aria-labelledby');
    if (by) {
      return by
        .split(/\s+/)
        .map((id) => document.getElementById(id)?.textContent ?? '')
        .join(' ')
        .trim();
    }
    const label = element.getAttribute('aria-label')?.trim();
    if (label) return label;
    if (
      element instanceof HTMLInputElement ||
      element instanceof HTMLTextAreaElement ||
      element instanceof HTMLSelectElement
    ) {
      const labels = [...(element.labels ?? [])].map((l) => l.textContent ?? '').join(' ');
      return (labels || element.title || '').trim();
    }
    let text = '';
    const inner = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = inner.nextNode(); node; node = inner.nextNode()) {
      if (node.parentElement?.closest('[aria-hidden="true"]')) continue;
      text += ` ${node.nodeValue ?? ''}`;
    }
    const alt = [...element.querySelectorAll('img[alt]')].map((img) => img.getAttribute('alt'));
    return (
      `${text} ${alt.join(' ')}`.replace(/\s+/g, ' ').trim() ||
      (element.getAttribute('title') ?? '')
    );
  };
  for (const target of targets) {
    const name = accessibleName(target);
    if (name === '') {
      problems.push(`no accessible name: ${describe(target)}`);
      continue;
    }
    // What is seen is in what is spoken (WCAG 2.5.3): its first word at
    // least. Initials on a photo's place ("KI") are a picture, not a word.
    const seenWords = wordsOf(target).match(/[\p{L}\p{N}+−-]+/gu) ?? [];
    while (seenWords.length > 1 && /^\p{Lu}{1,3}$/u.test(seenWords[0] ?? '')) seenWords.shift();
    const first = seenWords[0];
    if (first && !name.toLowerCase().replace(/­/g, '').includes(first.toLowerCase())) {
      problems.push(
        `the name "${name.slice(0, 40)}" lacks the visible "${first}": ${describe(target)}`,
      );
    }
    // A "máshol a fán" card of the whole-tree view: every line it shows is in
    // its name, so that a voice user can say any of them.
    if (target.matches('a.reference')) {
      const plain = (value: string): string =>
        value
          .toLowerCase()
          .replace(/[^\p{L}\p{N} ]/gu, ' ')
          .replace(/\s+/g, ' ')
          .trim();
      const spoken = plain(name);
      const lines = target.querySelectorAll('text');
      for (const line of lines) {
        if (!shown(line)) continue;
        const seenLine = plain((line.textContent ?? '').replace(/[­…]/g, '').replace(/-$/, ''));
        if (seenLine !== '' && !spoken.includes(seenLine)) {
          problems.push(
            `the name "${name.slice(0, 50)}" lacks the visible "${seenLine}": ${describe(target)}`,
          );
        }
      }
    }
  }
  let smallestGap = { px: Infinity, what: '' };
  const parts = targets
    .map((element) => ({ element, box: visible(element) }))
    .filter((part) => seen(part.box));
  for (let i = 0; i < parts.length; i += 1) {
    for (let j = i + 1; j < parts.length; j += 1) {
      const a = parts[i];
      const b = parts[j];
      if (!a || !b || a.element.contains(b.element) || b.element.contains(a.element)) continue;
      const dx = Math.max(0, b.box.left - a.box.right, a.box.left - b.box.right);
      const dy = Math.max(0, b.box.top - a.box.bottom, a.box.top - b.box.bottom);
      const gap = Math.hypot(dx, dy);
      const what = `${describe(a.element)} / ${describe(b.element)}`;
      if (gap < smallestGap.px) smallestGap = { px: gap, what };
      if (gap < MIN_GAP - 0.01) problems.push(`${round(gap)} px between targets: ${what}`);
    }
  }

  // --- icons with words -------------------------------------------------------------
  for (const icon of document.querySelectorAll('svg')) {
    if (icon.closest('.tree .stage') || !shown(icon) || !seen(visible(icon))) continue;
    const holder =
      icon.closest('a[href], button, [role="button"], label, summary') ?? icon.parentElement;
    if (!holder) continue;
    // An icon in the frame of a field is named by the field's label.
    const field = holder.querySelector('input, select, textarea') as HTMLInputElement | null;
    const labels = [...(field?.labels ?? [])].map((label) => label.textContent ?? '').join(' ');
    if (!/[\p{L}\p{N}]/u.test(`${wordsOf(holder)} ${labels}`)) {
      problems.push(`an icon without a word: ${describe(holder)}`);
    }
  }

  // --- nothing sticks out of its box ---------------------------------------------------
  // Text cut off by a box that clips without scrolling (a scroll area only
  // hides what can be scrolled to; the tree's window is panned, so its cards
  // are left out; a line that ends in "…" clips on purpose).
  const cutWalker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = cutWalker.nextNode(); node; node = cutWalker.nextNode()) {
    const parent = node.parentElement;
    if (!parent || (node.nodeValue ?? '').trim() === '' || parent instanceof SVGElement) continue;
    if (parent.closest('script, style, noscript, title') || !shown(parent)) continue;
    if (getComputedStyle(parent).textOverflow === 'ellipsis') continue;
    const range = document.createRange();
    range.selectNodeContents(node);
    const box = range.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) continue;
    for (let at = parent.parentElement; at; at = at.parentElement) {
      const style = getComputedStyle(at);
      const clips = (value: string) => value === 'hidden' || value === 'clip';
      // A scroll area owns what is in it: the rest is a scroll away.
      if (
        ['auto', 'scroll'].includes(style.overflowX) ||
        ['auto', 'scroll'].includes(style.overflowY)
      )
        break;
      if (!clips(style.overflowX) && !clips(style.overflowY)) continue;
      const clip = at.getBoundingClientRect();
      const cutX =
        clips(style.overflowX) && (box.left < clip.left - 1 || box.right > clip.right + 1);
      const cutY =
        clips(style.overflowY) && (box.top < clip.top - 1 || box.bottom > clip.bottom + 1);
      if (cutX || cutY) {
        problems.push(`text cut off by ${describe(at)}: ${describe(parent)}`);
        break;
      }
    }
  }
  for (const target of targets) {
    if (target instanceof SVGElement) continue;
    const style = getComputedStyle(target);
    if (style.overflowX !== 'visible' || style.overflowY !== 'visible') continue;
    const frame = target.getBoundingClientRect();
    for (const part of target.querySelectorAll('*')) {
      if (!shown(part) || part.closest('.visually-hidden')) continue;
      const box = part.getBoundingClientRect();
      if (
        box.left < frame.left - 1 ||
        box.right > frame.right + 1 ||
        box.top < frame.top - 1 ||
        box.bottom > frame.bottom + 1
      ) {
        problems.push(`${describe(part)} sticks out of ${describe(target)}`);
      }
    }
  }

  return {
    problems: [...new Set(problems)],
    lowestContrast: `${lowest.ratio} "${lowest.text}"`,
    smallestGap: `${round(smallestGap.px)} px ${smallestGap.what}`,
    texts,
    targets: targets.length,
  };
}

export interface FocusStop {
  n: number;
  what: string;
  rect: [number, number, number, number];
  /** How many of three points across its middle show the element itself. */
  seen: number;
  /** "outline 3px", "card frame" or "none". */
  indicator: string;
  /** Sides of the focus ring that something cuts off. */
  ringCut: string[];
}

/** The focused element: where it is, whether it can be seen, and its focus indicator. */
export function lookAtFocus(): Omit<FocusStop, 'n'> | null {
  const element = document.activeElement;
  if (!element || element === document.body || element.id === '__walk-start') return null;
  const rect = element.getBoundingClientRect();
  const y = rect.top + rect.height / 2;
  let seen = 0;
  for (const share of [0.2, 0.5, 0.8]) {
    const x = rect.left + rect.width * share;
    if (x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) continue;
    const hit = document.elementFromPoint(x, y);
    if (hit && (element.contains(hit) || hit.contains(element))) seen += 1;
  }
  const style = getComputedStyle(element);
  let indicator = 'none';
  let ring = 0;
  const outline = Number.parseFloat(style.outlineWidth) || 0;
  if (style.outlineStyle !== 'none' && outline >= 2) {
    indicator = `outline ${outline}px`;
    ring = (Number.parseFloat(style.outlineOffset) || 0) + outline;
  } else if (element.matches('.tree a.card:focus-visible')) {
    const frame = element.querySelector('.frame');
    const dash = frame ? getComputedStyle(frame).strokeDasharray : 'none';
    const widthPx = frame ? Number.parseFloat(getComputedStyle(frame).strokeWidth) : 0;
    if (dash !== 'none' && widthPx >= 2) indicator = `card frame ${widthPx}px dashed`;
  } else if (element.matches('.tree a.reference:focus-visible')) {
    // A "máshol a fán" card of the whole-tree view: dashed like a card.
    const frame = element.querySelector('.frame');
    const dash = frame ? getComputedStyle(frame).strokeDasharray : 'none';
    const widthPx = frame ? Number.parseFloat(getComputedStyle(frame).strokeWidth) : 0;
    if (dash !== 'none' && widthPx >= 2) indicator = `reference frame ${widthPx}px dashed`;
  } else if (element.matches('.tree .ghost:focus-visible')) {
    // A "+ Apa hozzáadása" card is dashed already (2 px green); focused, its
    // frame turns to the 5 px ink of a focused card (one focus ring for every card).
    const frame = element.querySelector('.frame');
    const widthPx = frame ? Number.parseFloat(getComputedStyle(frame).strokeWidth) : 0;
    if (widthPx >= 4) indicator = `ghost frame ${widthPx}px`;
  }
  // The ring, where it lies outside the element, must not be cut off by a
  // box that clips or by the window.
  const ringCut: string[] = [];
  if (ring > 0) {
    const outer = {
      left: rect.left - ring,
      top: rect.top - ring,
      right: rect.right + ring,
      bottom: rect.bottom + ring,
    };
    let clip = { left: 0, top: 0, right: innerWidth, bottom: innerHeight };
    for (let at = element.parentElement; at; at = at.parentElement) {
      const s = getComputedStyle(at);
      const box = at.getBoundingClientRect();
      if (s.overflowX !== 'visible') {
        clip = {
          ...clip,
          left: Math.max(clip.left, box.left),
          right: Math.min(clip.right, box.right),
        };
      }
      if (s.overflowY !== 'visible') {
        clip = {
          ...clip,
          top: Math.max(clip.top, box.top),
          bottom: Math.min(clip.bottom, box.bottom),
        };
      }
    }
    if (outer.left < clip.left - 1) ringCut.push('left');
    if (outer.right > clip.right + 1) ringCut.push('right');
    if (outer.top < clip.top - 1) ringCut.push('top');
    if (outer.bottom > clip.bottom + 1) ringCut.push('bottom');
  }
  const label =
    element.getAttribute('aria-label') ??
    (element as HTMLElement).innerText?.replace(/\s+/g, ' ').trim() ??
    '';
  return {
    what: `<${element.tagName.toLowerCase()}> ${label.replace(/­/g, '').slice(0, 40)}`,
    rect: [rect.left, rect.top, rect.width, rect.height].map((v) => Math.round(v)) as [
      number,
      number,
      number,
      number,
    ],
    seen,
    indicator,
    ringCut,
  };
}

export interface TabWalk {
  stops: FocusStop[];
  /** Whether the walk was stopped at `max` stops before it came round. */
  capped: boolean;
  problems: string[];
}

/**
 * Tab from the very top of the page to its end (or `max` stops): every stop
 * must be in the window, not covered (three points across its middle hit
 * it), with a focus indicator of 2 px or more that nothing cuts off.
 */
export async function tabWalk(page: Page, max = 140): Promise<TabWalk> {
  await page.evaluate(() => {
    window.scrollTo(0, 0);
    const probe = document.createElement('span');
    probe.id = '__walk-start';
    probe.tabIndex = -1;
    document.body.prepend(probe);
    probe.focus({ preventScroll: true });
  });
  const stops: FocusStop[] = [];
  const firstSeen = new Set<string>();
  let capped = true;
  for (let n = 1; n <= max; n += 1) {
    await page.keyboard.press('Tab');
    if (n === 1) await page.evaluate(() => document.getElementById('__walk-start')?.remove());
    // The browser's scrolling, then the page's own (focus-clear, the tree's pan).
    await page.evaluate(
      () =>
        new Promise((done) =>
          requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(done, 30))),
        ),
    );
    const stop = await page.evaluate(lookAtFocus);
    if (!stop) {
      capped = false;
      break;
    }
    // Round the end into the browser's own buttons and back to the start.
    const key = `${stop.what}@${stop.rect.join(',')}`;
    if (firstSeen.has(key) && n > 2 && key === [...firstSeen][0]) {
      capped = false;
      break;
    }
    firstSeen.add(key);
    stops.push({ n, ...stop });
  }
  await page.evaluate(() => document.getElementById('__walk-start')?.remove());
  const problems = stops.flatMap((stop) => {
    const found: string[] = [];
    if (stop.seen < 3) found.push(`Tab stop ${stop.n} ${stop.what}: ${stop.seen} of 3 points seen`);
    if (stop.indicator === 'none')
      found.push(`Tab stop ${stop.n} ${stop.what}: no focus indicator`);
    if (stop.ringCut.length > 0) {
      found.push(
        `Tab stop ${stop.n} ${stop.what}: focus ring cut off at ${stop.ringCut.join(', ')}`,
      );
    }
    return found;
  });
  return { stops, capped, problems };
}

export interface ScreenAudit {
  screen: string;
  inspection: Inspection;
  page: PageAudit;
  bar: string[] | null;
  walk: { stops: number; capped: boolean };
  problems: string[];
}

/** Everything above for the screen now in the window. */
export async function auditScreen(
  page: Page,
  screen: string,
  options: { walk?: boolean; maxStops?: number } = {},
): Promise<ScreenAudit> {
  await page.evaluate(() => document.fonts.ready);
  const inspection = await page.evaluate(inspectScreen);
  const audit = await page.evaluate(auditPage);
  const tree = (await page.locator('.tree[data-focus] .bar').count()) > 0;
  const bar = tree ? await barProblems(page) : null;
  const walk =
    options.walk === false
      ? { stops: [], capped: false, problems: [] }
      : await tabWalk(page, options.maxStops);
  // Back to the top for whatever comes next.
  await page.evaluate(() => {
    (document.activeElement as HTMLElement | null)?.blur();
    window.scrollTo(0, 0);
    document.querySelector('main.main')?.scrollTo(0, 0);
  });
  return {
    screen,
    inspection,
    page: audit,
    bar,
    walk: { stops: walk.stops.length, capped: walk.capped },
    problems: [
      ...inspection.problems,
      ...audit.problems,
      ...(bar ?? []).map((problem) => `tree bar: ${problem}`),
      ...walk.problems,
    ],
  };
}
