import { describe, expect, it } from 'vitest';
import { SOFT_HYPHEN, hyphenateName, hyphenateToFit, hyphenateWord, wordWidths } from './hyphenate';

/** The breaks made visible. */
const shown = (text: string): string => text.replaceAll(SOFT_HYPHEN, '-');

describe('Hungarian syllables for long names', () => {
  it('breaks where the spelling rules break', () => {
    expect(shown(hyphenateWord('Szentgyörgyvölgyi'))).toBe('Szent-györgy-völ-gyi');
    expect(shown(hyphenateWord('Maximilián'))).toBe('Ma-xi-mi-li-án');
    expect(shown(hyphenateWord('Annamária'))).toBe('An-na-má-ria');
    expect(shown(hyphenateWord('Csizmadia'))).toBe('Csiz-ma-dia');
    expect(shown(hyphenateWord('Erzsébetke'))).toBe('Er-zsé-bet-ke');
  });

  it('leaves short words, doubled long consonants and odd words alone', () => {
    expect(hyphenateWord('Kovács')).toBe('Kovács');
    // A given name of eight letters or fewer is never broken.
    expect(hyphenateWord('Bendegúz')).toBe('Bendegúz');
    expect(hyphenateWord('Erzsébet')).toBe('Erzsébet');
    // "ssz" would have to become "sz-sz": no break in it.
    expect(shown(hyphenateWord('Hosszúréti'))).toBe('Hosszú-ré-ti');
    expect(hyphenateWord("O'Sullivan")).toBe("O'Sullivan");
  });

  it('keeps every letter, and the hyphen of a double surname', () => {
    const name = 'Szentgyörgyvölgyi-Nagy Bendegúz Maximilián';
    const result = hyphenateName(name);
    expect(result.replaceAll(SOFT_HYPHEN, '')).toBe(name);
    expect(shown(result)).toBe('Szent-györgy-völ-gyi-Nagy Bendegúz Ma-xi-mi-li-án');
  });
});

describe('breaking a name only where the line is too short', () => {
  // Every letter 10 px wide.
  const width = (word: string): number => Array.from(word).length * 10;

  it('wraps between whole words when every word fits the line', () => {
    expect(hyphenateToFit('Csizmadia Erzsébet', 100, width)).toBe('Csizmadia Erzsébet');
  });

  it('breaks a word that is wider than the line, and only that word', () => {
    const result = hyphenateToFit('Szentgyörgyvölgyi-Nagy Bendegúz Maximilián', 120, width);
    expect(shown(result)).toBe('Szent-györgy-völ-gyi-Nagy Bendegúz Maximilián');
    expect(result.replaceAll(SOFT_HYPHEN, '')).toBe('Szentgyörgyvölgyi-Nagy Bendegúz Maximilián');
  });

  it('keeps a double surname whole when it fits', () => {
    expect(hyphenateToFit('Szentgyörgyvölgyi-Nagy', 240, width)).toBe('Szentgyörgyvölgyi-Nagy');
  });

  it('never breaks a short given name, however narrow the line', () => {
    expect(hyphenateToFit('Erzsébet', 40, width)).toBe('Erzsébet');
  });

  it('breaks nothing before the width is known', () => {
    expect(hyphenateToFit('Szentgyörgyvölgyi', 0, width)).toBe('Szentgyörgyvölgyi');
  });
});

describe('widths of words, measured once', () => {
  it('asks the canvas once per word and font, and again for another font', () => {
    const asked: string[] = [];
    const widthOf = wordWidths(
      (font, word) => {
        asked.push(`${font}|${word}`);
        return word.length * 10;
      },
      () => true,
    );
    expect(widthOf('18px Literata', 'Kovács')).toBe(60);
    expect(widthOf('18px Literata', 'Kovács')).toBe(60);
    expect(widthOf('22.5px Literata', 'Kovács')).toBe(60);
    expect(asked).toEqual(['18px Literata|Kovács', '22.5px Literata|Kovács']);
  });

  it('keeps nothing measured while the fonts are still on their way', () => {
    let settled = false;
    let width = 50;
    const widthOf = wordWidths(
      () => width,
      () => settled,
    );
    expect(widthOf('18px Literata', 'Erzsébet')).toBe(50);
    // The web font arrives: the word is measured again, in it.
    settled = true;
    width = 70;
    expect(widthOf('18px Literata', 'Erzsébet')).toBe(70);
    width = 90;
    expect(widthOf('18px Literata', 'Erzsébet')).toBe(70);
  });

  it('forgets everything when the table is full, and goes on', () => {
    let calls = 0;
    const widthOf = wordWidths(
      () => ++calls,
      () => true,
      2,
    );
    widthOf('f', 'a');
    widthOf('f', 'b');
    widthOf('f', 'c');
    expect(widthOf('f', 'c')).toBe(3);
    expect(calls).toBe(3);
  });
});
