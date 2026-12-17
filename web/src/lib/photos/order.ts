// The order of a person's photos (docs/API.md, "POST
// /api/people/{id}/photos/order"): moved with buttons, one place at a time
// ("Előrébb a sorban" / "Hátrébb a sorban"), never by dragging. The first
// photo is the main one, the one the tree shows.

/**
 * The list with `id` moved one place earlier (-1) or later (+1); null when
 * it cannot move that way (it is first or last already, or not in the list).
 */
export function moved(list: readonly string[], id: string, step: -1 | 1): string[] | null {
  const at = list.indexOf(id);
  const to = at + step;
  if (at < 0 || to < 0 || to >= list.length) return null;
  const next = [...list];
  next[at] = next[to] as string;
  next[to] = id;
  return next;
}

/** The photo before and after `id` in the list, for "Előző fénykép" / "Következő fénykép". */
export function neighbours(
  list: readonly string[],
  id: string,
): { previous: string | null; next: string | null; at: number } {
  const at = list.indexOf(id);
  if (at < 0) return { previous: null, next: null, at };
  return {
    previous: at > 0 ? (list[at - 1] ?? null) : null,
    next: at < list.length - 1 ? (list[at + 1] ?? null) : null,
    at,
  };
}

/** A photo's id, as the server names photos: 64 lower-case hexadecimal digits. */
export function isPhotoId(value: string): boolean {
  return /^[0-9a-f]{64}$/.test(value);
}
