// What a screen offers somebody who cannot see it or cannot use a mouse,
// read from the browser itself rather than guessed from the markup:
//
//   - `axProblems`: Chromium's own accessibility tree (the one a screen
//     reader gets, through the DevTools protocol): every control, image and
//     dialog that a screen reader reaches has a name; no control is
//     announced as invalid without a description that says why.
//   - `domFacts` (sent to the browser as it is: it uses nothing from outside
//     its own body): the language of the page and of the words in it, the
//     title, the headings, the landmarks, references to ids that do not
//     exist, ids used twice, and things that can take the focus inside a
//     part hidden from screen readers.
//
// The checks that belong to the comfort numbers (text size, targets,
// contrast, a visible focus ring, the first visible word in a control's
// name) are in support/measure.ts and are not repeated here.
import type { Page } from '@playwright/test';
import type { Lang } from '../../src/lib/i18n';
import { catalogue } from './texts';

/** Roles a screen reader user operates or reads as one thing: each needs a name. */
const NAMED_ROLES = new Set([
  'button',
  'link',
  'textbox',
  'searchbox',
  'checkbox',
  'radio',
  'combobox',
  'listbox',
  'menuitem',
  'switch',
  'tab',
  'slider',
  'spinbutton',
  'image',
  'img',
  'dialog',
  'alertdialog',
]);

interface AxValue {
  value?: unknown;
}
interface AxNode {
  nodeId: string;
  ignored: boolean;
  role?: AxValue;
  name?: AxValue;
  description?: AxValue;
  properties?: { name: string; value: AxValue }[];
  backendDOMNodeId?: number;
}

/** One line per control a screen reader reaches: "role: name". */
export interface AxReport {
  controls: string[];
  problems: string[];
}

/** The accessibility tree of the page as Chromium hands it to a screen reader. */
export async function axProblems(page: Page): Promise<AxReport> {
  const cdp = await page.context().newCDPSession(page);
  try {
    const { nodes } = (await cdp.send('Accessibility.getFullAXTree')) as { nodes: AxNode[] };
    const controls: string[] = [];
    const problems: string[] = [];
    const describe = async (node: AxNode): Promise<string> => {
      if (node.backendDOMNodeId === undefined) return '?';
      try {
        const { object } = (await cdp.send('DOM.resolveNode', {
          backendNodeId: node.backendDOMNodeId,
        })) as { object: { objectId?: string } };
        if (!object.objectId) return '?';
        const { result } = (await cdp.send('Runtime.callFunctionOn', {
          objectId: object.objectId,
          functionDeclaration:
            'function () { return this.outerHTML ? this.outerHTML.slice(0, 160) : String(this.nodeName); }',
          returnByValue: true,
        })) as { result: { value?: unknown } };
        return String(result.value ?? '?');
      } catch {
        return '?';
      }
    };
    for (const node of nodes) {
      if (node.ignored) continue;
      const role = String(node.role?.value ?? '');
      if (!NAMED_ROLES.has(role)) continue;
      const name = String(node.name?.value ?? '').trim();
      const property = (wanted: string): unknown =>
        node.properties?.find((p) => p.name === wanted)?.value.value;
      // A picture of nobody in particular (alt="") is left out of the tree
      // by the browser already; what is here is read out.
      controls.push(`${role}: ${name}`);
      if (name === '') problems.push(`${role} without a name: ${await describe(node)}`);
      const invalid = property('invalid');
      if (invalid !== undefined && invalid !== 'false') {
        const said = String(node.description?.value ?? '').trim();
        if (said === '') {
          problems.push(`${role} "${name}" is invalid but says nothing about why`);
        }
      }
    }
    return { controls, problems };
  } finally {
    await cdp.detach();
  }
}

export interface DomFacts {
  lang: string;
  title: string;
  h1: string[];
  /** "h2 Rokonok", in the order of the page: the outline a screen reader lists. */
  headings: string[];
  main: number;
  problems: string[];
}

/**
 * The page's language, title, headings and landmarks, and what is wrong with
 * them. `words` holds, for the other language, the sentences of the
 * catalogue that differ from this language's: such a sentence in the page
 * must stand inside an element that says it is in that language (lang=).
 */
export function domFacts(args: { lang: string; other: string; words: string[] }): DomFacts {
  const problems: string[] = [];
  const shown = (element: Element): boolean => {
    if (element.closest('[hidden], [inert]')) return false;
    const box = element.getBoundingClientRect();
    if (box.width === 0 && box.height === 0) return false;
    const style = getComputedStyle(element);
    return style.visibility !== 'hidden' && style.display !== 'none';
  };
  const textOf = (element: Element): string =>
    (element.textContent ?? '').replace(/­/g, '').replace(/\s+/g, ' ').trim();
  const describe = (element: Element): string =>
    element.outerHTML.replace(/\s+/g, ' ').slice(0, 120);

  const lang = document.documentElement.lang;
  if (lang !== args.lang) problems.push(`<html lang="${lang}">, the page is in ${args.lang}`);
  const title = document.title.trim();
  if (title === '') problems.push('the page has no title');

  // Headings: one h1 on every screen, no level skipped on the way down.
  const all = [...document.querySelectorAll('h1, h2, h3, h4, h5, h6')].filter(
    (h) => shown(h) && !h.closest('[aria-hidden="true"]'),
  );
  // An open modal dialog is the screen for the moment: its heading counts.
  const modal = document.querySelector('dialog[open]');
  const h1 = all.filter((h) => h.tagName === 'H1').map(textOf);
  if (h1.length !== 1 && !modal) problems.push(`${h1.length} h1 on the screen: ${h1.join(' | ')}`);
  let level = 0;
  const headings: string[] = [];
  for (const h of all) {
    const at = Number(h.tagName.slice(1));
    headings.push(`h${at} ${textOf(h).slice(0, 60)}`);
    if (h.closest('dialog')) continue;
    if (level > 0 && at > level + 1) {
      problems.push(`heading h${at} "${textOf(h).slice(0, 40)}" follows h${level}`);
    }
    if (textOf(h) === '') problems.push(`empty heading ${describe(h)}`);
    level = at;
  }

  // Landmarks: one main in the page.
  const mains = [...document.querySelectorAll('main, [role="main"]')].filter(shown);
  if (mains.length !== 1) problems.push(`${mains.length} main landmarks`);

  // References to ids that are not in the page: a name or a description
  // that a screen reader never gets.
  const ids = new Map<string, number>();
  for (const element of document.querySelectorAll('[id]')) {
    ids.set(element.id, (ids.get(element.id) ?? 0) + 1);
  }
  for (const [id, n] of ids) if (n > 1) problems.push(`id "${id}" used ${n} times`);
  for (const attribute of ['aria-labelledby', 'aria-describedby', 'aria-controls', 'for']) {
    for (const element of document.querySelectorAll(`[${attribute}]`)) {
      if (!shown(element)) continue;
      for (const id of (element.getAttribute(attribute) ?? '').split(/\s+/).filter(Boolean)) {
        if (!ids.has(id))
          problems.push(`${attribute}="${id}" points nowhere: ${describe(element)}`);
      }
    }
  }

  // Something that takes the focus inside a part hidden from screen readers.
  const focusable =
    'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';
  for (const element of document.querySelectorAll(`[aria-hidden="true"] :is(${focusable})`)) {
    if (shown(element)) problems.push(`focusable inside aria-hidden: ${describe(element)}`);
  }

  // Pictures: every <img> says what it shows, or says that it shows
  // nothing worth reading out (alt="").
  for (const image of document.querySelectorAll('img')) {
    if (!image.hasAttribute('alt') && shown(image)) {
      problems.push(`img without alt: ${describe(image)}`);
    }
  }

  // Words of the other language, read out with this language's sounds.
  const foreign = new Set(args.words);
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const seen = new Set<string>();
  while (walker.nextNode()) {
    const parent = walker.currentNode.parentElement;
    if (!parent || parent.closest('script, style, title, [aria-hidden="true"]')) continue;
    const text = (walker.currentNode.textContent ?? '').replace(/­/g, '').trim();
    if (text.length < 4 || !foreign.has(text) || !shown(parent)) continue;
    const said = parent.closest('[lang]')?.getAttribute('lang') ?? '';
    if (said !== args.other && !seen.has(text)) {
      seen.add(text);
      problems.push(`"${text}" is ${args.other} inside lang="${said}"`);
    }
  }
  // The same for names given by attributes.
  for (const element of document.querySelectorAll('[aria-label], [alt], [title], [placeholder]')) {
    if (!shown(element)) continue;
    for (const attribute of ['aria-label', 'alt', 'title', 'placeholder']) {
      const value = element.getAttribute(attribute)?.trim() ?? '';
      if (value.length < 4 || !foreign.has(value)) continue;
      const said = element.closest('[lang]')?.getAttribute('lang') ?? '';
      if (said !== args.other)
        problems.push(`${attribute}="${value}" is ${args.other} inside lang="${said}"`);
    }
  }
  return { lang, title, h1, headings, main: mains.length, problems };
}

/**
 * The sentences of `other`'s catalogue that a page in `lang` must not show
 * as its own words: those that differ from the same message in `lang` and
 * are not a message of `lang` at all (a word both languages use, such as
 * "Magyar" or "English" on the switch, does not count).
 */
export function foreignWords(lang: Lang, other: Lang): string[] {
  const mine = catalogue(lang);
  const theirs = catalogue(other);
  const own = new Set(Object.values(mine));
  return Object.entries(theirs)
    .filter(([key, value]) => mine[key] !== value && !own.has(value) && !value.includes('{'))
    .map(([, value]) => value.trim());
}

/** Everything above for the screen now in the window, as one list of problems. */
export async function a11yFacts(
  page: Page,
  lang: Lang,
): Promise<{ dom: DomFacts; ax: AxReport; problems: string[] }> {
  const other: Lang = lang === 'hu' ? 'en' : 'hu';
  const dom = await page.evaluate(domFacts, {
    lang,
    other,
    words: foreignWords(lang, other),
  });
  const ax = await axProblems(page);
  return { dom, ax, problems: [...dom.problems, ...ax.problems] };
}
