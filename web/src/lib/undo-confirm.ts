// What "Igen, visszavonom" will do, in plain words, before anything is sent
// (a press of "Visszavonás" by mistake is easy, and an undo cannot itself be
// undone: docs/API.md, POST /api/undo). The question is built from
// what the page knows:
//
//   - the "Mentve" bar knows the change it saved (Saved: kind and name, and
//     for a relationship removed or a marriage set, `facts`: who and which
//     family, as the screen had them before the change);
//   - the "Utolsó módosítás" line knows the operation and its subject from
//     the API (lastChange.op and lastChange.subject: whom the change added,
//     linked, edited, unlinked or deleted, whether it added them, the family
//     a link came out of as it was); when the bar holds the very same
//     change, its words are used, as they are said from where it was made.
//
// Every sentence names who goes, who comes back and who stays, with no
// condition the reader would have to check. Names stand in the dictionary
// form, with no suffix glued to them, set apart for the bidirectional
// algorithm (a name may carry direction marks or another script, and must
// not reorder the sentence around it). The closing sentence says what doing the
// change again would take, which differs by kind: typing it in again, making
// the link again, removing the relationship again, deleting again.
import { listWords } from './add/words';
import type { ChangeSubject, LastChange } from './api';
import type { Saved, SavedKind } from './change.svelte';
import { format, t, type Lang, type MessageKey } from './i18n';
import { isolate, nameParts } from './tree/names';

/** What a change was, as far as the question needs to know. */
export type UndoWhat =
  | SavedKind
  /** `name` was added to the tree beside `others` (who stay): `name` goes. */
  | 'addedTo'
  /** A new relative of `name` was added, whom the page cannot name: they go. */
  | 'addedUnnamed'
  /** `name`, already in the tree, was linked with `others`: the link goes, both stay. */
  | 'linkedTo'
  /** A relationship was removed; undoing it brings it back: `name` is again the child of `others`, */
  | 'childBack'
  /** … the spouse of `others`, */
  | 'partnerBack'
  /** … the brother or sister of `others` (a family without parents). */
  | 'siblingBack'
  /** The marriage of `name` and `others` was set. */
  | 'marriage'
  /** A relative of `name` was deleted, whose name the page does not know. */
  | 'deletedUnnamed'
  | 'photoAdded'
  | 'photoRemoved'
  | 'photoMain'
  | 'photoOrder'
  /** Anything else: said in general words. */
  | 'other';

export interface UndoSubject {
  what: UndoWhat;
  /** The person it is about; '' when the page does not know. */
  name: string;
  /** The other people the sentence names (addedTo, linkedTo, …Back, marriage). */
  others?: string[] | undefined;
}

/** A change in ids, as the server's lastChange has it, or as the screen that made it knows it. */
export interface ChangeFacts {
  op: string;
  subject?: ChangeSubject | undefined;
}

/** The name of a person of the tree as the page shows it, in the interface's order; null: not in the tree. */
export type NameOf = (id: string) => string | null;

const KEYS: Record<UndoWhat, MessageKey> = {
  saved: 'undo.confirm.edited',
  relations: 'undo.confirm.relations',
  deleted: 'undo.confirm.deleted',
  deletedUnnamed: 'undo.confirm.deletedUnnamed',
  added: 'undo.confirm.added',
  addedTo: 'undo.confirm.addedTo',
  addedUnnamed: 'undo.confirm.addedUnnamed',
  linked: 'undo.confirm.linked',
  linkedTo: 'undo.confirm.linkedTo',
  childBack: 'undo.confirm.childBack',
  partnerBack: 'undo.confirm.partnerBack',
  siblingBack: 'undo.confirm.siblingBack',
  marriage: 'undo.confirm.marriage',
  photoAdded: 'undo.confirm.photoAdded',
  photoRemoved: 'undo.confirm.photoRemoved',
  photoMain: 'undo.confirm.photoMain',
  photoOrder: 'undo.confirm.photoOrder',
  // The bar of a photo screen without the operation (lib/change.svelte.ts
  // SavedKind): 'photo' is always one photo added; 'photos' a new main
  // photo or a new order, said together.
  photo: 'undo.confirm.photoAdded',
  photos: 'undo.confirm.photos',
  other: 'undo.confirm.other',
};

/** What doing the change again would take, by kind. */
const AFTER: Record<UndoWhat, MessageKey> = {
  saved: 'undo.confirm.after',
  added: 'undo.confirm.after',
  addedTo: 'undo.confirm.after',
  addedUnnamed: 'undo.confirm.after',
  marriage: 'undo.confirm.after',
  linked: 'undo.confirm.after.linked',
  linkedTo: 'undo.confirm.after.linked',
  childBack: 'undo.confirm.after.removed',
  partnerBack: 'undo.confirm.after.removed',
  siblingBack: 'undo.confirm.after.removed',
  deleted: 'undo.confirm.after.deleted',
  deletedUnnamed: 'undo.confirm.after.deleted',
  photoAdded: 'undo.confirm.after.photoAdded',
  photoRemoved: 'undo.confirm.after.photoRemoved',
  photoMain: 'undo.confirm.after.photoSet',
  photoOrder: 'undo.confirm.after.photoSet',
  photo: 'undo.confirm.after.photoAdded',
  photos: 'undo.confirm.after.photoSet',
  relations: 'undo.confirm.after.other',
  other: 'undo.confirm.after.other',
};

const ADDING = new Set(['add-person', 'add-parent', 'add-spouse', 'add-child', 'add-sibling']);

/** Whose line it is: the person (null for the bar) and their name. */
interface Owner {
  id: string | null;
  name: string;
}

const known = (ids: readonly string[], except: string, nameOf: NameOf): string[] =>
  ids.flatMap((id) => {
    if (id === except) return [];
    const name = nameOf(id);
    return name === null ? [] : [name];
  });

/** The subject of a change from its facts, said for the line of `owner`. */
export function subjectOfFacts(
  facts: ChangeFacts,
  owner: Owner,
  nameOf: NameOf,
  lang: Lang,
): UndoSubject {
  const subject = facts.subject;
  const person = subject?.person ?? '';
  const fallback = (what: UndoWhat): UndoSubject => ({ what, name: owner.name });
  if (ADDING.has(facts.op)) {
    const created = subject?.created === true;
    if (person === '' || person === owner.id) return fallback(created ? 'added' : 'linked');
    const name = nameOf(person);
    if (name === null) return fallback(created ? 'addedUnnamed' : 'linked');
    if (owner.id === null || owner.name === '') return { what: created ? 'added' : 'linked', name };
    return { what: created ? 'addedTo' : 'linkedTo', name, others: [owner.name] };
  }
  switch (facts.op) {
    case 'edit-person':
      return { what: 'saved', name: (person !== '' && nameOf(person)) || owner.name };
    case 'delete-person': {
      const name = nameParts(subject?.given ?? '', subject?.surname ?? '', lang).join(' ');
      return name === '' ? fallback('deletedUnnamed') : { what: 'deleted', name };
    }
    case 'remove-relationship': {
      const family = subject?.family;
      const name = person === '' ? null : nameOf(person);
      if (!family || name === null) return fallback('relations');
      if (family.partners.includes(person)) {
        const others = known(family.partners, person, nameOf);
        return others.length > 0 ? { what: 'partnerBack', name, others } : fallback('relations');
      }
      if (family.children.includes(person)) {
        const parents = known(family.partners, person, nameOf);
        if (parents.length > 0) return { what: 'childBack', name, others: parents };
        const siblings = known(family.children, person, nameOf);
        if (siblings.length > 0) return { what: 'siblingBack', name, others: siblings };
      }
      return fallback('relations');
    }
    case 'set-marriage': {
      const [a, b] = known(subject?.family?.partners ?? [], '', nameOf);
      return a !== undefined && b !== undefined
        ? { what: 'marriage', name: a, others: [b] }
        : fallback('relations');
    }
    case 'add-photo':
      return fallback('photoAdded');
    case 'remove-photo':
      return fallback('photoRemoved');
    case 'set-main-photo':
      return fallback('photoMain');
    case 'order-photos':
      return fallback('photoOrder');
    default:
      return fallback('other');
  }
}

/** The change saved on this page, as the bar has it. */
export function subjectOfSaved(
  saved: Pick<Saved, 'kind' | 'name' | 'facts'>,
  nameOf: NameOf,
  lang: Lang,
): UndoSubject {
  if (saved.facts) return subjectOfFacts(saved.facts, { id: null, name: saved.name }, nameOf, lang);
  return { what: saved.kind, name: saved.name };
}

/**
 * The change of the "Utolsó módosítás" line of the person `owner`.
 * `saved` is the bar's change: when it is the same one, the bar's words
 * are used.
 */
export function subjectOfLastChange(
  change: Pick<LastChange, 'seq' | 'op' | 'subject'>,
  owner: Owner & { id: string },
  nameOf: NameOf,
  lang: Lang,
  saved?: Pick<Saved, 'seq' | 'kind' | 'name' | 'line' | 'facts'> | null,
): UndoSubject {
  if (saved && !saved.line && saved.seq === change.seq && saved.name !== '') {
    return subjectOfSaved(saved, nameOf, lang);
  }
  return subjectOfFacts({ op: change.op ?? '', subject: change.subject }, owner, nameOf, lang);
}

export interface UndoQuestion {
  /** The question, also the dialog's name: "Biztosan visszavonja?". */
  title: string;
  /** What will be taken back. */
  what: string;
  /** That an undo cannot itself be undone, and what doing the change again would take. */
  after: string;
}

/** The words of the confirmation. */
export function undoQuestion(subject: UndoSubject, lang: Lang): UndoQuestion {
  const name = subject.name.trim();
  const others = (subject.others ?? []).map((other) => other.trim()).filter((o) => o !== '');
  return {
    title: t(lang, 'undo.confirm.title'),
    what:
      name === ''
        ? t(lang, 'undo.confirm.unnamed')
        : format(lang, KEYS[subject.what], {
            name: isolate(name),
            other: listWords(others.map(isolate), lang),
          }),
    after: t(lang, name === '' ? 'undo.confirm.after.other' : AFTER[subject.what]),
  };
}

/**
 * The question as the buttons get it from the page (one dialog for the
 * whole site, components/ConfirmUndo.svelte): true once the user said yes.
 */
export type AskUndo = (about: UndoSubject, from: HTMLElement | null) => Promise<boolean>;
