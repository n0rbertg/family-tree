// e2e/pictures/ holds browser scripts that only take screenshots for the
// maintainers' records. It may be left out of a copy of this repository, so
// nothing else may need it: no file outside the folder imports from it, and
// the type check, the lint and every test work without it.
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { describe, expect, it } from 'vitest';

const WEB = resolve('.');
const PICTURES = join(WEB, 'e2e', 'pictures');
/** Folders that are not sources: installed packages and build output. */
const NOT_SOURCES = new Set(['node_modules', 'dist', 'test-results', '.vite']);

/** Every source file of web/ outside e2e/pictures/. */
function sources(folder: string): string[] {
  const found: string[] = [];
  for (const entry of readdirSync(folder, { withFileTypes: true })) {
    const path = join(folder, entry.name);
    if (entry.isDirectory()) {
      if (NOT_SOURCES.has(entry.name) || path === PICTURES) continue;
      found.push(...sources(path));
    } else if (/\.(ts|js|mjs|cjs|svelte|html)$/.test(entry.name)) {
      found.push(path);
    }
  }
  return found;
}

/** What a source file imports: static, type-only, re-exports, dynamic and require(). */
function specifiers(source: string): string[] {
  // Without comments: prose about an import is not an import.
  const code = source
    .replace(/\/\*[^]*?\*\//g, '')
    .replace(/(^|\s)\/\/.*$/gm, '$1')
    .replace(/<!--[^]*?-->/g, '');
  return [
    ...code.matchAll(/\b(?:import|export)\s+(?:[^'"()]*?\sfrom\s+)?['"]([^'"]+)['"]/g),
    ...code.matchAll(/\bimport\(\s*['"]([^'"]+)['"]/g),
    ...code.matchAll(/\brequire\(\s*['"]([^'"]+)['"]/g),
  ].map((match) => match[1] ?? '');
}

/** The imports of a file that lead into e2e/pictures/. */
function intoPictures(file: string, source: string): string[] {
  return specifiers(source).filter((specifier) => {
    if (!specifier.startsWith('.') && !specifier.startsWith('/')) return false;
    const target = specifier.startsWith('/')
      ? join(WEB, specifier)
      : resolve(dirname(file), specifier);
    return target === PICTURES || target.startsWith(PICTURES + sep);
  });
}

describe('e2e/pictures/', () => {
  it('is imported by no file outside it', () => {
    const files = sources(WEB);
    // Not vacuous: the walk reaches the application, its tests and the browser tests.
    for (const file of ['src/main.ts', 'tests/build-policy.test.ts', 'e2e/support/app.ts']) {
      expect(files).toContain(join(WEB, file));
    }
    const offenders = files.flatMap((file) =>
      intoPictures(file, readFileSync(file, 'utf8')).map(
        (specifier) => `${relative(WEB, file)}: ${specifier}`,
      ),
    );
    expect(offenders).toEqual([]);
  });

  it('is told apart from the helpers of the same name', () => {
    const spec = join(WEB, 'e2e', 'any.spec.ts');
    expect(intoPictures(spec, "import { portrait } from './support/pictures';")).toEqual([]);
    expect(intoPictures(spec, "import { test } from './pictures/screens.spec';")).toEqual([
      './pictures/screens.spec',
    ]);
    // Put together here, so that this file itself does not hold such an import.
    const dynamic = ['await import(', "'../e2e/pictures/shots'", ');'].join('');
    expect(intoPictures(join(WEB, 'tests', 'x.test.ts'), dynamic)).toEqual([
      '../e2e/pictures/shots',
    ]);
    expect(intoPictures(spec, "export type { X } from './pictures';")).toEqual(['./pictures']);
    expect(intoPictures(spec, "// import { y } from './pictures/screens.spec';")).toEqual([]);
  });

  it('holds only browser specs, if it is there at all', () => {
    if (!existsSync(PICTURES)) return;
    const files = readdirSync(PICTURES);
    expect(files.filter((name) => !name.endsWith('.spec.ts'))).toEqual([]);
  });
});
