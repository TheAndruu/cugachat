<script lang="ts">
  // TEMPORARY: overlay for the tap diagnostic (see lib/tapdebug.svelte.ts).
  // Never takes taps (pointer-events: none) and stays off the top edge so it
  // can't change the status-bar colour or the top-edge blur.
  import { tapDebug } from '../lib/tapdebug.svelte';
</script>

{#if tapDebug.enabled}
  {#each tapDebug.dots as d, i (d.id)}
    <div class="pointer-events-none fixed z-[70]" style="left: {d.x}px; top: {d.y}px">
      <div
        class="-ml-2 -mt-2 size-4 rounded-full border-2 border-white {i === tapDebug.dots.length - 1 ? 'bg-red-600' : 'bg-red-600/40'}"
      ></div>
      {#if i === tapDebug.dots.length - 1}
        <div class="mt-0.5 -translate-x-1/2 whitespace-nowrap rounded bg-black/80 px-1 text-[10px] text-white">{d.x},{d.y} {d.label}</div>
      {/if}
    </div>
  {/each}
  <pre
    class="pointer-events-none fixed left-2 top-1/3 z-[70] max-w-[60vw] whitespace-pre-wrap rounded bg-black/75 p-1.5 font-mono text-[10px] leading-tight text-white">{tapDebug.status}</pre>
{/if}
