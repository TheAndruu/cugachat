// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { renderMarkdown } from './markdown';

const chart = (value: number) =>
  '```chart\n' + JSON.stringify({ type: 'bar', labels: ['A'], series: [{ values: [value] }] }) + '\n```';

describe('renderMarkdown charts', () => {
  it('turns a valid chart fence into a placeholder and keeps the spec', () => {
    const out = renderMarkdown(`Before\n\n${chart(1)}\n\nAfter`);
    expect(out.charts).toEqual([{ type: 'bar', title: undefined, labels: ['A'], series: [{ name: undefined, values: [1] }] }]);
    expect(out.html).toContain('class="chart-slot"');
    expect(out.html).toContain('data-chart="0"');
    expect(out.html).not.toContain('language-chart');
  });

  it('leaves chart fences as code blocks while streaming', () => {
    const out = renderMarkdown(chart(1), { streaming: true });
    expect(out.charts).toEqual([]);
    expect(out.html).toContain('language-chart');
    expect(out.html).not.toContain('chart-slot');
  });

  it('falls back to code blocks for invalid specs and beyond the chart cap', () => {
    const invalid = renderMarkdown('```chart\n{"type":"bar"}\n```');
    expect(invalid.charts).toEqual([]);
    expect(invalid.html).toContain('language-chart');

    const many = renderMarkdown(Array.from({ length: 6 }, (_, i) => chart(i)).join('\n\n'));
    expect(many.charts).toHaveLength(4);
    expect(many.html.match(/class="chart-slot"/g)).toHaveLength(4);
    expect(many.html.match(/class="language-chart"/g)).toHaveLength(2);
  });
});
