<script lang="ts">
  import { app } from '../lib/app.svelte';
</script>

<!-- The live region stays mounted (screen readers only announce changes to
     one that already exists) but is empty and unpositioned when idle; the
     fixed overlay exists only while toasts show, so nothing transparent sits
     on the top edge that iOS checks for its status-bar blur (see #app). -->
<div aria-live="polite">
  {#if app.toasts.length}
    <div class="pointer-events-none fixed inset-x-0 top-0 z-[60] flex flex-col items-center gap-2 p-3 safe-top">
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
  {/if}
</div>
