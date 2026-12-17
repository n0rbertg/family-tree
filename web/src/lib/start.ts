// "Start with yourself": reading the year of birth as it was typed.

/**
 * The year of birth from the form's field: 0 when it was left empty, the
 * year when it is four digits and not in the future, null when it is
 * neither (the form then says how to write it).
 */
export function birthYear(
  typed: string,
  thisYear: number = new Date().getFullYear(),
): number | null {
  const text = typed.trim();
  if (text === '') return 0;
  if (!/^[0-9]{4}$/.test(text)) return null;
  const year = Number(text);
  return year >= 1000 && year <= thisYear ? year : null;
}
