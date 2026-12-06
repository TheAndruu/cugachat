<script lang="ts">
  import type { ContextEstimate } from '../lib/types';

  let { estimate, input }: { estimate: ContextEstimate | null; input: number } = $props();

  let open = $state(false);
  let root: HTMLDivElement | undefined = $state();
  let closeTimer: ReturnType<typeof setTimeout> | undefined;

  const context = $derived(estimate?.tokens ?? 0);
  const total = $derived(context + input);
  const budget = $derived(estimate?.budget ?? 0);
  const windowSize = $derived(estimate?.context_length ?? 0);
  // How full the context is, relative to the point where summarizing starts.
  const fill = $derived(budget ? Math.min(total / budget, 1) : 0);
  const near = $derived(budget > 0 && total >= budget * 0.9);

  const R = 6.5;
  const C = 2 * Math.PI * R;

  function short(n: number) {
    if (n < 1000) return String(n);
    if (n < 10_000) return (n / 1000).toFixed(1).replace(/\.0$/, '') + 'k';
    if (n < 1_000_000) return Math.round(n / 1000) + 'k';
    return (n / 1_000_000).toFixed(1).replace(/\.0$/, '') + 'M';
  }
  const full = (n: number) => n.toLocaleString();

  // Hover opens it with a mouse; tapping toggles it on touch screens.
  function enter(e: PointerEvent) {
    if (e.pointerType !== 'mouse') return;
    clearTimeout(closeTimer);
    open = true;
  }
  function leave(e: PointerEvent) {
    if (e.pointerType !== 'mouse') return;
    closeTimer = setTimeout(() => (open = false), 200);
  }

  $effect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      if (root && !root.contains(e.target as Node)) open = false;
    };
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && (open = false);
    window.addEventListener('pointerdown', outside);
    window.addEventListener('keydown', esc);
    return () => {
      window.removeEventListener('pointerdown', outside);
      window.removeEventListener('keydown', esc);
    };
  });
</script>

{#if estimate}
  <div class="relative" bind:this={root} onpointerenter={enter} onpointerleave={leave} role="group">
    <button
      class="flex h-9 items-center gap-1.5 rounded-full px-2.5 text-xs tabular-nums transition-colors hover:bg-surface-2 {near
        ? 'text-danger'
        : 'text-muted'}"
      onclick={() => (open = !open)}
      aria-expanded={open}
      aria-label="Context used: about {full(total)} tokens"
    >
      <svg width="16" height="16" viewBox="0 0 16 16" class="-rotate-90" aria-hidden="true">
        <circle cx="8" cy="8" r={R} fill="none" stroke="currentColor" stroke-opacity="0.25" stroke-width="2" />
        <circle
          cx="8"
          cy="8"
          r={R}
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-dasharray="{C * fill} {C}"
        />
      </svg>
      {short(total)}
    </button>

    {#if open}
      <div
        class="absolute bottom-full right-0 z-30 mb-2 w-72 max-w-[calc(100vw-1.5rem)] rounded-xl border border-line bg-surface p-3 text-sm shadow-lg"
        role="dialog"
        aria-label="Estimated context"
      >
        <p class="mb-2 font-semibold">Estimated context</p>
        <dl class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 tabular-nums">
          <dt class="text-muted">Current input</dt>
          <dd class="text-right">{full(input)}</dd>
          <dt class="text-muted">Context</dt>
          <dd class="text-right">{full(context)}</dd>
          <dt class="text-muted">Context messages</dt>
          <dd class="text-right">{estimate.messages}</dd>
          <div class="col-span-2 my-1 border-t border-line"></div>
          <dt class="font-semibold">Total</dt>
          <dd class="text-right font-semibold">{full(total)}</dd>
        </dl>

        <div class="mt-3">
          <div class="relative h-1.5 overflow-hidden rounded-full bg-surface-3">
            <div
              class="h-full rounded-full {near ? 'bg-danger' : 'bg-accent'}"
              style="width: {windowSize ? Math.min((total / windowSize) * 100, 100) : 0}%"
            ></div>
            <div class="absolute inset-y-0 w-px bg-text/60" style="left: {windowSize ? (budget / windowSize) * 100 : 75}%"></div>
          </div>
          <p class="mt-1.5 text-xs text-muted">
            {short(total)} of this model's {short(windowSize)}. Past {short(budget)} (the line), older messages get summarized.
          </p>
          {#if estimate.summarized > 0}
            <p class="mt-1 text-xs text-muted">
              {estimate.summarized} earlier {estimate.summarized === 1 ? 'message is' : 'messages are'} sent as a summary.
            </p>
          {/if}
          <p class="mt-1 text-xs text-muted">Rough counts (about 4 characters per token). Web results aren't included.</p>
        </div>
      </div>
    {/if}
  </div>
{/if}
