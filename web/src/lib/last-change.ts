// "Utolsó módosítás: Ön, ma 10:42" (so that a change can be found and taken
// back): who changed a person last, and when, in natural words and in the
// browser's own time zone. The undo button stands beside it only when the change is the
// caller's own latest one and may be taken back now (`canUndo`).
import type { LastChange } from './api';
import { formatMoment } from './dates';
import { format, t, type Lang } from './i18n';

/** Who made the change: "Ön" for the caller, the account's name, or what is left of it. */
export function changedBy(change: LastChange, lang: Lang): string {
  if (change.mine) return t(lang, 'person.lastChange.you');
  const name = change.name.trim();
  if (name !== '') return name;
  return t(lang, change.account === 'cli' ? 'person.lastChange.admin' : 'person.lastChange.gone');
}

/** The whole line; '' when the time cannot be read (then nothing is shown). */
export function lastChangeText(change: LastChange, lang: Lang, now: Date = new Date()): string {
  const when = formatMoment(change.time, lang, now);
  if (when === '') return '';
  return format(lang, 'person.lastChange', { who: changedBy(change, lang), when });
}

/** Whether "Visszavonás" belongs beside the line. */
export function offersUndo(change: LastChange): boolean {
  return change.mine && change.canUndo && change.seq > 0;
}
