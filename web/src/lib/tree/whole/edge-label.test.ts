import { describe, expect, it } from 'vitest';
import { edgeLabel } from './view';

// What a screen reader says for an edge button of the whole map: its word,
// then how many are beyond it, counted the way each language counts.
describe('edgeLabel', () => {
  it('counts one in the singular in English', () => {
    expect(edgeLabel('en', 'down', 1)).toBe('Down: 1 more generation down');
    expect(edgeLabel('en', 'left', 1)).toBe('Left: 1 more person to the left');
    expect(edgeLabel('en', 'up', 2)).toBe('Up: 2 more generations up');
    expect(edgeLabel('en', 'right', 5)).toBe('Right: 5 more people to the right');
  });

  it('keeps the Hungarian noun singular after any number', () => {
    expect(edgeLabel('hu', 'down', 1)).toBe('Le: még 1 nemzedék lefelé');
    expect(edgeLabel('hu', 'right', 5)).toBe('Jobbra: még 5 személy jobbra');
  });
});
