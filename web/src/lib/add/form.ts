// The form "Rokon hozzáadása" as data: what it holds, what it says before
// anything is sent, and the request it becomes (docs/API.md, `POST
// /api/people/{id}/relatives`). The fields and their checks are those of the
// form "Adatok módosítása" (lib/edit/form.ts), fewer of them: name, sex,
// birth, living or deceased with the death.
import type { ApiDate, Facts, RelativeRequest } from '../api';
import {
  cleanName,
  dateInput,
  emptyDate,
  readDate,
  validate,
  type DateInput,
  type FieldErrors,
  type PersonForm,
  type Today,
} from '../edit/form';
import type { Lang } from '../i18n';
import {
  otherParentKey,
  type ChildQuestion,
  type OtherParent,
  type Relation,
  type SingleParentFamily,
} from './relations';

export interface AddFields {
  surname: string;
  given: string;
  sex: 'M' | 'F' | 'U';
  birth: DateInput;
  deceased: boolean;
  death: DateInput;
}

/** Everything a draft keeps: the fields and the answers to the form's questions. */
export interface AddDraft {
  fields: AddFields;
  /** Child: the other parent (a family id or 'unknown'); '' not answered. */
  other: string;
  /** Spouse: the single-parent family joined (an id), 'no', or '' not answered. */
  joins: string;
  /** The surname was typed over: a change of the other parent leaves it alone. */
  surnameTyped: boolean;
}

export function emptyFields(surname: string, sex: AddFields['sex']): AddFields {
  return { surname, given: '', sex, birth: emptyDate(), deceased: false, death: emptyDate() };
}

export function copyDraft(draft: AddDraft): AddDraft {
  return {
    ...draft,
    fields: {
      ...draft.fields,
      birth: { ...draft.fields.birth },
      death: { ...draft.fields.death },
    },
  };
}

export function sameDraft(a: AddDraft, b: AddDraft): boolean {
  return JSON.stringify(normalise(a)) === JSON.stringify(normalise(b));
}

function normalise(draft: AddDraft): unknown {
  const date = (d: DateInput) => [d.year, d.month, d.day, d.qualifier];
  const f = draft.fields;
  return [
    f.surname,
    f.given,
    f.sex,
    date(f.birth),
    f.deceased,
    f.deceased ? date(f.death) : null,
    draft.other,
    draft.joins,
  ];
}

const isText = (value: unknown): value is string => typeof value === 'string';

function isDate(value: unknown): value is DateInput {
  if (typeof value !== 'object' || value === null) return false;
  const d = value as Record<string, unknown>;
  return (
    isText(d.year) &&
    isText(d.month) &&
    isText(d.day) &&
    isText(d.text) &&
    ['exact', 'about', 'before', 'after'].includes(d.qualifier as string)
  );
}

/** Whether a value read back from a draft is a whole draft of this form. */
export function isAddDraft(value: unknown): value is AddDraft {
  if (typeof value !== 'object' || value === null) return false;
  const draft = value as Record<string, unknown>;
  const f = draft.fields as Record<string, unknown> | null;
  return (
    typeof f === 'object' &&
    f !== null &&
    isText(f.surname) &&
    isText(f.given) &&
    (f.sex === 'M' || f.sex === 'F' || f.sex === 'U') &&
    isDate(f.birth) &&
    typeof f.deceased === 'boolean' &&
    isDate(f.death) &&
    isText(draft.other) &&
    isText(draft.joins) &&
    typeof draft.surnameTyped === 'boolean'
  );
}

/** The fields as the edit form's checks read them. */
function asPersonForm(fields: AddFields): PersonForm {
  return {
    surname: fields.surname,
    given: fields.given,
    marriedName: '',
    sex: fields.sex,
    birth: fields.birth,
    birthPlace: '',
    deceased: fields.deceased,
    death: fields.death,
    deathPlace: '',
    note: '',
  };
}

/** What is wrong with the fields of a new person, field by field; {} when they can be sent. */
export function validateFields(fields: AddFields, now: Today, lang: Lang): FieldErrors {
  return validate(asPersonForm(fields), now, lang);
}

/**
 * As validateFields, and a surname that the form filled in by itself is not
 * a name on its own: pressing Mentés at once on the father's form would
 * otherwise add a "Kovács" with nothing else ("Írja be a keresztnevét is").
 * `prefill` is the surname the form filled in, `surnameTyped` whether the
 * family has typed in that box since.
 */
export function validateNew(
  fields: AddFields,
  now: Today,
  lang: Lang,
  prefill: string,
  surnameTyped: boolean,
): FieldErrors {
  const errors = validateFields(fields, now, lang);
  const untouched =
    prefill !== '' && !surnameTyped && cleanName(fields.surname) === cleanName(prefill);
  if (untouched && cleanName(fields.given) === '' && errors.given === undefined) {
    errors.given = { key: 'add.error.needGiven' };
  }
  return errors;
}

/** The year typed for the birth, when it is one (for weighing the suggestions). */
export function typedYear(fields: AddFields): number | null {
  const year = fields.birth.year.trim();
  return /^[0-9]{3,4}$/.test(year) ? Number(year) : null;
}

/** The facts of the new person: only what was filled in. */
export function newFacts(fields: AddFields, now: Today): Facts {
  const facts: Facts = {};
  const given = cleanName(fields.given);
  const surname = cleanName(fields.surname);
  if (given !== '') facts.given = given;
  if (surname !== '') facts.surname = surname;
  if (fields.sex !== 'U') facts.sex = fields.sex;
  const birth = readDate(fields.birth, now);
  if ('date' in birth && birth.date.y !== undefined) facts.birth = birth.date;
  if (fields.deceased) {
    facts.deceased = true;
    const death = readDate(fields.death, now);
    if ('date' in death && death.date.y !== undefined) facts.death = death.date;
  }
  return facts;
}

/** The body of `POST /api/people/{id}/relatives`. */
export type AddRequest = RelativeRequest;

/**
 * The request: a new person or an existing one (`existing`), and for a
 * child the other parent (`family`, or `otherParentUnknown`), for a spouse
 * the family joined when the answer to "Ő … szülője is?" was yes.
 */
export function addRequest(
  rev: number,
  relation: Relation,
  who: { facts: Facts } | { existing: string },
  answers: { other?: OtherParent | null; joins?: string },
): AddRequest {
  const request: AddRequest = { rev, relation };
  if ('existing' in who) request.existing = who.existing;
  else request.new = who.facts;
  if (relation === 'child' && answers.other) {
    if (answers.other.kind === 'family') request.family = answers.other.familyId;
    else if (answers.other.kind === 'person') request.otherParent = answers.other.personId;
    else request.otherParentUnknown = true;
  }
  if (relation === 'spouse' && answers.joins && answers.joins !== 'no') {
    request.family = answers.joins;
  }
  return request;
}

const isSex = (value: unknown): value is 'M' | 'F' | 'U' =>
  value === 'M' || value === 'F' || value === 'U';

function isApiDate(value: unknown): value is ApiDate {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const d = value as Record<string, unknown>;
  const whole = (n: unknown) => n === undefined || (typeof n === 'number' && Number.isInteger(n));
  return (
    whole(d.y) &&
    whole(d.m) &&
    whole(d.d) &&
    (d.text === undefined || isText(d.text)) &&
    (d.qualifier === undefined ||
      ['exact', 'about', 'before', 'after'].includes(d.qualifier as string))
  );
}

function isNewFacts(value: unknown): value is Facts {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const f = value as Record<string, unknown>;
  const name = (n: unknown) => n === undefined || isText(n);
  return (
    name(f.given) &&
    name(f.surname) &&
    ((isText(f.given) && f.given !== '') || (isText(f.surname) && f.surname !== '')) &&
    (f.sex === undefined || isSex(f.sex)) &&
    (f.birth === undefined || isApiDate(f.birth)) &&
    (f.death === undefined || isApiDate(f.death)) &&
    (f.deceased === undefined || typeof f.deceased === 'boolean')
  );
}

/**
 * Whether a body kept in this browser (lib/change.svelte.ts, `resume`) is a
 * request this form for `relation` sends: a new person with a name, or
 * somebody of the tree, and the answers in their own shape. Anything else
 * (from an older version of the app, or changed by hand) cannot be shown
 * nor sent again as the form's own.
 */
export function isAddBody(relation: Relation): (body: unknown) => body is AddRequest {
  return (body: unknown): body is AddRequest => {
    if (typeof body !== 'object' || body === null || Array.isArray(body)) return false;
    const b = body as Record<string, unknown>;
    const fresh = b.new !== undefined;
    const existing = b.existing !== undefined;
    return (
      b.relation === relation &&
      fresh !== existing &&
      (!fresh || isNewFacts(b.new)) &&
      (!existing || (isText(b.existing) && b.existing !== '')) &&
      (b.family === undefined || isText(b.family)) &&
      (b.otherParent === undefined || isText(b.otherParent)) &&
      (b.otherParentUnknown === undefined || b.otherParentUnknown === true)
    );
  };
}

/**
 * The form as it was when `body` was sent (the fields of the new person and
 * the answers), so that a press kept from before shows what it sends; what
 * the body does not say comes from `base`. The surname counts as typed: it
 * is what was sent, not a suggestion of the form.
 */
export function draftFromRequest(body: AddRequest, base: AddDraft): AddDraft {
  const facts = body.new;
  const fields: AddFields =
    facts === undefined
      ? { ...base.fields, birth: { ...base.fields.birth }, death: { ...base.fields.death } }
      : {
          surname: facts.surname ?? '',
          given: facts.given ?? '',
          sex: facts.sex ?? 'U',
          birth: dateInput(facts.birth),
          deceased: facts.deceased === true,
          death: dateInput(facts.death),
        };
  let other = base.other;
  let joins = base.joins;
  if (body.relation === 'child') {
    if (body.otherParent !== undefined)
      other = otherParentKey({ kind: 'person', personId: body.otherParent });
    else if (body.otherParentUnknown === true) other = otherParentKey({ kind: 'unknown' });
    else if (body.family !== undefined)
      other = otherParentKey({ kind: 'family', familyId: body.family });
  }
  if (body.relation === 'spouse') joins = body.family ?? (joins === '' ? '' : 'no');
  return { fields, other, joins, surnameTyped: facts !== undefined || base.surnameTyped };
}

/** What the form still needs an answer to, besides the fields. */
export interface Questions {
  /** Child: "Ki a másik szülő?" is open (several families, nothing chosen). */
  other: boolean;
  /** Spouse: "Ő … szülője is?" is open. */
  joins: boolean;
}

export function openQuestions(
  relation: Relation,
  draft: AddDraft,
  child: ChildQuestion | null,
  single: readonly SingleParentFamily[],
): Questions {
  const other =
    relation === 'child' &&
    child !== null &&
    !draft.other.startsWith('person:') &&
    !child.choices.some((choice) => otherParentKey(choice.value) === draft.other);
  const joins =
    relation === 'spouse' &&
    single.length > 0 &&
    draft.joins !== 'no' &&
    !single.some((family) => family.familyId === draft.joins);
  return { other, joins };
}

/** A date for the API from the boxes, or null when they say nothing / something wrong. */
export function dateOrNull(input: DateInput, now: Today): ApiDate | null {
  const read = readDate(input, now);
  return 'date' in read && read.date.y !== undefined ? read.date : null;
}
