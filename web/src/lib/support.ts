// Whether this browser has what the app uses (current browsers only, and a
// friendly page for a browser that is too old). The code is
// built for ES2023; a browser that reads the bundle but lacks one of these
// would otherwise stop in the middle of a screen. Checked once, before the
// first screen is drawn (src/main.ts); when it fails, index.html's own
// "could not start … this browser may be too old" stays on the page.

/** The pieces of the platform the app calls, each one a feature test. */
export function missingFeatures(scope: typeof globalThis = globalThis): string[] {
  const missing: string[] = [];
  const check = (name: string, present: () => unknown): void => {
    let ok: boolean;
    try {
      ok = Boolean(present());
    } catch {
      ok = false;
    }
    if (!ok) missing.push(name);
  };
  check(
    'Array.prototype.findLastIndex',
    () => typeof scope.Array.prototype.findLastIndex === 'function',
  );
  check('Array.prototype.at', () => typeof scope.Array.prototype.at === 'function');
  check('Object.hasOwn', () => typeof scope.Object.hasOwn === 'function');
  check(
    'String.prototype.replaceAll',
    () => typeof scope.String.prototype.replaceAll === 'function',
  );
  check('Promise.allSettled', () => typeof scope.Promise.allSettled === 'function');
  check('Intl.Collator', () => new scope.Intl.Collator('hu').compare('a', 'b') < 0);
  check('ResizeObserver', () => typeof scope.ResizeObserver === 'function');
  check('CSS.escape', () => typeof scope.CSS?.escape === 'function');
  check('matchMedia', () => typeof scope.matchMedia === 'function');
  check('Unicode property escapes', () => new scope.RegExp('\\p{L}', 'u').test('Ő'));
  return missing;
}

export function browserCanRun(scope: typeof globalThis = globalThis): boolean {
  return missingFeatures(scope).length === 0;
}
