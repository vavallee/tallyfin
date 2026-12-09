// @vitest-environment node
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

// The project's own configuration, over files that must fail it: a rule that
// stops matching fails here.
async function findings(file: string): Promise<{ rule: string; line: number }[]> {
  const eslint = new ESLint({ ignore: false });
  const [result] = await eslint.lintFiles([`lint-fixtures/${file}`]);
  return (result?.messages ?? []).map((m) => ({ rule: m.ruleId ?? m.message, line: m.line }));
}

const lines = (found: { rule: string; line: number }[], rule: string) =>
  found.filter((f) => f.rule === rule).map((f) => f.line);

describe('the lint rules', { timeout: 60_000 }, () => {
  it('refuse raw HTML', async () => {
    const found = await findings('raw-html.tsx');

    expect(lines(found, 'tallyfin/no-raw-html')).toEqual([2, 6, 7]);
  });

  it('refuse an outbound link without noreferrer and noopener', async () => {
    const found = await findings('links.tsx');

    expect(lines(found, 'tallyfin/safe-links')).toEqual([4, 7, 10, 11]);
    expect(lines(found, 'no-restricted-properties')).toEqual([20]);
  });

  it('refuse inline styles', async () => {
    const found = await findings('inline-style.tsx');

    expect(lines(found, 'tallyfin/no-inline-style')).toEqual([2]);
  });

  it('refuse text that is not translated', async () => {
    const found = await findings('literal-text.tsx');

    expect(lines(found, 'tallyfin/no-literal-text')).toEqual([3, 3, 5, 6, 6]);
  });

  it('allow what is safe', async () => {
    expect(await findings('allowed.tsx')).toEqual([]);
  });
});
