<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { app } from '../lib/app.svelte';
  let { title, actions, children }: { title: string; actions?: Snippet; children: Snippet } = $props();
</script>

<div class="flex h-full flex-col">
  <header class="safe-top flex shrink-0 items-center gap-1 border-b border-line px-2 py-1.5">
    <button class="header-btn wide:hidden" onclick={() => (app.sidebarOpen = true)} aria-label="Open menu"><Icon name="menu" /></button>
    <h1 class="flex-1 truncate px-2 text-[15px] font-semibold">{title}</h1>
    {@render actions?.()}
  </header>
  <div class="min-h-0 flex-1 overflow-y-auto scroll-thin">
    <div class="safe-bottom mx-auto max-w-3xl p-4">{@render children()}</div>
  </div>
</div>
