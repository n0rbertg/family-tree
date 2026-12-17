// Proves that the project's two security lint rules really fire with the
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
});
