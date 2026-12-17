// The one message catalogue, shared with the Go server (internal/i18n).
// The JSON files are the only source of the texts. The page gets them in two
// parts cut at build time (lib/message-parts.ts, vite.config.ts): the main
// part is in this file's bundle; the sentences only the admin area shows come
// with the admin area's chunk, which adds them (lib/admin/messages.ts) before
// any admin page is drawn. Both parts carry both languages, so switching the
// language never waits for anything.
//
// The keys are typed from the JSON files themselves (types only, nothing of
// them is bundled from here), so TypeScript checks every key that is used.
import type en from '../../../internal/i18n/en.json';
import type hu from '../../../internal/i18n/hu.json';
import main from 'virtual:familytree-messages/main';

export type Lang = 'hu' | 'en';
export type MessageKey = keyof typeof hu;

/** Supported languages, default (Hungarian) first. */
export const LANGS: readonly Lang[] = ['hu', 'en'];
export const DEFAULT_LANG: Lang = 'hu';

/** Does not compile unless hu.json and en.json have the same keys. */
type SameKeys = [
  Exclude<MessageKey, keyof typeof en> | Exclude<keyof typeof en, MessageKey>,
] extends [never]
  ? true
  : false;
export const CATALOGUES_AGREE: SameKeys = true;

/** The texts loaded so far: the main part, and the admin part once its chunk has run. */
const catalogues: Record<Lang, Record<string, string>> = { hu: { ...main.hu }, en: { ...main.en } };

/** Adds a part of the catalogue that came with a chunk of its own (both languages). */
export function addMessages(part: Readonly<Record<Lang, Readonly<Record<string, string>>>>): void {
  for (const lang of LANGS) Object.assign(catalogues[lang], part[lang]);
}

export function isLang(value: unknown): value is Lang {
  return value === 'hu' || value === 'en';
}

/** Text of a message in the given language. */
export function t(lang: Lang, key: MessageKey): string {
  // A key whose part has not been loaded shows as itself rather than as
  // "undefined" (lib/message-parts.test.ts keeps that from happening).
  return catalogues[lang][key] ?? key;
}

/**
 * Text of a message with its {placeholders} filled in. The values are put in
 * as they are: a name stays in its dictionary form (the Hungarian texts are
 * written so that no suffix has to be glued to it), and the result is only
 * ever used as a text node. A placeholder without a value stays visible.
 */
export function format(
  lang: Lang,
  key: MessageKey,
  values: Readonly<Record<string, string | number>>,
): string {
  const text = t(lang, key);
  return text.replace(/\{([a-zA-Z]+)\}/g, (whole, name: string, at: number) => {
    if (!Object.hasOwn(values, name)) return whole;
    const value = String(values[name]);
    // A Hungarian date ends in a full stop ("2027. január 13."), and so may a
    // name ("ifj."): at the end of a sentence it is not written twice.
    return value.endsWith('.') && text[at + whole.length] === '.' ? value.slice(0, -1) : value;
  });
}

/** Every key loaded so far (both parts once the admin area's chunk has run), for tests. */
export function messageKeys(lang: Lang): string[] {
  return Object.keys(catalogues[lang]).sort();
}

/** What decides the language before anybody is signed in. */
export interface LangHints {
  /** What the visitor chose with the Magyar | English switch on this device, if anything. */
  chosen?: string | null;
  /** The query string of the address: `?lang=en` is what the forward from the English alias address adds. */
  search?: string;
  /** The browser's languages, most wanted first (navigator.languages). */
  languages?: readonly string[];
}

/**
 * The language of the pages before sign-in: the visitor's own earlier
 * choice, then the address used (`?lang=`), then the first of the browser's
 * languages that the site speaks, then Hungarian. After sign-in the
 * account's language is used instead.
 */
export function pickLang(hints: LangHints): Lang {
  if (isLang(hints.chosen)) return hints.chosen;
  const fromAddress = new URLSearchParams(hints.search ?? '').get('lang')?.toLowerCase();
  if (isLang(fromAddress)) return fromAddress;
  for (const tag of hints.languages ?? []) {
    const primary = tag.toLowerCase().split('-')[0];
    if (isLang(primary)) return primary;
  }
  return DEFAULT_LANG;
}
