<script lang="ts">
  import { tick } from 'svelte';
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
  const html = $derived.by(() => {
    void katexReady; // re-render once KaTeX arrives
    return renderMarkdown(text);
  });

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
<div bind:this={el} class="prose" class:blink-cursor={streaming} onclick={onClick}>
  {@html html}
</div>
