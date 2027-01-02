import { describe, expect, it } from 'vitest';
import { buildChartConfig, chartTable, parseChart, type ChartTheme } from './chart';

const theme: ChartTheme = {
  text: '#24201c',
  muted: '#776d62',
  grid: '#e3ddd3',
  surface: '#ffffff',
  palette: ['#a8641f', '#2563c9'],
  font: 'sans-serif',
};

describe('parseChart', () => {
  it('accepts bar, line and area charts', () => {
    for (const type of ['bar', 'line', 'area'] as const) {
      const spec = parseChart(
        JSON.stringify({
          type,
          title: 'Revenue',
          labels: ['Q1', 'Q2'],
          series: [
            { name: '2025', values: [12, null] },
            { name: '2026', values: [14, 19] },
          ],
        }),
      );
      expect(spec).toEqual({
        type,
        title: 'Revenue',
        labels: ['Q1', 'Q2'],
        series: [
          { name: '2025', values: [12, null] },
          { name: '2026', values: [14, 19] },
        ],
      });
    }
  });

  it('accepts pie and doughnut charts with values', () => {
    for (const type of ['pie', 'doughnut'] as const) {
      expect(parseChart(JSON.stringify({ type, labels: ['A', 'B'], values: [3, 1] }))).toEqual({
        type,
        title: undefined,
        labels: ['A', 'B'],
        values: [3, 1],
      });
    }
  });

  it('accepts scatter charts with tuple or object points', () => {
    expect(
      parseChart(
        JSON.stringify({
          type: 'scatter',
          series: [{ name: 'A', points: [[1, 2], [3, 4]] }, { points: [{ x: 5, y: 6 }] }],
        }),
      ),
    ).toEqual({
      type: 'scatter',
      title: undefined,
      series: [
        { name: 'A', points: [{ x: 1, y: 2 }, { x: 3, y: 4 }] },
        { name: undefined, points: [{ x: 5, y: 6 }] },
      ],
    });
  });

  it('treats null title and series names as absent', () => {
    expect(
      parseChart(JSON.stringify({ type: 'bar', title: null, labels: ['A'], series: [{ name: null, values: [1] }] })),
    ).toEqual({ type: 'bar', title: undefined, labels: ['A'], series: [{ name: undefined, values: [1] }] });
  });

  it('rejects invalid specs so they stay code blocks', () => {
    expect(parseChart('not json')).toBeNull();
    expect(parseChart('[]')).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'radar', labels: ['A'], values: [1] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'bar', labels: ['A', 'B'], series: [{ values: [1] }] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'bar', labels: ['A'], series: [{ values: ['x'] }] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'pie', labels: ['A'], values: [-1] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'pie', labels: ['A'], values: [0] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'scatter', series: [{ points: [[1]] }] }))).toBeNull();
    expect(parseChart(JSON.stringify({ type: 'bar', title: 5, labels: ['A'], series: [{ values: [1] }] }))).toBeNull();
  });

  it('enforces size limits', () => {
    const manyLabels = Array.from({ length: 201 }, (_, i) => `L${i}`);
    expect(parseChart(JSON.stringify({ type: 'line', labels: manyLabels, series: [{ values: manyLabels.map(() => 1) }] }))).toBeNull();
    const manySeries = Array.from({ length: 9 }, () => ({ values: [1] }));
    expect(parseChart(JSON.stringify({ type: 'bar', labels: ['A'], series: manySeries }))).toBeNull();
    expect(parseChart('x'.repeat(20_001))).toBeNull();
  });
});

describe('chartTable', () => {
  it('makes a table for cartesian charts with gaps', () => {
    const spec = parseChart(
      JSON.stringify({ type: 'line', labels: ['Q1', 'Q2'], series: [{ name: 'A', values: [1, null] }, { values: [2, 3] }] }),
    )!;
    expect(chartTable(spec)).toEqual({
      headers: ['Label', 'A', 'Series 2'],
      rows: [
        ['Q1', '1', '2'],
        ['Q2', '—', '3'],
      ],
    });
  });

  it('makes a table for pie and scatter charts', () => {
    const pie = parseChart(JSON.stringify({ type: 'pie', labels: ['A', 'B'], values: [3, 1] }))!;
    expect(chartTable(pie)).toEqual({ headers: ['Label', 'Value'], rows: [['A', '3'], ['B', '1']] });
    const scatter = parseChart(JSON.stringify({ type: 'scatter', series: [{ name: 'A', points: [[1, 2]] }] }))!;
    expect(chartTable(scatter)).toEqual({ headers: ['Series', 'x', 'y'], rows: [['A', '1', '2']] });
  });
});

describe('buildChartConfig', () => {
  it('maps area to a filled line chart', () => {
    const spec = parseChart(JSON.stringify({ type: 'area', labels: ['Q1', 'Q2'], series: [{ values: [1, 2] }] }))!;
    const config = buildChartConfig(spec, theme);
    expect(config.type).toBe('line');
    const dataset = config.data.datasets[0] as { fill?: boolean; tension?: number };
    expect(dataset.fill).toBe(true);
    expect(dataset.tension).toBe(0.3);
  });

  it('keeps bars, scatter and pie on their own chart types', () => {
    const bar = parseChart(JSON.stringify({ type: 'bar', labels: ['A'], series: [{ values: [1] }] }))!;
    expect(buildChartConfig(bar, theme).type).toBe('bar');
    const scatter = parseChart(JSON.stringify({ type: 'scatter', series: [{ points: [[1, 2]] }] }))!;
    expect(buildChartConfig(scatter, theme).type).toBe('scatter');
    const pie = parseChart(JSON.stringify({ type: 'pie', labels: ['A', 'B'], values: [3, 1] }))!;
    expect(buildChartConfig(pie, theme).type).toBe('pie');
    expect(
      (buildChartConfig(pie, theme).data.datasets[0] as unknown as { backgroundColor: string[] }).backgroundColor,
    ).toEqual(['#a8641f', '#2563c9']);
  });
});
