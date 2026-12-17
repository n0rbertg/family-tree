// What a "máshol a fán" card holds and how big it is: the name on up to two
// lines and, below it, an arrow and the words "máshol a fán". No photo: the person's real card has it. The card is
// at least as wide as the person's own card, and as high as every card.
//
// It lives in the whole-tree chunk, so that the standard view's bundle does
// not grow by it; the view asks for sizes through `referenceSizes`.

import { t, type Lang } from '../../i18n';
import { shortenName, type CardMetrics, type MeasureText } from '../card-metrics';
import type { CardFits } from '../card-fits';
import type { CardSubject, Size } from '../engine';
import type { Person } from '../model';
import { nameLines } from '../names';

export interface ReferenceCardFit extends Size {
  /** The name lines as drawn (shortened where they had to be). */
  lines: string[];
  /** "máshol a fán" */
  label: string;
  /** Font size of the label: smaller than the names only where it would not fit. */
  labelPx: number;
  /** Side of the drawn arrow before the label, and the gap after it. */
  arrow: number;
  gap: number;
  truncated: boolean;
}

export function fitReferenceCard(
  person: Person,
  lang: Lang,
  personCard: Size,
  metrics: CardMetrics,
  measure: MeasureText,
): ReferenceCardFit {
  const { fontPx, padding } = metrics;
  const room = metrics.maxWidth - 2 * padding - 1;
  const name = (text: string): number => measure(text, metrics.nameWeight, fontPx);
  const wanted = nameLines(person, lang);
  const full = wanted.length > 0 ? wanted : [t(lang, 'tree.unknownName')];
  const lines = full.map((line) => shortenName(line, room, name));
  const label = t(lang, 'tree.reference.short');
  // The arrow is drawn, as on the edge buttons: none of the fonts has one.
  const labelWidth = (px: number): number =>
    Math.round(px * 0.9) + Math.round(px * 0.3) + measure(label, metrics.textWeight, px);
  // The label is never shortened and never set smaller than the card's text
  // (the screens ask for text of 18 px or more at A; at 16 px, "elsewhere on
  // the tree" on a narrow phone failed the walk's check): where it is too
  // wide, the card is wider.
  const labelPx = fontPx;
  const textWidth = Math.max(labelWidth(labelPx), ...lines.map(name));
  return {
    width: Math.max(personCard.width, metrics.minWidth, Math.ceil(textWidth + 2 * padding + 1)),
    height: metrics.height,
    lines,
    label,
    labelPx,
    arrow: Math.round(labelPx * 0.9),
    gap: Math.round(labelPx * 0.3),
    truncated: lines.some((line, i) => line !== full[i]),
  };
}

export interface ReferenceSizes {
  /** The size of any card, reference cards included (`WholeOptions.cardSize`). */
  size(subject: CardSubject): Size;
  reference(person: Person): ReferenceCardFit;
}

/** The card sizes of the standard view, with the reference cards added; remembered per person. */
export function referenceSizes(
  fits: CardFits,
  lang: Lang,
  metrics: CardMetrics,
  measure: MeasureText,
): ReferenceSizes {
  const cache = new Map<string, ReferenceCardFit>();
  const sizes: ReferenceSizes = {
    reference(person) {
      let fit = cache.get(person.id);
      if (!fit) {
        fit = fitReferenceCard(person, lang, fits.person(person), metrics, measure);
        cache.set(person.id, fit);
      }
      return fit;
    },
    size(subject) {
      return subject.kind === 'reference' ? sizes.reference(subject.person) : fits.size(subject);
    },
  };
  return sizes;
}
