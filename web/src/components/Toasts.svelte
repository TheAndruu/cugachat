<script lang="ts">
  import { app } from '../lib/app.svelte';
</script>

<div class="pointer-events-none fixed inset-x-0 top-0 z-[60] flex flex-col items-center gap-2 p-3 safe-top" aria-live="polite">
  {#each app.toasts as t (t.id)}
    <div
      class="pointer-events-auto max-w-md rounded-xl px-4 py-2.5 text-sm shadow-lg {t.kind === 'error'
        ? 'bg-danger text-white'
        : 'bg-text text-bg'}"
    >
      {t.text}
    </div>
  {/each}
</div>
