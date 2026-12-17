// Where a long name may break at the end of a line: at the syllables of
// Hungarian, with a visible hyphen, never inside a syllable. A browser
// cannot be relied on for this (`hyphens: auto` needs a Hungarian
// dictionary, which most devices do not have), so the possible breaks are
// written into the text as soft hyphens (U+00AD): invisible unless the line
// breaks there, where the browser shows a "-".
//
// The rule is the one of the Hungarian spelling rules (elválasztás, by
// pronunciation): every syllable has one vowel; of the consonants between
// two vowels the last one goes to the next syllable ("Szent-györgy-völ-gyi",
// "Ben-de-gúz"); a two- or three-letter consonant (cs, dz, dzs, gy, ly, ny,
// sz, ty, zs) is one consonant; a doubled one ("ssz", "ggy") would have to
// be written out in full when split ("hosz-szú"), so no break is put there.
// Names come from
// GEDCOM files of any origin, so only words that look Hungarian enough to be
// split are changed, and short words never are.

const VOWELS = new Set(Array.from('aáeéiíoóöőuúüűAÁEÉIÍOÓÖŐUÚÜŰ'));
/** Longest first, so that "dzs" wins over "dz". */
const MULTI = ['dzs', 'cs', 'dz', 'gy', 'ly', 'ny', 'sz', 'ty', 'zs'];
/**
 * Words shorter than this are never broken: a line ending "Ko-" helps
 * nobody, and a given name of eight letters ("Erzsébet", "Bendegúz") always
 * stays whole.
 */
const MIN_LETTERS = 9;
/** Not less than this many letters before or after a break. */
const MIN_PART = 2;
export const SOFT_HYPHEN = '­';

interface Unit {
  text: string;
  vowel: boolean;
  /** "ssz", "ggy": a long cs, gy, sz … written with the first letter doubled. */
  doubled: boolean;
}

/** The sounds of a word: vowels, and consonants with cs, gy, sz … as one. */
function units(word: string): Unit[] | null {
  const result: Unit[] = [];
  const letters = Array.from(word);
  const lower = Array.from(word.toLocaleLowerCase('hu'));
  let i = 0;
  while (i < letters.length) {
    const letter = letters[i] ?? '';
    if (!/\p{L}/u.test(letter)) return null;
    if (VOWELS.has(letter)) {
      result.push({ text: letter, vowel: true, doubled: false });
      i += 1;
      continue;
    }
    const rest = lower.slice(i).join('');
    const doubled = MULTI.find((multi) => rest.startsWith(multi[0] + multi));
    const multi = doubled ?? MULTI.find((candidate) => rest.startsWith(candidate));
    const length = (multi?.length ?? 1) + (doubled ? 1 : 0);
    result.push({
      text: letters.slice(i, i + length).join(''),
      vowel: false,
      doubled: doubled !== undefined,
    });
    i += length;
  }
  return result;
}

/** One word with soft hyphens at its syllables; unchanged when it is short or not a plain word. */
export function hyphenateWord(word: string): string {
  const total = Array.from(word).length;
  if (total < MIN_LETTERS) return word;
  const sounds = units(word);
  if (!sounds) return word;
  const vowels = sounds.flatMap((unit, index) => (unit.vowel ? [index] : []));
  // Before which unit a syllable starts.
  const starts = new Set<number>();
  for (let v = 1; v < vowels.length; v++) {
    const previous = vowels[v - 1] ?? 0;
    const next = vowels[v] ?? 0;
    const between = sounds.slice(previous + 1, next);
    // A doubled long consonant is written out in full when it is split
    // ("hosz-szú"), which a soft hyphen cannot do: no break there.
    if (between.some((unit) => unit.doubled)) continue;
    // Two vowels side by side: between them. Otherwise the last consonant goes over.
    starts.add(between.length === 0 ? next : next - 1);
  }
  let out = '';
  let written = 0;
  sounds.forEach((unit, index) => {
    if (starts.has(index) && written >= MIN_PART && total - written >= MIN_PART) {
      out += SOFT_HYPHEN;
    }
    out += unit.text;
    written += Array.from(unit.text).length;
  });
  return out;
}

/**
 * A name (or any text) with soft hyphens in its long words. Words already
 * joined by a hyphen ("Szentgyörgyvölgyi-Nagy") break at that hyphen too;
 * each half is treated as a word of its own.
 */
export function hyphenateName(text: string): string {
  return text.replace(/\p{L}+/gu, (word) => hyphenateWord(word));
}

/**
 * A name broken only where it has to be: soft hyphens go into the words
 * that are wider than the line (`lineWidth`, measured by `wordWidth`) and
 * nowhere else, so that a name that fits word by word wraps between whole
 * words ("Csizmadia / Erzsébet", never "Csizmadia Erzsé- / bet"). Words of
 * eight letters or fewer are never broken (`hyphenateWord`). With no width
 * known yet (0), nothing is broken.
 */
export function hyphenateToFit(
  text: string,
  lineWidth: number,
  wordWidth: (word: string) => number,
): string {
  if (!(lineWidth > 0)) return text;
  // Words as they stand between spaces: "Szentgyörgyvölgyi-Nagy" is measured
  // whole, and only a part too wide for the line is broken.
  return text.replace(/\S+/g, (word) => {
    if (wordWidth(word) <= lineWidth) return word;
    return word.replace(/\p{L}+/gu, (part) =>
      wordWidth(part) <= lineWidth ? part : hyphenateWord(part),
    );
  });
}

/**
 * Widths of words in a font, measured once each. Every name on the screen
 * (the side panel's chips, the person page) measures its words when it
 * appears, and a canvas told its font anew for every word is slow; the
 * same words come back with every person pressed. A width is kept only
 * while `settled()` (the page's fonts are in): a font still on its way is
 * measured as its stand-in, and that width must not outlive it.
 */
export function wordWidths(
  measure: (font: string, word: string) => number,
  settled: () => boolean,
  limit = 4000,
): (font: string, word: string) => number {
  const known = new Map<string, number>();
  return (font, word) => {
    const key = `${font}\n${word}`;
    let width = known.get(key);
    if (width === undefined) {
      width = measure(font, word);
      if (settled()) {
        if (known.size >= limit) known.clear();
        known.set(key, width);
      }
    }
    return width;
  };
}
