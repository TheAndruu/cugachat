<script lang="ts">
  import type { Chart } from 'chart.js';
  import { buildChartConfig, chartTable, type ChartSpec, type ChartTheme } from '../lib/chart';

  let { spec }: { spec: ChartSpec } = $props();

  let wrap: HTMLElement | undefined = $state();
  let canvas: HTMLCanvasElement | undefined = $state();
  let failed = $state(false);
  const table = $derived(chartTable(spec));

  type Runtime = typeof import('../lib/chartRuntime');
  let runtimePromise: Promise<Runtime> | null = null;
  function loadRuntime() {
    runtimePromise ??= import('../lib/chartRuntime');
    return runtimePromise;
  }

  function readTheme(el: HTMLElement): ChartTheme {
    const cs = getComputedStyle(el);
    const read = (name: string, fallback: string) => cs.getPropertyValue(name).trim() || fallback;
    const palette = Array.from({ length: 8 }, (_, i) => cs.getPropertyValue(`--chart-${i + 1}`).trim()).filter(Boolean);
    return {
      text: read('--text', '#24201c'),
      muted: read('--muted', '#776d62'),
      grid: read('--border', '#e3ddd3'),
      surface: read('--surface', '#ffffff'),
      palette: palette.length ? palette : ['#a8641f'],
      font: cs.fontFamily || 'sans-serif',
    };
  }

  $effect(() => {
    if (!wrap || !canvas) return;
    let disposed = false;
    let runtime: Runtime | null = null;
    let chart: Chart | null = null;

    const draw = () => {
      if (!runtime || !canvas || !wrap) return;
      chart?.destroy();
      try {
        const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
        chart = new runtime.Chart(canvas, buildChartConfig(spec, readTheme(wrap), reduced));
        failed = false;
      } catch {
        chart = null;
        failed = true;
      }
    };

    loadRuntime()
      .then((mod) => {
        if (disposed) return;
        runtime = mod;
        draw();
      })
      .catch(() => {
        if (!disposed) failed = true;
      });

    // The theme is a class on <html>; redraw with the new CSS variables.
    const observer = new MutationObserver(() => {
      if (runtime) draw();
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });

    return () => {
      disposed = true;
      observer.disconnect();
      chart?.destroy();
      chart = null;
    };
  });
</script>

<figure class="chart-card" aria-label={spec.title || `${spec.type} chart`} bind:this={wrap}>
  {#if spec.title}
    <figcaption>{spec.title}</figcaption>
  {/if}
  {#if failed}
    <p class="text-sm text-muted">Couldn't draw this chart.</p>
  {:else}
    <div class="chart-canvas">
      <canvas bind:this={canvas} aria-hidden="true"></canvas>
    </div>
  {/if}
  <details>
    <summary>View as table</summary>
    <div class="table-scroll">
      <table>
        <thead>
          <tr>
            {#each table.headers as header}
              <th>{header}</th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#each table.rows as row}
            <tr>
              {#each row as cell}
                <td>{cell}</td>
              {/each}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </details>
</figure>
