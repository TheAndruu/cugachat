<script lang="ts">
  import { mount, tick, unmount } from 'svelte';
  import ChartBlock from './ChartBlock.svelte';
  import {
    hasMath,
    highlightElement,
    isHighlighterLoaded,
    isKatexLoaded,
    loadHighlighter,
    loadKatex,
    renderMarkdown,
  } from '../lib/markdown';
  import { copyText } from '../lib/util';

  let { text, streaming = false }: { text: string; streaming?: boolean } = $props();
  let el: HTMLDivElement | undefined = $state();
  let katexReady = $state(isKatexLoaded());
  const rendered = $derived.by(() => {
    void katexReady; // re-render once KaTeX arrives
    return renderMarkdown(text, { streaming });
  });
  const html = $derived(rendered.html);

  $effect(() => {
    if (!katexReady && hasMath(text)) loadKatex().then(() => (katexReady = true));
  });

  // Highlight code once the message has finished streaming.
  $effect(() => {
    void html;
    if (streaming || !el) return;
    const blocks = el.querySelectorAll<HTMLElement>('pre code');
    if (blocks.length === 0) return;
    const run = () => blocks.forEach((b) => b.dataset.highlighted || highlightElement(b));
    if (isHighlighterLoaded()) tick().then(run);
    else loadHighlighter().then(run);
  });

  // Mount a ChartBlock into each chart placeholder once the reply is complete.
  $effect(() => {
    void html;
    if (streaming || !el) return;
    const slots = el.querySelectorAll<HTMLElement>('.chart-slot');
    if (slots.length === 0) return;
    const mounted: ReturnType<typeof mount>[] = [];
    for (const slot of slots) {
      const spec = rendered.charts[Number(slot.dataset.chart)];
      if (spec) mounted.push(mount(ChartBlock, { target: slot, props: { spec } }));
    }
    return () => {
      for (const component of mounted) void unmount(component);
    };
  });

  // Fade a table's edges while there is more of it to scroll to that side.
  // Measure every table before changing any class, so each update lays out once.
  function updateFades(wraps: Iterable<HTMLElement>) {
    const states = [...wraps].map((w) => {
      const rest = w.scrollWidth - w.clientWidth - w.scrollLeft;
      return [w, w.scrollLeft > 1, rest > 1] as const;
    });
    for (const [w, left, right] of states) {
      w.classList.toggle('more-left', left);
      w.classList.toggle('more-right', right);
    }
  }
  const allWraps = () => el?.querySelectorAll<HTMLElement>('.table-scroll') ?? [];
  // Re-measure on each render, and whenever the message or a table changes size
  // (rotation, a late-loading image) without a re-render.
  $effect(() => {
    void html;
    if (!el) return;
    // A ResizeObserver reports every element once when first observed, which
    // covers the measurement for this render.
    const ro = new ResizeObserver(() => updateFades(allWraps()));
    ro.observe(el);
    el.querySelectorAll('.table-scroll > table').forEach((t) => ro.observe(t));
    return () => ro.disconnect();
  });
  function onScroll(e: Event) {
    const t = e.target as HTMLElement;
    if (t.classList?.contains('table-scroll')) updateFades([t]);
  }

  async function onClick(e: MouseEvent) {
    const btn = (e.target as HTMLElement).closest<HTMLButtonElement>('button[data-copy]');
    if (!btn) return;
    const code = btn.closest('.codeblock')?.querySelector('code')?.textContent ?? '';
    if (await copyText(code)) {
      btn.textContent = 'Copied';
      setTimeout(() => (btn.textContent = 'Copy'), 1500);
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div bind:this={el} class={['prose', streaming && 'blink-cursor']} onclick={onClick} onscrollcapture={onScroll}>
  {@html html}
</div>
