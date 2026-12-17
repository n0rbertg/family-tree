import { describe, expect, it } from 'vitest';
import { cardMetrics, fitPersonCard, fixedMeasurer } from '../card-metrics';
import { createCardFits } from '../card-fits';
import type { Person } from '../model';
import { fitReferenceCard, referenceSizes } from './reference-fit';

function person(given: string, surname: string): Person {
  return {
    id: 'I7',
    uid: 'uid-I7',
    names: [{ type: 'birth', given, surname }],
    sex: 'F',
    birthYear: 1931,
    deathYear: 2004,
    deceased: true,
    photo: null,
    famc: [],
    fams: [],
  };
}

describe('a "máshol a fán" card', () => {
  const desktop = cardMetrics({ textScale: 1, viewportWidth: 1280 });
  const phoneLarge = cardMetrics({ textScale: 1.25, viewportWidth: 390 });

  it('is at least as wide as the person card, as high as every card, with the label below the name', () => {
    const who = person('Borbála', 'Szentgyörgyi');
    const card = fitPersonCard(who, 'hu', 'Ismeretlen', desktop, fixedMeasurer);
    const fit = fitReferenceCard(who, 'hu', card, desktop, fixedMeasurer);
    expect(fit.width).toBeGreaterThanOrEqual(card.width);
    expect(fit.width).toBeGreaterThanOrEqual(150);
    expect(fit.height).toBe(desktop.height);
    expect(fit.lines).toEqual(['Szentgyörgyi', 'Borbála']);
    expect(fit.label).toBe('máshol a fán');
    expect(fit.labelPx).toBe(desktop.fontPx);
    // Name lines and the label fit inside the frame.
    const room = fit.width - 2 * desktop.padding;
    for (const line of fit.lines) {
      expect(fixedMeasurer(line, desktop.nameWeight, desktop.fontPx)).toBeLessThanOrEqual(room);
    }
    expect(
      fit.arrow + fit.gap + fixedMeasurer(fit.label, desktop.textWeight, fit.labelPx),
    ).toBeLessThanOrEqual(room);
    // Three lines in the height of a card.
    expect(3 * desktop.lineHeight).toBeLessThanOrEqual(fit.height);
  });

  it('never shortens the label nor sets it smaller: on a narrow phone at A+ the card is wider', () => {
    const who = person('Ödön', 'Kis');
    const card = fitPersonCard(who, 'en', 'Unknown', phoneLarge, fixedMeasurer);
    const fit = fitReferenceCard(who, 'en', card, phoneLarge, fixedMeasurer);
    expect(fit.label).toBe('elsewhere on the tree');
    expect(fit.labelPx).toBe(phoneLarge.fontPx);
    expect(
      fit.arrow + fit.gap + fixedMeasurer(fit.label, phoneLarge.textWeight, fit.labelPx),
    ).toBeLessThanOrEqual(fit.width - 2 * phoneLarge.padding);
  });

  it('shortens a long name by whole words, as a person card does', () => {
    const who = person('Zsuzsanna Sarolta Margit Erzsébet', 'Szentgyörgyi-Nagy');
    const card = fitPersonCard(who, 'hu', 'Ismeretlen', desktop, fixedMeasurer);
    const fit = fitReferenceCard(who, 'hu', card, desktop, fixedMeasurer);
    expect(fit.truncated).toBe(true);
    expect(fit.width).toBeLessThanOrEqual(Math.max(card.width, desktop.maxWidth));
  });

  it('is measured once per person, and other cards keep the sizes of the usual view', () => {
    const fits = createCardFits('hu', desktop, fixedMeasurer);
    const sizes = referenceSizes(fits, 'hu', desktop, fixedMeasurer);
    const who = person('Borbála', 'Szentgyörgyi');
    expect(sizes.reference(who)).toBe(sizes.reference(who));
    expect(sizes.size({ kind: 'reference', person: who })).toBe(sizes.reference(who));
    expect(sizes.size({ kind: 'person', person: who })).toEqual(fits.person(who));
    expect(sizes.size({ kind: 'ghost', ghost: 'father' })).toEqual(fits.ghost('father'));
  });
});
