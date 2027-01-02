import { compile, compileModule, preprocess } from 'svelte/compiler';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';

const components = import.meta.glob('../**/*.svelte', {
  query: '?raw',
  import: 'default',
  eager: true,
}) as Record<string, string>;
const modules = import.meta.glob('../**/*.svelte.ts', {
  query: '?raw',
  import: 'default',
  eager: true,
}) as Record<string, string>;

function deprecations(file: string, warnings: { code: string; message: string }[]) {
  return warnings
    .filter((warning) => warning.code.endsWith('_deprecated'))
    .map((warning) => `${file}: ${warning.code} ${warning.message}`);
}

describe('Svelte deprecation warnings', () => {
  it('compiles every component and rune module without deprecated APIs', async () => {
    expect(Object.keys(components).length).toBeGreaterThan(0);
    expect(Object.keys(modules).length).toBeGreaterThan(0);
    const found: string[] = [];

    for (const [file, source] of Object.entries(components)) {
      const preprocessed = await preprocess(source, vitePreprocess(), { filename: file });
      const { warnings } = compile(preprocessed.code, { filename: file, generate: 'client' });
      found.push(...deprecations(file, warnings));
    }

    for (const [file, source] of Object.entries(modules)) {
      const js = ts.transpileModule(source, {
        compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext },
      }).outputText;
      const { warnings } = compileModule(js, { filename: file });
      found.push(...deprecations(file, warnings));
    }

    expect(found).toEqual([]);
  });
});
