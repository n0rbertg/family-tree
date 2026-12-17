// What the person page says beyond the view-model, from `GET /api/people/{id}`.
import type { PersonDetails } from './api';
import { formatDate } from './dates';
import { format, type Lang } from './i18n';

/**
 * A date kept on one line: "1985. augusztus 24." is never broken after
 * "1985.", which a Hungarian reader stumbles over. The line may still break
 * after "Házasságkötés:".
 */
export function unbroken(date: string): string {
  return date.replace(/ /g, '\u00a0');
}

/**
 * "Házasságkötés: 1938. május 4." for each spouse whose marriage has a date,
 * by the spouse's id: the line under their chip. A couple that is not
 * married, or whose marriage has no date, gets none.
 */
export function marriageLines(
  families: PersonDetails['families'],
  lang: Lang,
): ReadonlyMap<string, string> {
  const lines = new Map<string, string>();
  for (const family of families ?? []) {
    if (family.partner === null || !family.married) continue;
    const date = unbroken(formatDate(family.marriage, lang));
    if (date !== '' && !lines.has(family.partner)) {
      lines.set(family.partner, format(lang, 'person.marriage', { date }));
    }
  }
  return lines;
}
