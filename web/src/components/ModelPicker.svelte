<script lang="ts">
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import type { UserModel } from '../lib/types';
  import { contextLabel, priceLabel } from '../lib/util';

  // The chat header's model button; opens a sheet listing each model's
  // capabilities and price so people can choose knowingly.
  let { models, value = $bindable() }: { models: UserModel[]; value: number | null } = $props();
  let open = $state(false);
  // Only name providers once there's more than one to tell apart.
  const multiProvider = $derived(new Set(models.map((m) => m.provider)).size > 1);
  const current = $derived(models.find((m) => m.id === value));

  function pick(id: number) {
    value = id;
    open = false;
  }
</script>

<button
  class="flex min-w-0 items-center gap-1 rounded-lg py-2 pl-3 pr-2 text-[15px] font-medium hover:bg-surface-2"
  onclick={() => (open = true)}
  aria-haspopup="dialog"
>
  <span class="truncate">{current?.label ?? 'Choose a model'}</span>
  <Icon name="chevron-down" size={16} class="shrink-0 text-muted" />
</button>

<Sheet bind:open title="Model">
  <ul class="-mx-1 flex flex-col gap-1">
    {#each models as m (m.id)}
      <li>
        <button
          class="w-full rounded-xl px-3 py-2.5 text-left transition-colors {m.id === value ? 'bg-accent-soft' : 'hover:bg-surface-2'}"
          onclick={() => pick(m.id)}
          aria-current={m.id === value}
        >
          <div class="flex items-center gap-2">
            <span class="min-w-0 flex-1 truncate font-medium">{m.label}</span>
            {#if m.id === value}<Icon name="check" size={16} class="shrink-0 text-accent" />{/if}
          </div>
          <div class="mt-1 flex flex-wrap items-center gap-1">
            {#if multiProvider}<span class="badge bg-surface-2 text-muted" title="Provider">{m.provider}</span>{/if}
            {#if m.zdr}<span class="badge bg-accent-soft text-ok" title="Zero data retention">ZDR</span>{/if}
            {#if m.reasoning}<span class="badge bg-surface-2 text-muted">reasoning</span>{/if}
            {#if m.supports_tools}<span class="badge bg-surface-2 text-muted" title="Can search the web">web search</span>{/if}
            {#if m.supports_vision}<span class="badge bg-surface-2 text-muted" title="Can see images you attach">vision</span>{/if}
            {#if m.context_length}<span class="badge bg-surface-2 text-muted" title="Context window">{contextLabel(m.context_length)} context</span>{/if}
          </div>
          {#if priceLabel(m)}<div class="mt-1 text-xs text-muted">
            {priceLabel(m)}{#if m.discount > 0}<span class="text-ok">{' · '}{Math.round(m.discount * 100)}% off</span>{/if}
          </div>{/if}
        </button>
      </li>
    {/each}
  </ul>
</Sheet>
