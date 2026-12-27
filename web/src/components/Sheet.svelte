<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  // A bottom sheet on phones, a centered dialog on larger screens.
  let { open = $bindable(false), title = '', children }: { open: boolean; title?: string; children: Snippet } = $props();
  // Render at the end of <body>: a parent with backdrop-filter or transform
  // would otherwise trap position: fixed.
  // (e.g. one with backdrop-filter) would otherwise trap position: fixed.
  function portal(node: HTMLElement) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape') open = false;
  }
</script>

<svelte:window onkeydown={open ? onKey : undefined} />

{#if open}
  <div use:portal class="fixed inset-0 z-50 flex items-end justify-center sm:items-center" role="presentation">
    <button class="absolute inset-0 bg-black/40" aria-label="Close" onclick={() => (open = false)}></button>
    <div
      class="relative flex max-h-[85dvh] w-full flex-col overflow-hidden rounded-t-2xl border border-line bg-surface shadow-xl sm:max-w-md sm:rounded-2xl"
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      {#if title}
        <!-- Doesn't scroll, so the way out of a long sheet stays in view. -->
        <div class="flex shrink-0 items-center justify-between px-4 pb-2 pt-4">
          <h2 class="font-semibold">{title}</h2>
          <button class="icon-btn size-8" onclick={() => (open = false)} aria-label="Close"><Icon name="x" size={18} /></button>
        </div>
      {/if}
      <div class="safe-bottom min-h-0 overflow-y-auto px-4 {title ? 'pt-1' : 'pt-4'}">{@render children()}</div>
    </div>
  </div>
{/if}
