import { describe, expect, it } from 'vitest';
import { browserCanRun, missingFeatures } from './support';

describe('browserCanRun', () => {
  it('passes where everything is there', () => {
    const scope = {
      ...globalThis,
      Array: globalThis.Array,
      Object: globalThis.Object,
      String: globalThis.String,
      Promise: globalThis.Promise,
      Intl: globalThis.Intl,
      RegExp: globalThis.RegExp,
      ResizeObserver: class {},
      CSS: { escape: (text: string) => text },
      matchMedia: () => ({}),
    } as unknown as typeof globalThis;
    expect(missingFeatures(scope)).toEqual([]);
    expect(browserCanRun(scope)).toBe(true);
  });

  it('names what an older browser lacks', () => {
    // An Array without findLastIndex (ES2023), as in a browser of 2021.
    class OldArray extends Array {}
    Object.defineProperty(OldArray.prototype, 'findLastIndex', { value: undefined });
    const scope = {
      Array: OldArray,
      Object: globalThis.Object,
      String: globalThis.String,
      Promise: globalThis.Promise,
      Intl: globalThis.Intl,
      RegExp: globalThis.RegExp,
      CSS: undefined,
      matchMedia: () => ({}),
    } as unknown as typeof globalThis;
    expect(missingFeatures(scope)).toEqual([
      'Array.prototype.findLastIndex',
      'ResizeObserver',
      'CSS.escape',
    ]);
    expect(browserCanRun(scope)).toBe(false);
  });
});
