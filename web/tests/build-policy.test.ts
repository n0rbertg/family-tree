// Rules of the production build that keep secrets and stale files away from
// the family's browsers, checked against the real vite.config.ts.
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve } from 'node:path';
import { resolveConfig } from 'vite';
import { describe, expect, it } from 'vitest';

/**
 * Every file of this folder that the production page loads, found by
 * following its imports from index.html: script and stylesheet imports,
 * dynamic imports, `@import` in CSS. Imports of npm packages are returned
 * by name.
 */
function productionGraph(): { files: string[]; packages: string[] } {
  const root = resolve('.');
  const files = new Set<string>();
  const packages = new Set<string>();
  const endings = ['', '.ts', '.js', '.svelte', '.css', '.json', '/index.ts'];
  const visit = (file: string): void => {
    if (files.has(file)) return;
    files.add(file);
    if (!/\.(ts|js|svelte|css|html)$/.test(file)) return;
    // Without comments: prose about imports is not an import.
    const source = readFileSync(file, 'utf8')
      .replace(/\/\*[^]*?\*\//g, '')
      .replace(/(^|\s)\/\/.*$/gm, '$1')
      .replace(/<!--[^]*?-->/g, '');
    const specifiers = [
      ...source.matchAll(/\b(?:import|export)\s+(?:[^'"()]*?\sfrom\s+)?['"]([^'"]+)['"]/g),
      ...source.matchAll(/\bimport\(\s*['"]([^'"]+)['"]/g),
      ...source.matchAll(/@import\s+(?:url\()?['"]([^'"]+)['"]/g),
      ...source.matchAll(/<script[^>]*\ssrc="([^"]+)"/g),
    ].map((match) => match[1] ?? '');
    for (const specifier of specifiers) {
      const base = specifier.startsWith('/')
        ? join(root, specifier)
        : specifier.startsWith('.')
          ? resolve(dirname(file), specifier)
          : null;
      // The two parts of the message catalogue, made by a plug-in of vite.config.ts.
      if (specifier.startsWith('virtual:familytree-messages/')) continue;
      if (base === null) {
        const [first = '', second = ''] = specifier.split('/');
        packages.add(first.startsWith('@') ? `${first}/${second}` : first);
        continue;
      }
      const found = endings.map((ending) => base + ending).find((path) => existsSync(path));
      if (found === undefined) throw new Error(`${file}: cannot find "${specifier}"`);
      visit(found);
    }
  };
  visit(join(root, 'index.html'));
  return {
    files: [...files].map((file) => relative(root, file)).sort(),
    packages: [...packages].sort(),
  };
}

/** Runs the notices plug-in of the real config on a made-up bundle. */
async function notices(modules: Record<string, number>): Promise<string> {
  const config = await resolveConfig({ configFile: 'vite.config.ts' }, 'build', 'production');
  const plugin = config.plugins.find((p) => p.name === 'familytree-third-party-notices');
  const hook = plugin?.generateBundle;
  if (typeof hook !== 'function') throw new Error('the notices plug-in is not in the build');
  const emitted: { fileName?: string; source?: unknown }[] = [];
  const bundle = {
    'assets/index-abc.js': {
      type: 'chunk',
      modules: Object.fromEntries(
        Object.entries(modules).map(([id, renderedLength]) => [id, { renderedLength }]),
      ),
    },
    'assets/index-abc.css': { type: 'asset' },
  };
  await (hook as unknown as (this: unknown, options: unknown, bundle: unknown) => unknown).call(
    { emitFile: (file: { fileName?: string; source?: unknown }) => emitted.push(file) },
    {},
    bundle,
  );
  expect(emitted.map((file) => file.fileName)).toEqual(['THIRD-PARTY-NOTICES.txt']);
  return String(emitted[0]?.source);
}

describe('build policy', () => {
  it('reads no .env file and exposes nothing from the environment', async () => {
    const config = await resolveConfig({ configFile: 'vite.config.ts' }, 'build', 'production');

    // With envDir off, Vite opens no .env, .env.local, .env.production …
    // file at all, wherever one may be lying around.
    expect(config.envDir).toBe(false);
    // Of the process environment only FT_PUBLIC_* names could be inlined;
    // the build sets none, so import.meta.env holds just Vite's own flags.
    expect(config.envPrefix).toBe('FT_PUBLIC_');
    const viteOwn = new Set(['BASE_URL', 'MODE', 'DEV', 'PROD', 'SSR']);
    expect(Object.keys(config.env).filter((key) => !viteOwn.has(key))).toEqual([]);
  });

  it('has no public/assets folder', () => {
    // dist/assets/ is served "immutable" for a year, so it may hold only
    // Vite's content-hashed output. Files in public/ keep their names and
    // are revalidated: they live anywhere but public/assets/. (The Go server
    // refuses a build with an unhashed name under assets/, and the Dockerfile
    // stops on this folder too.)
    const files = Object.keys(import.meta.glob('../public/assets/**'));
    expect(files).toEqual([]);
  });

  it('keeps test code out of the production bundle', async () => {
    const { files, packages } = productionGraph();
    // The page is the application: its entry, and the tokens of the design.
    expect(files).toContain(join('src', 'main.ts'));
    expect(files).toContain(join('src', 'styles', 'tokens.css'));
    // Nothing of the tests, of the helpers that unit tests share beside the
    // code (testing.ts, the invented family of lib/tree; any fixtures file)
    // or of the token contract's tooling is reachable from it.
    const foreign = files.filter(
      (file) =>
        /^(e2e|tests)\//.test(file) ||
        /\.test\.ts$/.test(file) ||
        /(^|\/)(testing|fixtures?)(\.[a-z]+)?\.ts$/.test(file) ||
        file === join('src', 'styles', 'contract.ts'),
    );
    expect(foreign).toEqual([]);
    // Only packages that are declared as shipping ("dependencies").
    const manifest = JSON.parse(readFileSync('package.json', 'utf8')) as {
      dependencies: Record<string, string>;
    };
    expect(packages.filter((name) => manifest.dependencies[name] === undefined)).toEqual([]);

    // The production build has one page, index.html, and writes it to dist/.
    const production = await resolveConfig({ configFile: 'vite.config.ts' }, 'build', 'production');
    expect(production.build.rollupOptions.input).toBeUndefined();
    expect(production.build.outDir).toBe('dist');
    // And it is the only page: no second HTML entry lies beside it.
    expect(readdirSync('.').filter((name) => name.endsWith('.html'))).toEqual(['index.html']);
  });

  it('writes the licences of exactly the packages that are in the bundle', async () => {
    const modules = resolve('node_modules');
    const text = await notices({
      [join(modules, 'topola/dist/core/index.js')]: 1200,
      [join(modules, 'd3-flextree/src/flextree.js')]: 800,
      // The older copy that only d3-flextree uses is a package of its own.
      [join(modules, 'd3-flextree/node_modules/d3-hierarchy/src/index.js')]: 300,
      [join(modules, 'd3-hierarchy/src/index.js')]: 300,
      [`\0${join(modules, 'svelte/src/index-client.js')}?v=1`]: 500,
      // Installed and imported, but nothing of it is left in the output.
      [join(modules, 'd3-zoom/src/index.js')]: 0,
      [resolve('src/main.ts')]: 100,
    });
    const listed = [...text.matchAll(/^ {2}(\S+) (\d\S*) \((.+)\)$/gm)].map(
      (match) => `${match[1]} (${match[3]})`,
    );
    expect(listed).toEqual([
      'd3-flextree (WTFPL)',
      'd3-hierarchy (BSD-3-Clause)',
      'd3-hierarchy (ISC)',
      'svelte (MIT)',
      'topola (Apache-2.0)',
    ]);
    // The texts themselves, not only the names (in the npm part: the Go
    // modules' BSD texts follow it, see tests/notices.test.ts).
    const npm = text.slice(0, text.indexOf('Go modules compiled into the server'));
    expect(npm).toContain('Apache License');
    expect(npm).toContain('Permission is hereby granted, free of charge');
    expect(npm).toContain('Redistribution and use in source and binary forms');
    expect(text).not.toContain('d3-zoom');
    expect(text).not.toContain('src/main.ts');
  });

  it('stops the build on a bundled package that declares no licence', async () => {
    const folder = mkdtempSync(join(tmpdir(), 'notices-'));
    try {
      const root = join(folder, 'node_modules', 'nameless');
      mkdirSync(root, { recursive: true });
      writeFileSync(join(root, 'package.json'), '{"name":"nameless","version":"1.0.0"}');
      await expect(notices({ [join(root, 'index.js')]: 10 })).rejects.toThrow(/licence/);
      writeFileSync(
        join(root, 'package.json'),
        '{"name":"nameless","version":"1.0.0","license":"MIT"}',
      );
      expect(await notices({ [join(root, 'index.js')]: 10 })).toContain(
        'The package ships no licence file',
      );
    } finally {
      rmSync(folder, { recursive: true, force: true });
    }
  });
});
