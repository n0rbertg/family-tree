import js from '@eslint/js';
import svelte from 'eslint-plugin-svelte';
import globals from 'globals';
import ts from 'typescript-eslint';
import svelteConfig from './svelte.config.js';

export default ts.config(
  { ignores: ['dist/', 'test-results/', 'node_modules/'] },
  js.configs.recommended,
  ...ts.configs.recommended,
  ...svelte.configs.recommended,
  {
    languageOptions: {
      globals: { ...globals.browser },
    },
  },
  {
    files: ['**/*.svelte', '**/*.svelte.ts', '**/*.svelte.js'],
    languageOptions: {
      parserOptions: {
        parser: ts.parser,
        extraFileExtensions: ['.svelte'],
        svelteConfig,
      },
    },
  },
  {
    files: ['*.config.js', '*.config.ts', 'tests/**', 'e2e/**'],
    languageOptions: {
      globals: { ...globals.node },
    },
  },
  {
    // Security rules of this project: the page runs under a strict
    // Content-Security-Policy (no inline scripts or styles), and text from the
    // family tree is never parsed as HTML. tests/lint-policy.test.ts proves
    // that both rules fire.
    rules: {
      // Text from the family tree reaches the page only as text nodes.
      'svelte/no-at-html-tags': 'error',
      'no-restricted-syntax': [
        'error',
        {
          // The Content-Security-Policy has no 'unsafe-inline', so a style
          // attribute is blocked by the browser. Use a class, or a style:
          // directive (which goes through the CSSOM and is allowed).
          selector: "SvelteAttribute[key.name='style']",
          message:
            'No style="…" attributes: the CSP blocks inline styles. Use a class or a style: directive.',
        },
      ],
    },
  },
  {
    // The page itself: no other way for text to become markup, code or an
    // address that runs code. Names, notes, places and everything the server
    // sends are drawn by Svelte as text nodes and escaped attribute values;
    // tests/lint-policy.test.ts proves that each of these rules fires.
    files: ['src/**/*.ts', 'src/**/*.svelte', 'src/**/*.js'],
    rules: {
      'no-eval': 'error',
      'no-implied-eval': 'error',
      'no-new-func': 'error',
      'no-script-url': 'error',
      'no-restricted-properties': [
        'error',
        ...['innerHTML', 'outerHTML', 'insertAdjacentHTML', 'srcdoc'].map((property) => ({
          property,
          message:
            'Text from the tree is never parsed as HTML: set textContent, or let Svelte draw it.',
        })),
        ...['write', 'writeln'].map((property) => ({
          object: 'document',
          property,
          message: 'Text from the tree is never parsed as HTML.',
        })),
        ...['createContextualFragment', 'parseFromString', 'setHTMLUnsafe'].map((property) => ({
          property,
          message: 'Text from the tree is never parsed as HTML.',
        })),
      ],
      'svelte/no-target-blank': ['error', { allowReferrer: false, enforceDynamicLinks: 'always' }],
      'no-restricted-syntax': [
        'error',
        {
          selector: "SvelteAttribute[key.name='style']",
          message:
            'No style="…" attributes: the CSP blocks inline styles. Use a class or a style: directive.',
        },
        {
          // A frame, an object or a <base> has no place on the page (the CSP
          // refuses them too).
          selector: 'SvelteElement[name.name=/^(iframe|frame|frameset|object|embed|base)$/]',
          message: 'No frames, objects or <base> on the page.',
        },
        {
          selector: 'SvelteAttribute[key.name=/^(srcdoc|formaction)$/i]',
          message: 'No srcdoc or formaction: nothing on the page may run or send elsewhere.',
        },
        {
          // A fixed address that would run code or carry a document of its own.
          selector: 'SvelteLiteral[value=/^\\s*(javascript|data|vbscript):/i]',
          message: 'No javascript:, data: or vbscript: addresses.',
        },
      ],
    },
  },
);
