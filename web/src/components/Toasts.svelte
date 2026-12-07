<script lang="ts">
  import { app } from '../lib/app.svelte';
</script>

<!-- The live region stays mounted (screen readers only announce changes to
     one that already exists) but is empty and unpositioned when idle.
     The overlay starts below the status bar, never at top: 0. iOS takes the
     status-bar colour from whatever fixed box covers the top edge (see #app)
     and keeps it until the page scrolls, so a toast there turned the bar red
     and left it red after the toast went away. -->
<div aria-live="polite">
  {#if app.toasts.length}
    <div
      class="pointer-events-none fixed inset-x-0 z-[60] flex flex-col items-center gap-2 px-3"
      style="top: calc(env(safe-area-inset-top) + 0.75rem)"
    >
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
