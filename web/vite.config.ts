import { readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import type { Plugin } from 'vite';
import { defineConfig } from 'vitest/config';
import { splitCatalogue, type MessagePart } from './src/lib/message-parts.ts';

type Catalogue = Record<string, string>;

function catalogue(lang: string): Catalogue {
  const file = new URL(`../internal/i18n/${lang}.json`, import.meta.url);
  return JSON.parse(readFileSync(file, 'utf8')) as Catalogue;
}

function escapeHtml(text: string): string {
  return text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

/**
 * Fills %hu:some.key% / %en:some.key% in index.html from the shared message
 * catalogues (internal/i18n), so even the static page shell has no text of its
 * own. An unknown key fails the build.
 */
function i18nHtml(): Plugin {
  const catalogues: Record<string, Catalogue> = { hu: catalogue('hu'), en: catalogue('en') };
  return {
    name: 'familytree-i18n-html',
    transformIndexHtml(html) {
      return html.replace(/%(hu|en):([A-Za-z0-9_.-]+)%/g, (_match, lang: string, key: string) => {
        const text = catalogues[lang]?.[key];
        if (text === undefined) {
          throw new Error(`index.html: no message "${key}" in ${lang}.json`);
        }
        return escapeHtml(text);
      });
    },
  };
}

const MESSAGES = 'virtual:familytree-messages/';

/**
 * The message catalogue in two parts (src/lib/message-parts.ts):
 * `virtual:familytree-messages/main` for the file every visit loads,
 * `virtual:familytree-messages/admin` for the admin area's chunk. Each is
 * `{ hu, en }`, cut from internal/i18n/hu.json and en.json at build time, so
 * the two JSON files stay the only source and the Go server reads them as
 * before.
 */
function i18nParts(): Plugin {
  const files = ['hu', 'en'].map((lang) =>
    fileURLToPath(new URL(`../internal/i18n/${lang}.json`, import.meta.url)),
  );
  return {
    name: 'familytree-i18n-parts',
    resolveId(id) {
      return id === `${MESSAGES}main` || id === `${MESSAGES}admin` ? `\0${id}` : null;
    },
    load(id) {
      if (!id.startsWith(`\0${MESSAGES}`)) return null;
      const part = id.slice(MESSAGES.length + 1) as MessagePart;
      for (const file of files) this.addWatchFile(file);
      const texts = {
        hu: splitCatalogue(catalogue('hu'))[part],
        en: splitCatalogue(catalogue('en'))[part],
      };
      return `export default ${JSON.stringify(texts)};\n`;
    },
  };
}

/** The folder of the npm package a bundled module comes from, if it comes from one. */
function packageRoot(moduleId: string): string | null {
  // Virtual modules of plug-ins start with a NUL character and may carry a query.
  const id = moduleId.replaceAll('\0', '').replace(/[?#].*$/, '');
  const marker = 'node_modules/';
  const at = id.lastIndexOf(marker);
  if (at < 0) return null;
  const [first = '', second = ''] = id.slice(at + marker.length).split('/');
  const name = first.startsWith('@') ? `${first}/${second}` : first;
  return name === '' ? null : id.slice(0, at + marker.length) + name;
}

/**
 * The licences of the Go side (the standard library and the modules of
 * go.mod, compiled into the server that serves this page), kept as a file
 * beside this config because the frontend build cannot see the Go module
 * cache; `make go-notices` writes it. tests/notices.test.ts fails when go.mod
 * and this file disagree.
 */
const GO_NOTICES = new URL('./notices/go-modules.txt', import.meta.url);

/**
 * Writes THIRD-PARTY-NOTICES.txt next to the page: every npm package that
 * has code in the built JavaScript or a file among the built assets (the
 * fonts), with its version, its licence and the licence and notice files it
 * ships, followed by the licences of the Go side (GO_NOTICES). The minifier
 * removes the comments that carry these notices, and Apache-2.0, ISC, BSD,
 * MIT and the SIL Open Font License all ask for them to travel with copies.
 * The list comes from the bundle itself, so a package that is installed but
 * not shipped is not in it, and one that is shipped cannot be forgotten. A
 * shipped package without a declared licence stops the build.
 */
function thirdPartyNotices(): Plugin {
  let projectRoot = process.cwd();
  return {
    name: 'familytree-third-party-notices',
    configResolved(config) {
      projectRoot = config.root;
    },
    generateBundle(_options, bundle) {
      const roots = new Set<string>();
      for (const file of Object.values(bundle)) {
        if (file.type === 'chunk') {
          for (const [id, module] of Object.entries(file.modules)) {
            const root = module.renderedLength > 0 ? packageRoot(id) : null;
            if (root !== null) roots.add(root);
          }
          continue;
        }
        // An asset copied out of a package (a font file) ships that package too.
        for (const name of file.originalFileNames ?? []) {
          const root = packageRoot(resolve(projectRoot, name));
          if (root !== null) roots.add(root);
        }
      }
      const packages = [...roots].map((root) => {
        const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')) as {
          name?: string;
          version?: string;
          license?: string;
        };
        const { name, version, license } = manifest;
        if (!name || !version || typeof license !== 'string' || license === '') {
          throw new Error(`${root}: a bundled package without name, version or licence`);
        }
        const texts = readdirSync(root)
          .filter((file) => /^(licen[sc]e|copying|notice)/i.test(file))
          .sort()
          .map((file) => readFileSync(join(root, file), 'utf8').trim());
        return { name, version, license, texts };
      });
      packages.sort(
        (a, b) => a.name.localeCompare(b.name, 'en') || a.version.localeCompare(b.version, 'en'),
      );
      const rule = '-'.repeat(78);
      const parts = [
        'Third-party software',
        '',
        'This site is made with the open-source software named in this file: the',
        'npm packages listed here, whose code is in the JavaScript of the page or',
        'whose fonts it shows, and, further down, the Go modules compiled into the',
        'server. Each is given with its version, its licence and the licence text',
        'it is distributed with.',
        '',
        ...packages.map((entry) => `  ${entry.name} ${entry.version} (${entry.license})`),
      ];
      for (const entry of packages) {
        parts.push(
          '',
          rule,
          `${entry.name} ${entry.version}`,
          `Licence: ${entry.license}`,
          `Source: https://www.npmjs.com/package/${entry.name}/v/${entry.version}`,
          rule,
          '',
          ...(entry.texts.length > 0
            ? [entry.texts.join('\n\n')]
            : ['(The package ships no licence file; its licence is the one named above.)']),
        );
      }
      parts.push('', rule, rule, '', readFileSync(GO_NOTICES, 'utf8').trim());
      this.emitFile({
        type: 'asset',
        fileName: 'THIRD-PARTY-NOTICES.txt',
        source: `${parts.join('\n')}\n`,
      });
    },
  };
}

export default defineConfig({
  plugins: [svelte(), i18nParts(), i18nHtml(), thirdPartyNotices()],
  // The app needs nothing from the build environment. No .env file is read
  // (a stray web/.env could otherwise end up inlined in the public bundle),
  // and of the process environment only names starting with FT_PUBLIC_ could
  // ever reach import.meta.env; nothing uses one today.
  envDir: false,
  envPrefix: 'FT_PUBLIC_',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // The site is private: nothing that helps reading the code is shipped.
    sourcemap: false,
    // Strict CSP (the server's Content-Security-Policy allows no inline code
    // and no data: URLs): no data: URLs for fonts or images, and no inline
    // module-preload helper; everything is a file under /assets/.
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.ts', 'tests/**/*.test.ts'],
  },
});
