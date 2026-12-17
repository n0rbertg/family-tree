// Orderings of the whole-tree layout. Every decision of the layout depends on
// the family graph and these tie-breaks only, never on the order in which a
// Map happens to hold its entries, and never on measured widths.

const ZERO = 48;
const NINE = 57;

function isDigit(code: number): boolean {
  return code >= ZERO && code <= NINE;
}

/**
 * Numeric-aware comparison of ids: "I2" before "I10", "F9" before "F10".
 * A total order: ids that differ only in leading zeros are ordered by their
 * plain text.
 */
export function idCmp(a: string, b: string): number {
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    const ca = a.charCodeAt(i);
    const cb = b.charCodeAt(j);
    if (isDigit(ca) && isDigit(cb)) {
      let ie = i;
      while (ie < a.length && isDigit(a.charCodeAt(ie))) ie++;
      let je = j;
      while (je < b.length && isDigit(b.charCodeAt(je))) je++;
      let is = i;
      while (is < ie - 1 && a.charCodeAt(is) === ZERO) is++;
      let js = j;
      while (js < je - 1 && b.charCodeAt(js) === ZERO) js++;
      if (ie - is !== je - js) return ie - is - (je - js);
      for (let k = 0; k < ie - is; k++) {
        const d = a.charCodeAt(is + k) - b.charCodeAt(js + k);
        if (d !== 0) return d;
      }
      i = ie;
      j = je;
      continue;
    }
    if (ca !== cb) return ca - cb;
    i++;
    j++;
  }
  const rest = a.length - i - (b.length - j);
  if (rest !== 0) return rest;
  return a < b ? -1 : a > b ? 1 : 0;
}

/** A year for sorting: unknown years last. */
export function yearKey(year: number | null | undefined): number {
  return year ?? Infinity;
}

/** Ascending, with Infinity equal to Infinity (so that the next key decides). */
export function numCmp(a: number, b: number): number {
  return a < b ? -1 : a > b ? 1 : 0;
}
