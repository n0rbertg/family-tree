// The licence notices of the site (THIRD-PARTY-NOTICES.txt, linked from the
// About screen): written by a plug-in of vite.config.ts from the npm packages
// in the bundle and from notices/go-modules.txt, the licences of the Go side.
// The Go half is written by `make go-notices` (a builder stage that reads
// go.mod, GOROOT and the module cache) and committed, so it is held against
// go.mod here; the whole is checked on a real production build.
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { build } from 'vite';
import { describe, expect, it } from 'vitest';
import { SITE_FONTS } from '../src/styles/fonts';

const GO_MOD = resolve('..', 'go.mod');
const GO_NOTICES = resolve('notices', 'go-modules.txt');
const RULE = '-'.repeat(78);
const HOW =
  'notices/go-modules.txt does not match go.mod: run `make go-notices` in the repository (it rewrites ' +
  'the file from go.mod, GOROOT and the module cache inside the builder) and commit the result.';

interface GoMod {
  /** The Go release the server is compiled with (toolchain line, else the go line). */
  go: string;
  /** Every required module, direct and indirect, with its version. */
  modules: Map<string, string>;
}

function readGoMod(text: string): GoMod {
  const modules = new Map<string, string>();
  let go = '';
  let toolchain = '';
  let inRequire = false;
  for (const raw of text.split('\n')) {
    const line = raw.replace(/\/\/.*$/, '').trim();
    if (line === '') continue;
    if (inRequire) {
      if (line === ')') {
        inRequire = false;
        continue;
      }
      const [path = '', version = ''] = line.split(/\s+/);
      modules.set(path, version);
      continue;
    }
    if (line === 'require (') {
      inRequire = true;
      continue;
    }
    const single = /^require\s+(\S+)\s+(\S+)$/.exec(line);
    if (single) modules.set(single[1] ?? '', single[2] ?? '');
    const version = /^go\s+(\S+)$/.exec(line);
    if (version) go = version[1] ?? '';
    const chain = /^toolchain\s+go(\S+)$/.exec(line);
    if (chain) toolchain = chain[1] ?? '';
    // A replaced or excluded module would need its own notice; none is used today.
    if (/^(replace|exclude)\b/.test(line)) throw new Error(`go.mod: "${line}" is not covered here`);
  }
  return { go: toolchain || go, modules };
}

interface Notices {
  /** The list at the top: name and version -> licence. */
  listed: Map<string, string>;
  /** The sections: heading ("name version") -> body (the licence texts). */
  sections: Map<string, string>;
}

function readNotices(text: string): Notices {
  const [head = '', ...rest] = text.split(`\n${RULE}\n`);
  const listed = new Map<string, string>();
  for (const match of head.matchAll(/^ {2}(.+) \(([^()]+)\)$/gm)) {
    listed.set(match[1] ?? '', match[2] ?? '');
  }
  const sections = new Map<string, string>();
  // After the head, the pieces alternate: "heading / Licence / Source", then the texts.
  for (let i = 0; i + 1 < rest.length; i += 2) {
    const heading = (rest[i] ?? '').split('\n')[0] ?? '';
    sections.set(heading, rest[i + 1] ?? '');
  }
  return { listed, sections };
}

describe('the licences of the Go side (notices/go-modules.txt)', () => {
  it('can read go.mod', () => {
    // In the builder the web stages get go.mod mounted at ../go.mod (Dockerfile).
    expect(existsSync(GO_MOD), `${GO_MOD} is missing`).toBe(true);
  });

  const mod = readGoMod(existsSync(GO_MOD) ? readFileSync(GO_MOD, 'utf8') : '');
  const notices = readNotices(readFileSync(GO_NOTICES, 'utf8'));

  it('names every module of go.mod at its version, and nothing else', () => {
    expect(mod.modules.size).toBeGreaterThan(0);
    const wanted = [...mod.modules].map(([path, version]) => `${path} ${version}`).sort();
    const goSide = [...notices.listed.keys()].filter(
      (name) => !name.startsWith('Go standard library'),
    );
    expect(goSide.sort(), HOW).toEqual(wanted);
    expect(
      [...notices.sections.keys()].filter((name) => !name.startsWith('Go standard library')).sort(),
      HOW,
    ).toEqual(wanted);
  });

  it('names the Go standard library of the release in go.mod', () => {
    const std = `Go standard library go${mod.go}`;
    expect(
      [...notices.listed.keys()].filter((name) => name.startsWith('Go standard library')),
      HOW,
    ).toEqual([std]);
    expect(notices.sections.has(std), HOW).toBe(true);
  });

  it('gives each one its licence text', () => {
    for (const [name, body] of notices.sections) {
      expect(notices.listed.get(name), name).toBe('BSD-3-Clause');
      expect(body, name).toContain('Copyright');
      expect(body, name).toContain('Redistribution and use in source and binary forms');
      expect(body, name).toContain('Additional IP Rights Grant (Patents)');
    }
  });

  it('reads go.mod the way the check above needs', () => {
    const sample = readGoMod(
      'module m\n\ngo 1.0.0\ntoolchain go1.0.5\n\nrequire example.org/one v1.2.3\n\n' +
        'require (\n\tgolang.org/x/crypto v0.0.1\n\texample.org/two v2.0.0 // indirect\n)\n',
    );
    expect(sample.go).toBe('1.0.5');
    expect([...sample.modules].sort()).toEqual([
      ['example.org/one', 'v1.2.3'],
      ['example.org/two', 'v2.0.0'],
      ['golang.org/x/crypto', 'v0.0.1'],
    ]);
    expect(() => readGoMod('module m\nreplace a => b v1.0.0\n')).toThrow(/not covered/);
  });
});

describe('THIRD-PARTY-NOTICES.txt of a real production build', () => {
  it('holds the npm packages of the page, the fonts and the Go side', async () => {
    const out = mkdtempSync(join(tmpdir(), 'notices-build-'));
    try {
      await build({
        configFile: 'vite.config.ts',
        logLevel: 'silent',
        build: { outDir: out, emptyOutDir: true },
      });
      const text = readFileSync(join(out, 'THIRD-PARTY-NOTICES.txt'), 'utf8');
      const { listed } = readNotices(text);
      expect(listed.get('svelte ' + packageVersion('svelte'))).toBe('MIT');
      // The fonts: self-hosted WOFF2 files from npm, under the SIL Open Font License.
      for (const font of SITE_FONTS) {
        expect(listed.get(`${font.package} ${packageVersion(font.package)}`), font.package).toBe(
          'OFL-1.1',
        );
      }
      expect(text).toContain('SIL Open Font License, Version 1.1');
      // The Go side, appended unchanged.
      expect(text).toContain(readFileSync(GO_NOTICES, 'utf8').trim());
    } finally {
      rmSync(out, { recursive: true, force: true });
    }
  }, 120_000);
});

function packageVersion(name: string): string {
  const manifest = JSON.parse(
    readFileSync(resolve('node_modules', name, 'package.json'), 'utf8'),
  ) as {
    version: string;
  };
  return manifest.version;
}
