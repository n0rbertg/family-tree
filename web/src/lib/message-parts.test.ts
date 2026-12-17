// The catalogue's two parts (lib/message-parts.ts): every key in exactly one,
// the build giving the page exactly those, and, decided from the imports of
// the pages themselves, no key of the admin part used by any file outside the
// admin area's chunk (such a key would show as its raw name to the family).
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import admin from 'virtual:familytree-messages/admin';
import main from 'virtual:familytree-messages/main';
import { describe, expect, it } from 'vitest';
import en from '../../../internal/i18n/en.json';
import hu from '../../../internal/i18n/hu.json';
import { addMessages, t } from './i18n';
import { ADMIN_KEYS_IN_MAIN, ADMIN_PREFIX, partOf, splitCatalogue } from './message-parts';

const WEB = fileURLToPath(new URL('../../', import.meta.url));
const ADMIN_ENTRY = join(WEB, 'src', 'screens', 'admin', 'AdminFrame.svelte');
const ADMIN_MESSAGES = join(WEB, 'src', 'lib', 'admin', 'messages.ts');
const KEYS = Object.keys(hu);

/** The text of a source file without its comments (prose about a key or an import is neither). */
function code(file: string): string {
  return readFileSync(file, 'utf8')
    .replace(/\/\*[^]*?\*\//g, '')
    .replace(/(^|\s)\/\/.*$/gm, '$1')
    .replace(/<!--[^]*?-->/g, '');
}

/** The files of this folder a file imports, at run time (type-only imports load nothing). */
function importsOf(file: string): string[] {
  if (!/\.(ts|js|svelte|html)$/.test(file)) return [];
  const source = code(file);
  const specifiers = [
    ...[...source.matchAll(/\b(import|export)\s+(type\s)?(?:[^'"()]*?\sfrom\s+)?['"]([^'"]+)['"]/g)]
      .filter((match) => match[2] === undefined)
      .map((match) => match[3] ?? ''),
    ...[...source.matchAll(/\bimport\(\s*['"]([^'"]+)['"]/g)].map((match) => match[1] ?? ''),
    ...[...source.matchAll(/<script[^>]*\ssrc="([^"]+)"/g)].map((match) => match[1] ?? ''),
  ];
  const found: string[] = [];
  for (const specifier of specifiers) {
    const base = specifier.startsWith('/')
      ? join(WEB, specifier)
      : specifier.startsWith('.')
        ? resolve(dirname(file), specifier)
        : null;
    if (base === null) continue; // an npm package or a part of the catalogue
    const endings = ['', '.ts', '.js', '.svelte', '/index.ts'];
    const path = endings.map((ending) => base + ending).find((p) => existsSync(p));
    if (path === undefined) throw new Error(`${file}: cannot find "${specifier}"`);
    found.push(path);
  }
  return found;
}

/** Every file reached from the entries, never stepping into `stop`. */
function reach(entries: readonly string[], stop?: string): Set<string> {
  const seen = new Set<string>();
  const queue = [...entries];
  for (let file = queue.pop(); file !== undefined; file = queue.pop()) {
    if (seen.has(file) || file === stop) continue;
    seen.add(file);
    queue.push(...importsOf(file));
  }
  return seen;
}

/**
 * The keys a piece of source uses: a quoted key; a key written as the start
 * of a template (`admin.alert.${code}`) or of a string that ends in a dot and
 * is added to (`'admin.alert.' + code`) counts as every key it can become.
 */
function keysUsedIn(source: string, keys: readonly string[]): Set<string> {
  const used = new Set<string>();
  for (const match of source.matchAll(/['"`]([A-Za-z][\w-]*\.[\w.-]*)(['"`]|\$\{)?/g)) {
    const [, text = '', end] = match;
    const prefix = end === '${' || text.endsWith('.');
    if (end === undefined) continue; // a longer text that only starts like a key
    for (const key of prefix ? keys.filter((k) => k.startsWith(text)) : [text]) {
      if (keys.includes(key)) used.add(key);
    }
  }
  return used;
}

const ENTRIES = [join(WEB, 'index.html')];
/** Every file of the page that is not only in the admin area's chunk: the family's pages and the whole-tree chunk. */
const outside = reach(ENTRIES, ADMIN_ENTRY);
/** The admin area's chunk. */
const adminChunk = new Set([...reach([ADMIN_ENTRY])].filter((file) => !outside.has(file)));
const name = (file: string) => relative(WEB, file);

describe('the two parts of the message catalogue', () => {
  it('put every key in exactly one part, the same in both languages', () => {
    const parts = { hu: splitCatalogue(hu), en: splitCatalogue(en) };
    for (const lang of ['hu', 'en'] as const) {
      const { main: mainPart, admin: adminPart } = parts[lang];
      const all = [...Object.keys(mainPart), ...Object.keys(adminPart)].sort();
      expect(all, lang).toEqual(Object.keys(lang === 'hu' ? hu : en).sort());
      expect(new Set(all).size).toBe(all.length);
    }
    expect(Object.keys(parts.en.admin)).toEqual(Object.keys(parts.hu.admin));
    expect(Object.keys(parts.en.main)).toEqual(Object.keys(parts.hu.main));
    // Not vacuous: most of the admin area's sentences do move.
    expect(Object.keys(parts.hu.admin).length).toBeGreaterThan(500);
    for (const key of Object.keys(parts.hu.admin)) expect(key.startsWith(ADMIN_PREFIX)).toBe(true);
  });

  it('keep only real admin keys as exceptions in the main part', () => {
    for (const key of ADMIN_KEYS_IN_MAIN) {
      expect(KEYS, key).toContain(key);
      expect(key.startsWith(ADMIN_PREFIX)).toBe(true);
      expect(partOf(key)).toBe('main');
    }
  });

  it('are what the build gives the page', () => {
    expect(main).toEqual({ hu: splitCatalogue(hu).main, en: splitCatalogue(en).main });
    expect(admin).toEqual({ hu: splitCatalogue(hu).admin, en: splitCatalogue(en).admin });
  });

  it('show the admin texts once the admin part is added, in both languages', () => {
    // This file loads no module of the admin area: only the main part is in.
    expect(t('hu', 'admin.notice.other')).toBe('admin.notice.other');
    expect(t('hu', 'admin.title')).toBe(hu['admin.title']);
    expect(t('en', 'site.name')).toBe(en['site.name']);
    addMessages(admin);
    expect(t('hu', 'admin.notice.other')).toBe(hu['admin.notice.other']);
    expect(t('en', 'admin.notice.other')).toBe(en['admin.notice.other']);
  });
});

describe('which keys the pages outside the admin area use', () => {
  it('are found as quoted keys, template starts and added-to prefixes', () => {
    const keys = ['admin.alert.a', 'admin.alert.b', 'admin.title', 'tree.x'];
    expect(keysUsedIn(`t(lang, 'admin.title')`, keys)).toEqual(new Set(['admin.title']));
    expect(keysUsedIn('t(lang, `admin.alert.${code}` as MessageKey)', keys)).toEqual(
      new Set(['admin.alert.a', 'admin.alert.b']),
    );
    expect(keysUsedIn(`t(lang, ('admin.alert.' + code) as MessageKey)`, keys)).toEqual(
      new Set(['admin.alert.a', 'admin.alert.b']),
    );
    expect(keysUsedIn(`{t(lang, "tree.x")} 'admin.titles' "x.y"`, keys)).toEqual(
      new Set(['tree.x']),
    );
  });

  it('are found by following the imports of the pages', () => {
    const outsideNames = [...outside].map(name);
    const adminNames = [...adminChunk].map(name);
    expect(outsideNames).toContain(join('src', 'main.ts'));
    expect(outsideNames).toContain(join('src', 'screens', 'Shell.svelte'));
    expect(outsideNames).toContain(join('src', 'screens', 'AboutScreen.svelte'));
    expect(outsideNames).toContain(join('src', 'lib', 'tree', 'whole', 'view.ts'));
    expect(adminNames).toContain(join('src', 'screens', 'admin', 'AdminFrame.svelte'));
    expect(adminNames).toContain(join('src', 'lib', 'admin', 'words.ts'));
    expect(adminNames).toContain(join('src', 'components', 'admin', 'ShareSheet.svelte'));
    // The admin part itself is loaded by the admin chunk only.
    expect(adminNames).toContain(name(ADMIN_MESSAGES));
    expect(outsideNames).not.toContain(name(ADMIN_MESSAGES));
    // And it is the first thing the chunk runs, before any admin page is drawn.
    expect(importsOf(ADMIN_ENTRY)[0]).toBe(ADMIN_MESSAGES);
  });

  it('are all in the main part', () => {
    const misplaced: string[] = [];
    for (const file of [...outside].sort()) {
      if (!/\.(ts|js|svelte)$/.test(file)) continue;
      for (const key of keysUsedIn(code(file), KEYS)) {
        if (partOf(key) === 'admin') misplaced.push(`${name(file)}: ${key}`);
      }
    }
    // A key listed here is shown outside the admin area: add it to
    // ADMIN_KEYS_IN_MAIN in lib/message-parts.ts.
    expect(misplaced).toEqual([]);
  });
});
