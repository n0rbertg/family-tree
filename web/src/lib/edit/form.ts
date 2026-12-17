// The form "Adatok módosítása" as data: what the fields hold, how a
// person's facts become fields and the fields facts again, and what the
// form says before anything is sent (docs/API.md, "Dates and facts"). No
// Svelte here, so that all of it is tested on its own (form.test.ts).
//
// The server checks everything again and decides; these checks are there so
// that the family reads what is wrong next to the field, in words, before
// pressing Mentés, and never meets a refusal the page could have foreseen.
// They follow the server's own rules (internal/tree/facts.go): the same
// limits counted the same way, the same impossible dates, the same "death
// before birth".
import type { ApiDate, Facts, PersonDetails } from '../api';
import { formatDate } from '../dates';
import { format, t, type Lang, type MessageKey } from '../i18n';
import { listWords } from '../add/words';

export type Qualifier = 'exact' | 'about' | 'before' | 'after';
export const QUALIFIERS: readonly Qualifier[] = ['exact', 'about', 'before', 'after'];

/** A date as typed: three boxes and how sure it is. */
export interface DateInput {
  year: string;
  /** '' (not known) or '1' … '12'. */
  month: string;
  day: string;
  qualifier: Qualifier;
  /**
   * A date another program wrote in a form this site does not edit ("BET
   * 1900 AND 1905"): kept as it is while the boxes are empty, replaced by
   * what is typed into them. '' for none.
   */
  text: string;
}

/** What the form holds. Every text as typed; nothing is trimmed until it is sent. */
export interface PersonForm {
  surname: string;
  given: string;
  marriedName: string;
  sex: 'M' | 'F' | 'U';
  birth: DateInput;
  birthPlace: string;
  deceased: boolean;
  death: DateInput;
  deathPlace: string;
  note: string;
}

/** The fields a message can stand beside; `name` is given name and surname together. */
export type FieldName =
  | 'surname'
  | 'given'
  | 'name'
  | 'marriedName'
  | 'sex'
  | 'birth'
  | 'death'
  | 'birthPlace'
  | 'deathPlace'
  | 'note';

export const FIELD_NAMES: readonly FieldName[] = [
  'surname',
  'given',
  'name',
  'marriedName',
  'sex',
  'birth',
  'death',
  'birthPlace',
  'deathPlace',
  'note',
];

export function isFieldName(value: unknown): value is FieldName {
  return typeof value === 'string' && (FIELD_NAMES as readonly string[]).includes(value);
}

/** A message for a field: its catalogue key and the values it takes. */
export interface FieldMessage {
  key: MessageKey;
  values?: Record<string, string | number>;
}

export type FieldErrors = Partial<Record<FieldName, FieldMessage>>;

/** The server's limits (internal/tree/facts.go), in characters. */
export const MAX_NAME = 60;
export const MAX_MARRIED_NAME = 120;
export const MAX_PLACE = 120;
export const MAX_NOTE = 32_768;
/** Room on one GEDCOM line, in bytes (an @ counts twice): a married name, a place. */
const MAX_LINE_BYTES = 240;
/** Room for given name and surname together on the NAME line ("given /surname/"). */
const MAX_NAME_BYTES = MAX_LINE_BYTES - 3;

const encoder = new TextEncoder();

/** Removes control characters (as the server does), keeping line breaks and tabs. */
function withoutControls(text: string): string {
  let out = '';
  for (const char of text) {
    const code = char.codePointAt(0) ?? 0;
    if ((code < 0x20 && char !== '\n' && char !== '\t') || code === 0x7f) continue;
    out += char;
  }
  return out;
}

/** Characters as the server counts them (code points, after its own cleaning). */
export function characters(text: string): number {
  return [...text].length;
}

function lineBytes(text: string): number {
  return encoder.encode(text).length + (text.match(/@/g)?.length ?? 0);
}

/** A part of a name as the server stores it: no control characters, a slash is a space, blanks squeezed. */
export function cleanName(text: string): string {
  return withoutControls(text).replace(/\//g, ' ').split(/\s+/u).filter(Boolean).join(' ');
}

/**
 * Whether any of these name parts holds a "/": the server keeps it as a space
 * (GEDCOM marks the surname with slashes), so the form says so under the box.
 */
export function hasSlash(...parts: string[]): boolean {
  return parts.some((part) => part.includes('/'));
}

/** A one-line text (a place) as the server stores it. */
export function cleanLine(text: string): string {
  return withoutControls(text.replace(/[\r\n\t]+/g, ' ')).trim();
}

/** A note as the server compares it: its own line breaks, no blanks around it. */
export function cleanNote(text: string): string {
  return withoutControls(text.replace(/\r\n?/g, '\n')).trim();
}

export function emptyDate(): DateInput {
  return { year: '', month: '', day: '', qualifier: 'exact', text: '' };
}

/** The boxes for a date of the API. */
export function dateInput(date: ApiDate | null | undefined): DateInput {
  if (!date) return emptyDate();
  if (date.y === undefined || date.y === 0) {
    return { ...emptyDate(), text: date.text?.trim() ?? '' };
  }
  return {
    year: String(date.y),
    month: date.m ? String(date.m) : '',
    day: date.d ? String(date.d) : '',
    qualifier: date.qualifier ?? 'exact',
    text: '',
  };
}

/**
 * The form for a person as `GET /api/people/{id}` gives them. `deceased`
 * may be said by the tree as well (born more than 110 years ago): then the
 * form starts at "Elhunyt", which is what the family sees everywhere else.
 */
export function formFromPerson(person: PersonDetails['person'], deceased = false): PersonForm {
  return {
    surname: person.surname,
    given: person.given,
    marriedName: person.marriedName,
    sex: person.sex === 'M' || person.sex === 'F' ? person.sex : 'U',
    birth: dateInput(person.birth),
    birthPlace: person.birthPlace,
    deceased: person.deceased || deceased,
    death: dateInput(person.death),
    deathPlace: person.deathPlace,
    note: person.note,
  };
}

/** A deep copy (the form is changed in place by the page). */
export function copyForm(form: PersonForm): PersonForm {
  return { ...form, birth: { ...form.birth }, death: { ...form.death } };
}

/** Today, for "this date has not come yet". */
export interface Today {
  y: number;
  m: number;
  d: number;
}

export function today(now: Date = new Date()): Today {
  return { y: now.getFullYear(), m: now.getMonth() + 1, d: now.getDate() };
}

function daysIn(year: number, month: number): number {
  return new Date(Date.UTC(year, month, 0)).getUTCDate();
}

const digits = (text: string): boolean => /^[0-9]+$/.test(text);

/** The date the boxes stand for, or what is wrong with them. */
export type ReadDate = { date: ApiDate } | { error: FieldMessage };

export function readDate(input: DateInput, now: Today, lang: Lang = 'hu'): ReadDate {
  const year = input.year.trim();
  const month = input.month.trim();
  const day = input.day.trim();
  if (year === '' && month === '' && day === '') {
    return { date: input.text.trim() === '' ? {} : { text: input.text.trim() } };
  }
  if (year === '') return { error: { key: 'edit.error.needYear' } };
  if (!digits(year) || year.length > 4 || Number(year) < 1) {
    return { error: { key: 'edit.error.badYear' } };
  }
  const y = Number(year);
  const date: ApiDate = { qualifier: input.qualifier, y };
  if (month !== '') {
    const m = Number(month);
    if (!Number.isInteger(m) || m < 1 || m > 12) return { error: { key: 'edit.error.badDate' } };
    date.m = m;
  }
  if (day !== '') {
    if (date.m === undefined) return { error: { key: 'edit.error.needMonth' } };
    if (!digits(day) || Number(day) < 1 || Number(day) > 31) {
      return { error: { key: 'edit.error.badDay' } };
    }
    const d = Number(day);
    if (d > daysIn(y, date.m)) {
      return {
        error: {
          key: 'edit.error.noSuchDay',
          values: { date: formatDate({ y, m: date.m, d }, lang) },
        },
      };
    }
    date.d = d;
  }
  const later =
    y > now.y ||
    (y === now.y && date.m !== undefined && date.m > now.m) ||
    (y === now.y && date.m === now.m && date.d !== undefined && date.d > now.d);
  if (later && input.qualifier !== 'before') return { error: { key: 'edit.error.future' } };
  return { date };
}

/** "Kovács István" / "István Kovács": the name as the site will show it. */
export function previewName(form: Pick<PersonForm, 'surname' | 'given'>, lang: Lang): string {
  const surname = cleanName(form.surname);
  const given = cleanName(form.given);
  return (lang === 'hu' ? [surname, given] : [given, surname]).filter(Boolean).join(' ');
}

function tooLong(text: string, max: number): FieldMessage | undefined {
  const count = characters(text);
  return count > max ? { key: 'edit.error.tooLong', values: { max, count } } : undefined;
}

/** Whether date `a` is surely earlier than `b`, by what both of them say. */
function earlier(a: ApiDate, b: ApiDate): boolean {
  if (a.y === undefined || b.y === undefined) return false;
  if (a.y !== b.y) return a.y < b.y;
  if (a.m === undefined || b.m === undefined) return false;
  if (a.m !== b.m) return a.m < b.m;
  if (a.d === undefined || b.d === undefined) return false;
  return a.d < b.d;
}

/** What is wrong with the form, field by field; {} when it can be sent. */
export function validate(form: PersonForm, now: Today, lang: Lang = 'hu'): FieldErrors {
  const errors: FieldErrors = {};
  const given = cleanName(form.given);
  const surname = cleanName(form.surname);
  const givenLong = tooLong(given, MAX_NAME);
  const surnameLong = tooLong(surname, MAX_NAME);
  if (givenLong) errors.given = givenLong;
  if (surnameLong) errors.surname = surnameLong;
  if (given === '' && surname === '') errors.name = { key: 'edit.error.needName' };
  else if (!givenLong && !surnameLong && lineBytes(given) + lineBytes(surname) > MAX_NAME_BYTES) {
    errors.name = { key: 'edit.error.nameTooLong' };
  }
  const married = cleanName(form.marriedName);
  const marriedLong =
    tooLong(married, MAX_MARRIED_NAME) ??
    (lineBytes(married) > MAX_LINE_BYTES ? { key: 'edit.error.lineTooLong' } : undefined);
  if (marriedLong) errors.marriedName = marriedLong;
  const place = (text: string): FieldMessage | undefined => {
    const clean = cleanLine(text);
    return (
      tooLong(clean, MAX_PLACE) ??
      (lineBytes(clean) > MAX_LINE_BYTES ? { key: 'edit.error.lineTooLong' } : undefined)
    );
  };
  const birthPlace = place(form.birthPlace);
  if (birthPlace) errors.birthPlace = birthPlace;
  const note = tooLong(cleanNote(form.note), MAX_NOTE);
  if (note) errors.note = note;

  const birth = readDate(form.birth, now, lang);
  if ('error' in birth) errors.birth = birth.error;
  if (form.deceased) {
    const deathPlace = place(form.deathPlace);
    if (deathPlace) errors.deathPlace = deathPlace;
    const death = readDate(form.death, now, lang);
    if ('error' in death) errors.death = death.error;
    else if ('date' in birth) {
      // The server's rule: an exact or "after" birth, an exact or "before"
      // death, and the death earlier: a typing error (1964 for 1946).
      const b = birth.date;
      const d = death.date;
      const firm = (q: ApiDate['qualifier'], other: Qualifier) =>
        q === undefined || q === 'exact' || q === other;
      if (firm(b.qualifier, 'after') && firm(d.qualifier, 'before') && earlier(d, b)) {
        errors.death = { key: 'edit.error.deathBeforeBirth' };
      }
    }
  }
  return errors;
}

const sameDate = (a: ApiDate, b: ApiDate): boolean =>
  (a.text ?? '') === (b.text ?? '') &&
  (a.y ?? 0) === (b.y ?? 0) &&
  (a.m ?? 0) === (b.m ?? 0) &&
  (a.d ?? 0) === (b.d ?? 0) &&
  (a.y === undefined || (a.qualifier ?? 'exact') === (b.qualifier ?? 'exact'));

function dateOf(input: DateInput, now: Today): ApiDate | null {
  const read = readDate(input, now);
  return 'date' in read ? read.date : null;
}

/**
 * What to send: only the fields whose value differs from `base` (the person
 * as the form was read), so that an edit changes only what the family
 * changed. A date another program wrote is sent back only when it was
 * replaced. {} when nothing differs.
 */
export function factsToSend(form: PersonForm, base: PersonForm, now: Today): Facts {
  const facts: Facts = {};
  if (cleanName(form.given) !== cleanName(base.given)) facts.given = cleanName(form.given);
  if (cleanName(form.surname) !== cleanName(base.surname)) facts.surname = cleanName(form.surname);
  if (cleanName(form.marriedName) !== cleanName(base.marriedName)) {
    facts.marriedName = cleanName(form.marriedName);
  }
  if (form.sex !== base.sex) facts.sex = form.sex;
  const birth = dateOf(form.birth, now);
  const baseBirth = dateOf(base.birth, now);
  if (birth !== null && (baseBirth === null || !sameDate(birth, baseBirth))) facts.birth = birth;
  if (cleanLine(form.birthPlace) !== cleanLine(base.birthPlace)) {
    facts.birthPlace = cleanLine(form.birthPlace);
  }
  if (form.deceased !== base.deceased) facts.deceased = form.deceased;
  if (form.deceased) {
    const death = dateOf(form.death, now);
    const baseDeath = base.deceased ? dateOf(base.death, now) : {};
    if (death !== null && (baseDeath === null || !sameDate(death, baseDeath))) facts.death = death;
    const place = cleanLine(form.deathPlace);
    if (place !== (base.deceased ? cleanLine(base.deathPlace) : '')) facts.deathPlace = place;
  }
  if (cleanNote(form.note) !== cleanNote(base.note)) facts.note = cleanNote(form.note);
  return facts;
}

/** Whether two forms say the same (what the server would store from them). */
export function sameForm(a: PersonForm, b: PersonForm, now: Today): boolean {
  return Object.keys(factsToSend(a, b, now)).length === 0;
}

function composed(form: PersonForm): PersonForm {
  const nfc = (text: string) => text.normalize('NFC');
  return {
    ...form,
    surname: nfc(form.surname),
    given: nfc(form.given),
    marriedName: nfc(form.marriedName),
    birth: { ...form.birth, text: nfc(form.birth.text) },
    birthPlace: nfc(form.birthPlace),
    death: { ...form.death, text: nfc(form.death.text) },
    deathPlace: nfc(form.deathPlace),
    note: nfc(form.note),
  };
}

/**
 * Whether the person as stored (`stored`) is what saving `typed` makes:
 * the same after the server's own tidying (blanks, line breaks, accents
 * written as one character). A save whose answer was lost and that was
 * made looks so after a reload, also when what was typed had a trailing
 * blank. A form with a mistake in it was never sent, and is never so.
 */
export function savedAlready(typed: PersonForm, stored: PersonForm, now: Today): boolean {
  if (Object.keys(validate(typed, now)).length > 0) return false;
  return sameForm(composed(typed), composed(stored), now);
}

/** The labels of the parts that differ between two states of a person: "what changed meanwhile". */
export function changedParts(before: PersonForm, after: PersonForm, now: Today): FieldName[] {
  const facts = factsToSend(after, before, now);
  const parts: FieldName[] = [];
  if ('surname' in facts) parts.push('surname');
  if ('given' in facts) parts.push('given');
  if ('marriedName' in facts) parts.push('marriedName');
  if ('sex' in facts) parts.push('sex');
  if ('birth' in facts) parts.push('birth');
  if ('birthPlace' in facts) parts.push('birthPlace');
  if ('deceased' in facts || 'death' in facts) parts.push('death');
  if ('deathPlace' in facts && !parts.includes('death')) parts.push('deathPlace');
  if ('note' in facts) parts.push('note');
  return parts;
}

/** The catalogue key of each part's name inside a sentence ("ezek változtak: születés, megjegyzés"). */
export const PART_LABELS: Record<FieldName, MessageKey> = {
  surname: 'edit.part.surname',
  given: 'edit.part.given',
  name: 'edit.part.name',
  marriedName: 'edit.part.marriedName',
  sex: 'edit.part.sex',
  birth: 'edit.part.birth',
  death: 'edit.part.death',
  birthPlace: 'edit.part.birthPlace',
  deathPlace: 'edit.part.deathPlace',
  note: 'edit.part.note',
};

/**
 * What somebody else changed for this person while the form was open (409):
 * the parts that differ between the person as the form was read (`base`)
 * and as they are now (`fresh`), leaving out those where what is stored now
 * is exactly what the family typed (their own change, whose answer may have
 * been lost: it is not "somebody else's").
 */
export function changedByOthers(
  base: PersonForm,
  fresh: PersonForm,
  typed: PersonForm,
  now: Today,
): FieldName[] {
  const differsFromTyped = new Set(changedParts(fresh, typed, now));
  return changedParts(base, fresh, now).filter((part) => differsFromTyped.has(part));
}

/** "Ennél a személynél azóta ez változott: születés." / "… ezek változtak: születés és megjegyzés." */
export function staleSentence(parts: readonly FieldName[], lang: Lang): string {
  if (parts.length === 0) return t(lang, 'edit.stale.none');
  const words = parts.map((part) => t(lang, PART_LABELS[part]));
  return format(lang, parts.length === 1 ? 'edit.stale.parts.one' : 'edit.stale.parts', {
    parts: listWords(words, lang),
  });
}

/** Whether two forms hold exactly the same, as typed (the form is "changed" when not). */
export function formsEqual(a: PersonForm, b: PersonForm): boolean {
  return JSON.stringify(normalise(a)) === JSON.stringify(normalise(b));
}

function normalise(form: PersonForm): PersonForm {
  return {
    surname: form.surname,
    given: form.given,
    marriedName: form.marriedName,
    sex: form.sex,
    birth: { ...pickDate(form.birth) },
    birthPlace: form.birthPlace,
    deceased: form.deceased,
    death: { ...pickDate(form.death) },
    deathPlace: form.deathPlace,
    note: form.note,
  };
}

function pickDate(date: DateInput): DateInput {
  return {
    year: date.year,
    month: date.month,
    day: date.day,
    qualifier: date.qualifier,
    text: date.text,
  };
}

const PARTS = [
  'surname',
  'given',
  'marriedName',
  'sex',
  'birth',
  'birthPlace',
  'deceased',
  'death',
  'deathPlace',
  'note',
] as const satisfies readonly (keyof PersonForm)[];

/**
 * The form on top of a newer state of the person: what the family changed
 * stays as they typed it, every part they left alone takes the newer value.
 * So that "repeat" after somebody else's change (409) never writes back the
 * old value of a part the other person changed meanwhile.
 */
export function rebase(form: PersonForm, oldBase: PersonForm, newBase: PersonForm): PersonForm {
  const next = copyForm(form);
  const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
  const target = next as unknown as Record<string, unknown>;
  const source = newBase as unknown as Record<string, unknown>;
  const was = normalise(oldBase) as unknown as Record<string, unknown>;
  const now = normalise(form) as unknown as Record<string, unknown>;
  for (const part of PARTS) {
    if (same(now[part], was[part])) {
      const value = source[part];
      target[part] = typeof value === 'object' && value !== null ? { ...value } : value;
    }
  }
  return next;
}

const isText = (value: unknown): value is string => typeof value === 'string';

function isDateInput(value: unknown): value is DateInput {
  if (typeof value !== 'object' || value === null) return false;
  const date = value as Record<string, unknown>;
  return (
    isText(date.year) &&
    isText(date.month) &&
    isText(date.day) &&
    isText(date.text) &&
    (QUALIFIERS as readonly unknown[]).includes(date.qualifier)
  );
}

/** Whether a value read back from a draft is a whole form (an older page may have kept another shape). */
export function isPersonForm(value: unknown): value is PersonForm {
  if (typeof value !== 'object' || value === null) return false;
  const form = value as Record<string, unknown>;
  return (
    isText(form.surname) &&
    isText(form.given) &&
    isText(form.marriedName) &&
    (form.sex === 'M' || form.sex === 'F' || form.sex === 'U') &&
    isDateInput(form.birth) &&
    isText(form.birthPlace) &&
    typeof form.deceased === 'boolean' &&
    isDateInput(form.death) &&
    isText(form.deathPlace) &&
    isText(form.note)
  );
}
