// Dates the way people write them, never as numbers only: "1946. március
// 3.", "1946. március", "1946", "1946 körül"; in
// English "3 March 1946", "about 1946". A date travels as {qualifier, y, m,
// d} (docs/API.md, "Dates and facts"), never as a JavaScript Date.
//
// A date another program wrote in a form the application does not edit
// comes as `{text}`: the GEDCOM value itself ("BET 1900 AND 1905", "FROM
// 1940 TO 1945", "INT 1946 (húsvét után)"). The forms of GEDCOM 5.5.1 whose
// parts are plain dates are written out in words like any other date; what
// is left (another calendar, a double year, free text) is shown as it is.
import type { ApiDate } from './api';
import { format, t, type Lang, type MessageKey } from './i18n';

type Qualifier = NonNullable<ApiDate['qualifier']>;

/** A plain date: a year, maybe a month and a day, and how sure it is. */
interface Plain {
  qualifier: Qualifier;
  y: number;
  m?: number;
  d?: number;
}

const GEDCOM_MONTHS = [
  'JAN',
  'FEB',
  'MAR',
  'APR',
  'MAY',
  'JUN',
  'JUL',
  'AUG',
  'SEP',
  'OCT',
  'NOV',
  'DEC',
];

function monthName(lang: Lang, month: number | undefined): string | null {
  if (month === undefined || !Number.isInteger(month) || month < 1 || month > 12) return null;
  return t(lang, `date.month.${month}` as MessageKey);
}

/** The mark of a death date, set against the date itself: "†1999. március 3.", "after †2000". */
export const DAGGER = '†';

/** "1946. március 3." / "3 March 1946", without the qualifier. */
function bare(date: Plain, lang: Lang): string {
  const month = monthName(lang, date.m);
  const day =
    month !== null && date.d !== undefined && Number.isInteger(date.d) && date.d >= 1
      ? date.d
      : undefined;
  if (lang === 'hu') {
    if (month === null) return String(date.y);
    return `${date.y}. ${month}${day === undefined ? '' : ` ${day}.`}`;
  }
  return [day, month, date.y].filter((part) => part !== undefined && part !== null).join(' ');
}

function plain(date: Plain, lang: Lang, mark = ''): string {
  const text = mark + bare(date, lang);
  switch (date.qualifier) {
    case 'about':
      return format(lang, 'date.about', { date: text });
    case 'before':
      return format(lang, 'date.before', { date: text });
    case 'after':
      return format(lang, 'date.after', { date: text });
    default:
      return text;
  }
}

/**
 * A plain GEDCOM date, "3 MAR 1946", "MAR 1946", "1946", each maybe after
 * ABT, CAL, EST, BEF or AFT, in any letter case and with or without full
 * stops (the server's own reader takes the same forms). Null for anything
 * else.
 */
function readPlain(words: readonly string[]): Plain | null {
  let rest = [...words];
  let qualifier: Qualifier = 'exact';
  const first = rest[0]?.replace(/\.$/, '');
  if (first === 'ABT' || first === 'CAL' || first === 'EST') qualifier = 'about';
  else if (first === 'BEF') qualifier = 'before';
  else if (first === 'AFT') qualifier = 'after';
  if (qualifier !== 'exact') rest = rest.slice(1);
  if (rest.length < 1 || rest.length > 3) return null;
  const year = rest[rest.length - 1] ?? '';
  if (!/^\d{1,4}$/.test(year) || Number(year) === 0) return null;
  const date: Plain = { qualifier, y: Number(year) };
  if (rest.length >= 2) {
    const month = GEDCOM_MONTHS.indexOf((rest[rest.length - 2] ?? '').replace(/\.$/, ''));
    if (month < 0) return null;
    date.m = month + 1;
  }
  if (rest.length === 3) {
    const day = rest[0] ?? '';
    if (!/^\d{1,2}$/.test(day) || Number(day) < 1 || Number(day) > 31) return null;
    date.d = Number(day);
  }
  return date;
}

/** The words of a GEDCOM date value, upper case, without the Gregorian escape. */
function wordsOf(text: string): string[] {
  const words = text
    .trim()
    .toUpperCase()
    .split(/\s+/)
    .filter((word) => word !== '');
  return words[0] === '@#DGREGORIAN@' ? words.slice(1) : words;
}

/** Splits `words` at the keyword `at` (e.g. "AND"); null when it is not there once. */
function splitAt(words: readonly string[], at: string): [string[], string[]] | null {
  const index = words.indexOf(at);
  if (index < 0 || words.indexOf(at, index + 1) >= 0) return null;
  return [words.slice(0, index), words.slice(index + 1)];
}

/** A date written by another program, in words; null when it is not one of the known forms. */
function readText(text: string, lang: Lang, mark: string): string | null {
  const original = text.trim();
  // "INT 1946 (húsvét után)": a date and the words it was read from.
  const interpreted = /^INT\.?\s+(.+?)\s*\((.*)\)\s*$/is.exec(original);
  if (interpreted) {
    const date = readPlain(wordsOf(interpreted[1] ?? ''));
    const phrase = (interpreted[2] ?? '').trim();
    if (!date) return null;
    return phrase === '' ? plain(date, lang, mark) : `${plain(date, lang, mark)} (${phrase})`;
  }
  // "(a háború alatt)": a phrase only.
  const phrase = /^\((.*)\)$/s.exec(original);
  if (phrase) return (phrase[1] ?? '').trim() || null;

  const words = wordsOf(original);
  const [first, ...rest] = words;
  if (first === 'BET' || first === 'BET.') {
    const parts = splitAt(rest, 'AND');
    const from = parts ? readPlain(parts[0]) : null;
    const to = parts ? readPlain(parts[1]) : null;
    if (!from || !to || from.qualifier !== 'exact' || to.qualifier !== 'exact') return null;
    return format(lang, 'date.between', { from: bare(from, lang), to: bare(to, lang) });
  }
  if (first === 'FROM') {
    const parts = splitAt(rest, 'TO');
    const from = readPlain(parts ? parts[0] : rest);
    const to = parts ? readPlain(parts[1]) : null;
    if (!from || from.qualifier !== 'exact') return null;
    if (!parts) return format(lang, 'date.from', { date: bare(from, lang) });
    if (!to || to.qualifier !== 'exact') return null;
    return format(lang, 'date.period', { from: bare(from, lang), to: bare(to, lang) });
  }
  if (first === 'TO') {
    const to = readPlain(rest);
    if (!to || to.qualifier !== 'exact') return null;
    return format(lang, 'date.to', { date: bare(to, lang) });
  }
  const date = readPlain(words);
  return date ? plain(date, lang, mark) : null;
}

/**
 * The date in words; '' when nothing is known. `mark` (the dagger of a
 * death) goes right before the date itself, inside a qualifier's words:
 * "†2000 után", "after †2000". A range or a phrase gets no mark: the label
 * beside it says what the date is.
 */
export function formatDate(date: ApiDate | null | undefined, lang: Lang, mark = ''): string {
  if (!date) return '';
  if (date.y === undefined || date.y === 0) {
    const text = date.text?.trim() ?? '';
    return text === '' ? '' : (readText(text, lang, mark) ?? text);
  }
  return plain(
    { qualifier: date.qualifier ?? 'exact', y: date.y, m: date.m, d: date.d },
    lang,
    mark,
  );
}

/** "09:05" → "9:05": hours without a leading zero, minutes with one. */
function clock(moment: Date): string {
  return `${moment.getHours()}:${String(moment.getMinutes()).padStart(2, '0')}`;
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

/**
 * A moment of the past in the words of the "last change" line, in the
 * browser's own time zone: "ma 10:42", "tegnap 18:05", "2026. december
 * 12. 9:05"; "today 10:42", "yesterday 18:05", "12 December 2026, 9:05".
 * '' for a time that cannot be read.
 */
export function formatMoment(iso: string, lang: Lang, now: Date = new Date()): string {
  const moment = new Date(iso);
  if (Number.isNaN(moment.getTime())) return '';
  const time = clock(moment);
  if (sameDay(moment, now)) return format(lang, 'date.today', { time });
  const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  if (sameDay(moment, yesterday)) return format(lang, 'date.yesterday', { time });
  const day = bare(
    { qualifier: 'exact', y: moment.getFullYear(), m: moment.getMonth() + 1, d: moment.getDate() },
    lang,
  );
  return format(lang, 'date.moment', { date: day, time });
}
