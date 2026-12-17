import { describe, expect, it } from 'vitest';
import type { LastChange } from './api';
import { changedBy, lastChangeText, offersUndo } from './last-change';

const change = (over: Partial<LastChange> = {}): LastChange => ({
  seq: 4,
  // 10:42 in the browser's own zone (the tests run in UTC and in the zone of the machine alike).
  time: new Date(2026, 11, 13, 10, 42).toISOString(),
  account: 'a9c0a3c0430',
  name: 'Nagy Réka',
  mine: true,
  kind: 'change',
  op: 'edit-person',
  canUndo: true,
  ...over,
});
const NOW = new Date(2026, 11, 13, 15, 0);

describe('the last-change line', () => {
  it('says "Ön, ma 10:42" for the caller’s own change today', () => {
    expect(lastChangeText(change(), 'hu', NOW)).toBe('Utolsó módosítás: Ön, ma 10:42');
    expect(lastChangeText(change(), 'en', NOW)).toBe('Last change: you, today 10:42');
  });

  it('names somebody else, yesterday or on a date', () => {
    const other = change({ mine: false, time: new Date(2026, 11, 12, 18, 5).toISOString() });
    expect(lastChangeText(other, 'hu', NOW)).toBe('Utolsó módosítás: Nagy Réka, tegnap 18:05');
    const older = change({ mine: false, time: new Date(2026, 10, 2, 9, 5).toISOString() });
    expect(lastChangeText(older, 'hu', NOW)).toBe(
      'Utolsó módosítás: Nagy Réka, 2026. november 2. 9:05',
    );
    expect(lastChangeText(older, 'en', NOW)).toBe('Last change: Nagy Réka, 2 November 2026, 9:05');
  });

  it('has words for a deleted account and the command line', () => {
    expect(changedBy(change({ mine: false, name: '' }), 'hu')).toBe('egy azóta törölt fiók');
    expect(changedBy(change({ mine: false, name: '', account: 'cli' }), 'hu')).toBe(
      'az oldal karbantartója',
    );
  });

  it('says nothing about a time it cannot read', () => {
    expect(lastChangeText(change({ time: 'tegnap' }), 'hu', NOW)).toBe('');
  });

  it('offers "Visszavonás" only for the caller’s own change that may be taken back now', () => {
    expect(offersUndo(change())).toBe(true);
    expect(offersUndo(change({ canUndo: false }))).toBe(false);
    expect(offersUndo(change({ mine: false }))).toBe(false);
    expect(offersUndo(change({ seq: 0 }))).toBe(false);
  });
});
