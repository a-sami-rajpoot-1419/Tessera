import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

// eslint-config-next's react, import and jsx-a11y plugins declare eslint peer ranges that
// end at 9, and pnpm-workspace.yaml overrides that for ESLint 10. This proves each plugin
// still loads and reports under the installed ESLint: a plugin that broke silently would
// leave lint passing on code it should reject.
const SNIPPET = `
import { useState } from 'react';

export default function () {
  return null;
}

export function Gallery({ urls, on }: { urls: string[]; on: boolean }) {
  if (on) {
    useState(0);
  }
  const loose: any = urls;
  return (
    <div>
      {urls.map((u) => <img src={u} />)}
      <script src="https://example.com/x.js" />
      {loose}
    </div>
  );
}
`;

describe('lint rules under the installed ESLint', () => {
  it('reports one violation from each plugin', async () => {
    const eslint = new ESLint({ cwd: process.cwd() });
    const [result] = await eslint.lintText(SNIPPET, { filePath: 'app/lint-probe.tsx' });
    expect(result.fatalErrorCount).toBe(0);
    const rules = new Set(result.messages.map((m) => m.ruleId));
    for (const rule of [
      'react-hooks/rules-of-hooks',
      'react/jsx-key',
      'jsx-a11y/alt-text',
      'import/no-anonymous-default-export',
      '@next/next/no-sync-scripts',
      '@next/next/no-img-element',
      '@typescript-eslint/no-explicit-any',
    ]) {
      expect(rules, `${rule} did not report`).toContain(rule);
    }
  }, 60_000);
});
