// What a screen is measured for, inside the page: the site's minimums (text
// at least 18 px, targets at least 56 px) and two things a screenshot shows
// only to somebody who looks closely: words that are cut off, and parts that
// stick out of the window. Used by support/measure.ts.
//
// `inspectScreen` is sent to the browser as it is (page.evaluate), so it
// uses nothing from outside its own body.

export interface Inspection {
  /** The smallest text on the screen, in px as drawn. */
  smallestTextPx: number;
  /** The smallest thing to press, as "width x height what". */
  smallestTarget: string;
  /** Font families the browser has loaded files for. */
  fontsLoaded: string[];
  /** Size of the names on the cards of the tree, in px as drawn; null without a tree. */
  treeNamePx: number | null;
  /** The smallest card of the tree, as "width x height"; null without a tree. */
  smallestCard: string | null;
  problems: string[];
}

export function inspectScreen(): Inspection {
  const MIN_TEXT = 18;
  /** Years that do not fit a card and the mark "2× a fán" may go down to this: a label that does not fit is set smaller, down to 16 px, before the card grows. */
  const MIN_TEXT_TREE_SMALL = 16;
  const MIN_TARGET = 56;
  const problems: string[] = [];
  const round = (n: number): number => Math.round(n * 10) / 10;

  const shown = (element: Element): boolean => {
    const box = element.getBoundingClientRect();
    if (box.width === 0 || box.height === 0) return false;
    const style = getComputedStyle(element);
    return style.visibility !== 'hidden' && style.display !== 'none';
  };
  const describe = (element: Element): string => {
    const text = (element.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 40);
    const classes = element.getAttribute('class')?.split(/\s+/).slice(0, 2).join('.') ?? '';
    return `<${element.tagName.toLowerCase()}${classes ? `.${classes}` : ''}> "${text}"`;
  };

  // The tree draws in SVG units and may be zoomed: sizes there are as drawn.
  // The tree view itself (it carries the zoom), not the screen around it,
  // which is a `.tree` too and comes first in the page.
  const tree = document.querySelector('.tree[data-scale]') ?? document.querySelector('.tree');
  const scale = Number(tree?.getAttribute('data-scale') ?? 1) || 1;
  const drawnPx = (element: Element): number => {
    const size = parseFloat(getComputedStyle(element).fontSize);
    return element instanceof SVGElement && element.closest('.tree') ? size * scale : size;
  };

  // --- text sizes ---------------------------------------------------------------
  let smallestTextPx = Infinity;
  const small = new Set<string>();
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const parent = walker.currentNode.parentElement;
    if (!parent || (walker.currentNode.textContent ?? '').trim() === '') continue;
    if (parent.closest('option, title, script, style') || !shown(parent)) continue;
    const size = drawnPx(parent);
    smallestTextPx = Math.min(smallestTextPx, size);
    // Zoomed out, every text of the tree may be as small as 16 px, never
    // smaller ("−" and "Képernyőre igazítás" stop zooming out there, so that
    // a name stays readable).
    const mayBeSmall =
      parent.matches('.tree text.years, .tree .twice text') ||
      (scale < 1 && parent instanceof SVGElement && parent.closest('.tree') !== null);
    if (size < (mayBeSmall ? MIN_TEXT_TREE_SMALL : MIN_TEXT) - 0.01) {
      small.add(`text of ${round(size)} px: ${describe(parent)}`);
    }
  }
  problems.push(...small);

  // --- targets ------------------------------------------------------------------
  let smallestTarget = '';
  let smallestSide = Infinity;
  const pressed = 'a[href], button, input, select, textarea, [role="button"]';
  for (const element of document.querySelectorAll(pressed)) {
    // A radio button or a check box is pressed through the box around it and its words.
    const target =
      element instanceof HTMLInputElement &&
      (element.type === 'radio' || element.type === 'checkbox')
        ? (element.closest('label') ?? element)
        : element;
    if (!shown(target)) continue;
    const box = target.getBoundingClientRect();
    const side = Math.min(box.width, box.height);
    const what = `${round(box.width)} x ${round(box.height)} ${describe(target)}`;
    if (side < smallestSide) {
      smallestSide = side;
      smallestTarget = what;
    }
    if (side < MIN_TARGET - 0.5) problems.push(`target under 56 px: ${what}`);
  }

  // --- words that are cut off, parts outside the window ---------------------------
  const width = document.documentElement.clientWidth;
  if (document.documentElement.scrollWidth > width + 1) {
    problems.push(
      `the page is ${document.documentElement.scrollWidth} px wide in a window of ${width} px`,
    );
  }
  for (const element of document.querySelectorAll('body *')) {
    if (element instanceof SVGElement || element.closest('.tree .stage') || !shown(element))
      continue;
    const box = element.getBoundingClientRect();
    if (box.right > width + 1 || box.left < -1) {
      problems.push(
        `outside the window (${round(box.left)}–${round(box.right)} px): ${describe(element)}`,
      );
    }
    if (element.children.length === 0 || element.matches('a, button, label, h1, h2, h3, p, dd')) {
      const cut = element.scrollWidth > element.clientWidth + 1 && element.clientWidth > 0;
      const clips = getComputedStyle(element).overflowX !== 'visible';
      if (cut && !clips && !(element instanceof HTMLInputElement)) {
        problems.push(
          `does not fit (${element.scrollWidth} px of text in ${element.clientWidth} px): ${describe(element)}`,
        );
      }
    }
  }

  // --- the tree --------------------------------------------------------------------
  let treeNamePx: number | null = null;
  let smallestCard: string | null = null;
  if (tree) {
    const names = [...tree.querySelectorAll('a.card text.name')];
    treeNamePx = names.length === 0 ? null : Math.min(...names.map(drawnPx));
    if (scale === 1 && treeNamePx !== null && treeNamePx < MIN_TEXT - 0.01) {
      problems.push(`names in the tree are ${round(treeNamePx)} px`);
    }
    let area = Infinity;
    for (const frame of tree.querySelectorAll('a.card .frame, .ghost .frame')) {
      const box = frame.getBoundingClientRect();
      const w = box.width / scale;
      const h = box.height / scale;
      if (w * h < area) {
        area = w * h;
        smallestCard = `${round(w)} x ${round(h)}`;
      }
      // The frame's own line is part of what getBoundingClientRect reports.
      if (w < 150 - 0.01 || h < 72 - 0.01) problems.push(`a card of ${round(w)} x ${round(h)} px`);
    }
    if (names.length === 0) problems.push('the tree shows no card');
  }

  return {
    smallestTextPx: round(smallestTextPx),
    smallestTarget,
    fontsLoaded: [
      ...new Set(
        [...document.fonts]
          .filter((face) => face.status === 'loaded')
          .map((face) => face.family.replace(/^["']|["']$/g, '')),
      ),
    ].sort(),
    treeNamePx: treeNamePx === null ? null : round(treeNamePx),
    smallestCard,
    problems: [...new Set(problems)],
  };
}

/** The colour a custom property stands for, as [r, g, b, alpha] in sRGB bytes; null when it is no colour. */
export function readColours(tokens: string[]): Record<string, number[] | null> {
  const context = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  const probe = document.createElement('span');
  document.body.append(probe);
  const result: Record<string, number[] | null> = {};
  for (const token of tokens) {
    const value = getComputedStyle(document.documentElement).getPropertyValue(token).trim();
    probe.style.color = '';
    probe.style.color = `var(${token})`;
    if (!context || value === '' || probe.style.color === '') {
      result[token] = null;
      continue;
    }
    context.clearRect(0, 0, 1, 1);
    context.fillStyle = getComputedStyle(probe).color;
    context.fillRect(0, 0, 1, 1);
    result[token] = [...context.getImageData(0, 0, 1, 1).data];
  }
  probe.remove();
  return result;
}
