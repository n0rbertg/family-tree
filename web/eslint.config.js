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
);
