// Chart specs live in the reply as a `chart` code fence. This module turns the
// JSON into a validated spec, a Chart.js config, and a data table fallback.
import type { ChartConfiguration } from 'chart.js';

export const MAX_CHARTS = 4;
const MAX_JSON = 20_000;
const MAX_SERIES = 8;
const MAX_POINTS = 200;
const MAX_TITLE = 160;
const MAX_LABEL = 80;
const MAX_NAME = 60;

export type ChartKind = 'bar' | 'line' | 'area' | 'pie' | 'doughnut' | 'scatter';

export interface CartesianSeries {
  name?: string;
  values: (number | null)[];
}

export interface ScatterSeries {
  name?: string;
  points: { x: number; y: number }[];
}

export interface CartesianChart {
  type: 'bar' | 'line' | 'area';
  title?: string;
  labels: string[];
  series: CartesianSeries[];
}

export interface PieChart {
  type: 'pie' | 'doughnut';
  title?: string;
  labels: string[];
  values: number[];
}

export interface ScatterChart {
  type: 'scatter';
  title?: string;
  series: ScatterSeries[];
}

export type ChartSpec = CartesianChart | PieChart | ScatterChart;

const isPieChart = (spec: ChartSpec): spec is PieChart => spec.type === 'pie' || spec.type === 'doughnut';
const isScatterChart = (spec: ChartSpec): spec is ScatterChart => spec.type === 'scatter';

export interface ChartTable {
  headers: string[];
  rows: string[][];
}

export interface ChartTheme {
  text: string;
  muted: string;
  grid: string;
  surface: string;
  palette: string[];
  font: string;
}

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);
const isFiniteNumber = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);

function text(v: unknown, max: number): string | undefined {
  if (typeof v !== 'string') return undefined;
  const s = v.trim();
  return s ? s.slice(0, max) : undefined;
}

function labelsOf(v: unknown): string[] | null {
  if (!Array.isArray(v) || v.length === 0 || v.length > MAX_POINTS) return null;
  const labels: string[] = [];
  for (const item of v) {
    if (typeof item !== 'string' && typeof item !== 'number') return null;
    labels.push(String(item).slice(0, MAX_LABEL));
  }
  return labels;
}

function optionalText(obj: Record<string, unknown>, key: string, max: number): string | undefined | null {
  const value = obj[key];
  if (value === undefined || value === null) return undefined;
  if (typeof value !== 'string') return null;
  return text(value, max);
}

/** Parses and validates a chart fence. Returns null when it should stay a code block. */
export function parseChart(raw: string): ChartSpec | null {
  if (raw.length > MAX_JSON) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!isRecord(value)) return null;

  const type = value.type;
  if (
    type !== 'bar' &&
    type !== 'line' &&
    type !== 'area' &&
    type !== 'pie' &&
    type !== 'doughnut' &&
    type !== 'scatter'
  ) {
    return null;
  }

  const title = optionalText(value, 'title', MAX_TITLE);
  if (title === null) return null;

  if (type === 'pie' || type === 'doughnut') {
    const labels = labelsOf(value.labels);
    if (!labels) return null;
    if (!Array.isArray(value.values) || value.values.length !== labels.length) return null;
    const values: number[] = [];
    for (const v of value.values) {
      if (!isFiniteNumber(v) || v < 0) return null;
      values.push(v);
    }
    if (!values.some((v) => v > 0)) return null;
    return { type, title, labels, values };
  }

  if (type === 'scatter') {
    if (!Array.isArray(value.series) || value.series.length === 0 || value.series.length > MAX_SERIES) return null;
    const series: ScatterSeries[] = [];
    for (const item of value.series) {
      if (!isRecord(item)) return null;
      const name = optionalText(item, 'name', MAX_NAME);
      if (name === null) return null;
      if (!Array.isArray(item.points) || item.points.length === 0 || item.points.length > MAX_POINTS) return null;
      const points: { x: number; y: number }[] = [];
      for (const p of item.points) {
        let x: unknown;
        let y: unknown;
        if (Array.isArray(p) && p.length === 2) {
          [x, y] = p;
        } else if (isRecord(p)) {
          x = p.x;
          y = p.y;
        } else {
          return null;
        }
        if (!isFiniteNumber(x) || !isFiniteNumber(y)) return null;
        points.push({ x, y });
      }
      series.push({ name, points });
    }
    return { type: 'scatter', title, series };
  }

  const labels = labelsOf(value.labels);
  if (!labels) return null;
  if (!Array.isArray(value.series) || value.series.length === 0 || value.series.length > MAX_SERIES) return null;
  const series: CartesianSeries[] = [];
  for (const item of value.series) {
    if (!isRecord(item)) return null;
    const name = optionalText(item, 'name', MAX_NAME);
    if (name === null) return null;
    if (!Array.isArray(item.values) || item.values.length !== labels.length) return null;
    const values: (number | null)[] = [];
    for (const v of item.values) {
      if (v === null) values.push(null);
      else if (isFiniteNumber(v)) values.push(v);
      else return null;
    }
    series.push({ name, values });
  }
  return { type, title, labels, series };
}

/** The same data as a plain table, for screen readers and for copying exact numbers. */
export function chartTable(spec: ChartSpec): ChartTable {
  if (isPieChart(spec)) {
    return {
      headers: ['Label', 'Value'],
      rows: spec.labels.map((label, i) => [label, String(spec.values[i])]),
    };
  }
  if (isScatterChart(spec)) {
    return {
      headers: ['Series', 'x', 'y'],
      rows: spec.series.flatMap((series, i) =>
        series.points.map((p) => [series.name ?? `Series ${i + 1}`, String(p.x), String(p.y)]),
      ),
    };
  }
  const names = spec.series.map((series, i) => series.name ?? `Series ${i + 1}`);
  return {
    headers: ['Label', ...names],
    rows: spec.labels.map((label, i) => [
      label,
      ...spec.series.map((series) => (series.values[i] === null ? '—' : String(series.values[i]))),
    ]),
  };
}

function withAlpha(color: string, alpha: number): string {
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(color.trim());
  if (!hex) return color;
  let h = hex[1];
  if (h.length === 3) h = h.replace(/./g, (c) => c + c);
  const n = Number.parseInt(h, 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
}

/** Builds the Chart.js config for a validated spec. */
export function buildChartConfig(spec: ChartSpec, theme: ChartTheme, reducedMotion = false): ChartConfiguration {
  const palette = theme.palette.length ? theme.palette : ['#a8641f'];
  const color = (i: number) => palette[i % palette.length];
  const font = { family: theme.font, size: 12 };
  const legend = {
    display: isPieChart(spec) || spec.series.length > 1,
    position: 'bottom' as const,
    labels: { color: theme.text, boxWidth: 12, boxHeight: 12, usePointStyle: true, font },
  };
  const tooltip = {
    backgroundColor: theme.surface,
    titleColor: theme.text,
    bodyColor: theme.text,
    borderColor: theme.grid,
    borderWidth: 1,
    padding: 10,
    boxPadding: 4,
  };
  const options = {
    responsive: true,
    maintainAspectRatio: false,
    devicePixelRatio: 2,
    animation: reducedMotion ? false : { duration: 250 },
    plugins: { legend, tooltip },
  };

  if (isPieChart(spec)) {
    return {
      type: spec.type,
      data: {
        labels: spec.labels,
        datasets: [
          {
            data: spec.values,
            backgroundColor: spec.labels.map((_, i) => color(i)),
            borderColor: theme.surface,
            borderWidth: 2,
            hoverOffset: 6,
          },
        ],
      },
      options: { ...options, cutout: spec.type === 'doughnut' ? '55%' : 0 },
    } as ChartConfiguration;
  }

  const tick = { color: theme.muted, font: { family: theme.font, size: 11 } };
  const grid = { color: theme.grid, drawTicks: false };

  if (isScatterChart(spec)) {
    return {
      type: 'scatter',
      data: {
        datasets: spec.series.map((series, i) => ({
          label: series.name ?? `Series ${i + 1}`,
          data: series.points,
          backgroundColor: color(i),
          borderColor: color(i),
          pointRadius: 4,
          pointHoverRadius: 6,
        })),
      },
      options: {
        ...options,
        interaction: { mode: 'nearest', intersect: false },
        scales: {
          x: { type: 'linear', grid, border: { color: theme.grid }, ticks: tick },
          y: { type: 'linear', grid, border: { color: theme.grid }, ticks: tick },
        },
      },
    } as ChartConfiguration;
  }

  const isLine = spec.type === 'line' || spec.type === 'area';
  return {
    type: isLine ? 'line' : 'bar',
    data: {
      labels: spec.labels,
      datasets: spec.series.map((series, i) => {
        const c = color(i);
        return {
          label: series.name ?? `Series ${i + 1}`,
          data: series.values,
          backgroundColor: spec.type === 'bar' ? withAlpha(c, 0.8) : withAlpha(c, 0.2),
          borderColor: c,
          borderWidth: spec.type === 'bar' ? 0 : 2,
          borderRadius: spec.type === 'bar' ? 4 : 0,
          fill: spec.type === 'area',
          tension: isLine ? 0.3 : 0,
          pointRadius: isLine ? 3 : 0,
          pointHoverRadius: isLine ? 5 : 0,
          pointBackgroundColor: c,
        };
      }),
    },
    options: {
      ...options,
      interaction: { mode: 'index', intersect: false },
      scales: {
        x: {
          type: 'category',
          grid: { display: false },
          border: { color: theme.grid },
          ticks: { ...tick, autoSkip: true, maxRotation: 0 },
        },
        y: {
          type: 'linear',
          beginAtZero: spec.type === 'bar' || spec.type === 'area',
          grid,
          border: { color: theme.grid },
          ticks: tick,
        },
      },
    },
  } as ChartConfiguration;
}
