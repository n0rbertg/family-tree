import { describe, expect, it } from 'vitest';
import { relativesOf, startPerson } from './relatives';
import { indexViewModel } from './model';
import { sampleTree } from './testing';

describe('relatives and the start of the tree', () => {
  it('lists the partners of every family of a remarried person once each', () => {
    const relatives = relativesOf(sampleTree(), 'P');
    expect(relatives.partners.map((p) => p.id)).toEqual(['S', 'T']);
    expect(relatives.children.map((p) => p.id).sort()).toEqual(['C1', 'C2', 'C3', 'C4']);
    expect(relatives.parents.map((p) => p.id)).toEqual(['F', 'M']);
    expect(relatives.siblings.map((p) => p.id)).toEqual(['A']);
  });

  it('starts at the person the account is', () => {
    expect(startPerson(sampleTree(), 'C3')).toBe('C3');
  });

  it('starts at the person with the most close relatives when the account is not linked', () => {
    // P: two parents, two partners, four children.
    expect(startPerson(sampleTree(), null)).toBe('P');
    // A person who is no longer in the tree counts as not linked.
    expect(startPerson(sampleTree(), 'gone')).toBe('P');
  });

  it('has no start in an empty tree', () => {
    expect(startPerson(indexViewModel({ rev: 1, persons: [], families: [] }), null)).toBeNull();
  });
});
