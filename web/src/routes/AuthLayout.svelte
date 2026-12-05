<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../components/Icon.svelte';
  let { title, subtitle = '', children }: { title: string; subtitle?: string; children: Snippet } = $props();
</script>

<div class="flex min-h-full items-center justify-center overflow-y-auto p-4">
  <div class="w-full max-w-sm py-8">
    <div class="mb-6 flex flex-col items-center text-center">
      <div class="mb-3 flex size-12 items-center justify-center rounded-2xl bg-accent text-accent-fg"><Icon name="sparkle" size={26} /></div>
      <h1 class="text-xl font-semibold">{title}</h1>
      {#if subtitle}<p class="mt-1 text-sm text-muted">{subtitle}</p>{/if}
    </div>
    <div class="card p-5">{@render children()}</div>
  </div>
</div>
