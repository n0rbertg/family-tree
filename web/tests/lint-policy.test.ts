// Proves that the project's security lint rules really fire with the
// ESLint configuration in this folder (a rule that is configured but silently
// not applied to .svelte files would otherwise go unnoticed).
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

const eslint = new ESLint();

async function errors(source: string): Promise<(string | null)[]> {
  const results = await eslint.lintText(source, { filePath: 'src/LintPolicyFixture.svelte' });
  return (results[0]?.messages ?? []).filter((m) => m.severity === 2).map((m) => m.ruleId);
}

// The first lint loads ESLint, the TypeScript parser and the Svelte plugin:
// seconds on a quiet machine, more than vitest's default five when the full
// gate (make test) runs the Go race tests beside it. The limit is for that
// start, not for the rules.
describe('lint policy', { timeout: 60_000 }, () => {
  it('accepts an ordinary component', async () => {
    const source = [
      '<script lang="ts">',
      "  let greeting = $state('szia');",
      '</script>',
      '',
      '<p class="greeting" style:color="black">{greeting}</p>',
      '',
    ].join('\n');
    expect(await errors(source)).toEqual([]);
  });

  it('rejects {@html}', async () => {
    const source = [
      '<script lang="ts">',
      "  let note = $state('<b>x</b>');",
      '</script>',
      '',
      '<p>{@html note}</p>',
      '',
    ].join('\n');
    expect(await errors(source)).toContain('svelte/no-at-html-tags');
  });

  it('rejects style attributes (blocked by the CSP)', async () => {
    const source = '<p style="color: red">x</p>\n';
    expect(await errors(source)).toContain('no-restricted-syntax');
  });

  // Every other way for text to become markup, code or an address that
  // runs code, in a component and in a module of the page.
  const script = (body: string) =>
    ['<script lang="ts">', "  let note = $state('<b>x</b>');", `  ${body}`, '</script>', ''].join(
      '\n',
    );
  const sinks: [string, string, string][] = [
    ['innerHTML', script('document.body.innerHTML = note;'), 'no-restricted-properties'],
    ['outerHTML', script('document.body.outerHTML = note;'), 'no-restricted-properties'],
    [
      'insertAdjacentHTML',
      script("document.body.insertAdjacentHTML('beforeend', note);"),
      'no-restricted-properties',
    ],
    ['document.write', script('document.write(note);'), 'no-restricted-properties'],
    [
      'createContextualFragment',
      script('document.createRange().createContextualFragment(note);'),
      'no-restricted-properties',
    ],
    [
      'DOMParser',
      script("new DOMParser().parseFromString(note, 'text/html');"),
      'no-restricted-properties',
    ],
    ['eval', script('eval(note);'), 'no-eval'],
    ['new Function', script('new Function(note)();'), 'no-new-func'],
    ['setTimeout with a string', script("setTimeout('alert(1)', 1);"), 'no-implied-eval'],
    ['a javascript: string', script("location.href = 'javascript:alert(1)';"), 'no-script-url'],
    ['a javascript: href', '<a href="javascript:alert(1)">x</a>\n', 'no-restricted-syntax'],
    ['a data: src', '<img src="data:image/svg+xml,<svg/>" alt="" />\n', 'no-restricted-syntax'],
    ['an iframe', '<iframe title="x" src="/"></iframe>\n', 'no-restricted-syntax'],
    ['srcdoc', '<iframe title="x" srcdoc="<b>x</b>"></iframe>\n', 'no-restricted-syntax'],
    ['an object', '<object title="x" data="/x"></object>\n', 'no-restricted-syntax'],
    ['a base', '<base href="/" />\n', 'no-restricted-syntax'],
    ['formaction', '<button formaction="/x">x</button>\n', 'no-restricted-syntax'],
    [
      'target=_blank without rel',
      script("let href = $state('/x');") + '<a {href} target="_blank">x</a>\n',
      'svelte/no-target-blank',
    ],
  ];
  for (const [name, source, rule] of sinks) {
    it(`rejects ${name}`, async () => {
      expect(await errors(source)).toContain(rule);
    });
  }

  it('applies the same rules to a TypeScript module of the page', async () => {
    const results = await eslint.lintText(
      'export function show(note: string): void {\n  document.body.innerHTML = note;\n}\n',
      { filePath: 'src/lib/LintPolicyFixture.ts' },
    );
    const rules = (results[0]?.messages ?? []).filter((m) => m.severity === 2).map((m) => m.ruleId);
    expect(rules).toContain('no-restricted-properties');
  });
});
