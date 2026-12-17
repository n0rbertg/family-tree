// What is on every card of one tree view, and so how big each card is:
// remembered per person, for one language, text size and font. The view
// makes a new cache when any of those changes; the layout engine asks for
// sizes through `size`.

import { t, type Lang, type MessageKey } from '../i18n';
import {
  fitLabelCard,
  fitPersonCard,
  unknownCardSize,
  type CardMetrics,
  type LabelCardFit,
  type MeasureText,
  type PersonCardFit,
} from './card-metrics';
import type { CardSubject, GhostKind, Size } from './engine';
import type { Person } from './model';

const GHOST_LABELS: Record<GhostKind, MessageKey> = {
  father: 'tree.ghost.addFather',
  mother: 'tree.ghost.addMother',
  parent: 'tree.ghost.addParent',
};

export interface CardFits {
  person(person: Person): PersonCardFit;
  ghost(kind: GhostKind): LabelCardFit;
  size(subject: CardSubject): Size;
}

export function createCardFits(lang: Lang, metrics: CardMetrics, measure: MeasureText): CardFits {
  const persons = new Map<string, PersonCardFit>();
  const ghosts = new Map<GhostKind, LabelCardFit>();
  const unknownName = t(lang, 'tree.unknownName');
  const fits: CardFits = {
    person(person) {
      let fit = persons.get(person.id);
      if (!fit) {
        fit = fitPersonCard(person, lang, unknownName, metrics, measure);
        persons.set(person.id, fit);
      }
      return fit;
    },
    ghost(kind) {
      let fit = ghosts.get(kind);
      if (!fit) {
        fit = fitLabelCard(t(lang, GHOST_LABELS[kind]), metrics, measure);
        ghosts.set(kind, fit);
      }
      return fit;
    },
    size(subject) {
      if (subject.kind === 'person') return fits.person(subject.person);
      if (subject.kind === 'ghost') return fits.ghost(subject.ghost);
      return unknownCardSize(metrics);
    },
  };
  return fits;
}
