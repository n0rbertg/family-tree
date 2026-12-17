// The texts of the page, for finding things by what they say: read from the
// message catalogues the page is built from (internal/i18n), so a test never
// carries a copy of a sentence.
import { readFileSync } from 'node:fs';
import type { Lang, MessageKey } from '../../src/lib/i18n';

export function catalogue(lang: Lang): Record<string, string> {
  const file = new URL(`../../../internal/i18n/${lang}.json`, import.meta.url);
  return JSON.parse(readFileSync(file, 'utf8')) as Record<string, string>;
}

const catalogues: Record<Lang, Record<string, string>> = {
  hu: catalogue('hu'),
  en: catalogue('en'),
};

/** A message of the page, with its {placeholders} filled in. */
export function text(
  lang: Lang,
  key: MessageKey,
  values: Record<string, string | number> = {},
): string {
  const message = catalogues[lang][key];
  if (message === undefined) throw new Error(`no message "${key}" in ${lang}.json`);
  return message.replace(/\{([a-zA-Z]+)\}/g, (whole, name: string) =>
    name in values ? String(values[name]) : whole,
  );
}

/** The Hungarian text: what the family sees unless they chose English. */
export const hu = (key: MessageKey, values: Record<string, string | number> = {}) =>
  text('hu', key, values);
export const en = (key: MessageKey, values: Record<string, string | number> = {}) =>
  text('en', key, values);

/**
 * A message as a pattern, its {placeholders} standing for any text: for a
 * sentence that names somebody ("Mentve: … adatai.") where the test does not
 * care which name it is.
 */
export function pattern(lang: Lang, key: MessageKey): RegExp {
  const message = text(lang, key);
  const parts = message
    .split(/\{[a-zA-Z]+\}/g)
    .map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  return new RegExp(parts.join('.+'));
}
