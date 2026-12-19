<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import type { AdminModel, ModelPatch, ProviderStatus, ReasoningMode } from '../../lib/types';
  import { contextLabel as ctx, pricePerM as price } from '../../lib/util';
  import ModelDetails from './ModelDetails.svelte';

  // The models part of a provider's card: how many are on, and the list to
  // turn them on and off.
  let {
    provider,
    models,
    zdrOnly,
    syncing,
    open = $bindable(false),
    expanded = $bindable(null),
    onsync,
    onpatch,
    onremove,
    footer,
  }: {
    provider: ProviderStatus;
    models: AdminModel[]; // this provider's
    zdrOnly: boolean;
    syncing: boolean;
    open?: boolean;
    expanded?: number | null; // the model whose details are showing
    onsync: () => void;
    onpatch: (m: AdminModel, body: ModelPatch) => Promise<void>;
    onremove: (m: AdminModel) => void;
    footer?: Snippet;
  } = $props();

  // Short lists don't need a search box.
  const SEARCH_FROM = 10;
  let filter = $state('');
  let showDeprecated = $state(false);

  // ZDR-only doesn't apply to servers the admin added.
  const allowed = (m: AdminModel) => m.zdr || m.custom || !zdrOnly;
  const enabled = $derived(models.filter((m) => m.enabled));
  const offered = $derived(models.filter((m) => m.enabled || (m.available && allowed(m))));
  const deprecated = $derived(offered.filter((m) => m.deprecated && !m.enabled));
  const listed = $derived(offered.filter((m) => showDeprecated || m.enabled || !m.deprecated));
  const searchable = $derived(listed.length >= SEARCH_FROM);
  const visible = $derived.by(() => {
    const q = searchable ? filter.trim().toLowerCase() : '';
    return listed
      .filter((m) => !q || m.name.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
      .sort((a, b) => Number(b.enabled) - Number(a.enabled) || a.name.localeCompare(b.name));
  });
  const deprecatedInUse = $derived(enabled.filter((m) => m.deprecated));
  const flagged = $derived(models.filter((m) => m.flag && !m.enabled));

  // Capabilities follow the provider's listing on every sync; not admin settings.
  function reasoningLabel(r: ReasoningMode): string {
    if (r === 'toggle') return 'Off, Low, Medium, High';
    if (r === 'effort') return "Low, Medium, High (can't be turned off)";
    return 'None';
  }
</script>

<div class="mt-3 flex flex-col gap-3 border-t border-line pt-3">
  {#if deprecatedInUse.length}
    <div class="flex items-start gap-2 rounded-lg bg-surface-2 px-3 py-2 text-sm">
      <Icon name="alert" size={18} class="mt-0.5 shrink-0 text-accent" />
      <div>
        Deprecated:
        {#each deprecatedInUse as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>{m.replaced_by ? ` (replacement: ${m.replaced_by})` : ''}{/each}.
        Consider enabling the replacement and disabling the old model.
      </div>
    </div>
  {/if}
  {#if flagged.length}
    <div class="flex items-start gap-2 rounded-lg bg-danger-soft px-3 py-2 text-sm text-danger">
      <Icon name="alert" size={18} class="mt-0.5 shrink-0" />
      <div>
        Automatically disabled:
        {#each flagged as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>
          ({m.flag === 'lost_zdr' ? 'no longer ZDR' : m.flag === 'unavailable' ? 'no longer offered' : 'not ZDR'}){/each}
      </div>
    </div>
  {/if}

  <div class="flex items-center gap-2">
    <button class="flex min-w-0 flex-1 items-center gap-1 py-1 text-left text-sm" onclick={() => (open = !open)} aria-expanded={open}>
      <Icon name={open ? 'chevron-down' : 'chevron'} size={16} class="shrink-0 text-muted" />
      <span class="font-medium">Models</span>
      <span class="truncate text-muted">{enabled.length} of {offered.length} on</span>
    </button>
    <button class="btn-outline" onclick={onsync} disabled={syncing} title="Refresh the models {provider.name} offers">
      <Icon name="refresh" size={16} /> {syncing ? 'Syncing…' : 'Sync'}
    </button>
  </div>

  {#if open}
    {#if searchable}
      <input class="input" type="search" placeholder="Search {provider.name} models" aria-label="Search {provider.name} models" bind:value={filter} />
    {/if}
    <ul class="divide-y divide-line rounded-xl border border-line">
      {#each visible as m (m.id)}
        <li class="px-4 py-3">
          <div class="flex items-center gap-3">
            <button class="min-w-0 flex-1 text-left" onclick={() => (expanded = expanded === m.id ? null : m.id)}>
              <div class="truncate text-sm font-medium">{m.display_name || m.name.split('/').pop()}</div>
              <div class="truncate text-xs text-muted">{m.name}</div>
              <div class="mt-1 flex flex-wrap items-center gap-1">
                {#if m.zdr}<span class="badge bg-accent-soft text-ok" title="Zero data retention">ZDR</span>{:else if !m.custom}<span class="badge bg-danger-soft text-danger">no ZDR</span>{/if}
                {#if m.supports_vision}<span class="badge bg-surface-2 text-muted">vision</span>{/if}
                {#if m.supports_tools}<span class="badge bg-surface-2 text-muted">tools</span>{/if}
                {#if m.reasoning}<span class="badge bg-surface-2 text-muted" title={m.reasoning === 'toggle' ? 'Reasoning, can be turned off' : 'Reasoning, always on'}>reasoning</span>{/if}
                {#if m.deprecated}<span class="badge bg-surface-2 text-accent">deprecated</span>{/if}
                <span class="text-[11px] text-muted">{#if m.context_length || !m.custom}{ctx(m.context_length)} ctx{:else}context not set{/if}{#if m.input_cents_per_mtok || m.output_cents_per_mtok || !m.custom}{' · '}{#if m.cached_input_cents_per_mtok}{price(m.cached_input_cents_per_mtok)} cached{' · '}{/if}{price(m.input_cents_per_mtok)} in / {price(m.output_cents_per_mtok)} out per 1M{/if}</span>
                {#if m.discount > 0}<span class="badge bg-accent-soft text-ok" title="Provider discount, already included in the prices shown">{Math.round(m.discount * 100)}% off</span>{/if}
              </div>
            </button>
            <Toggle
              bind:checked={() => m.enabled, (v) => onpatch(m, { enabled: v })}
              label={'Enable ' + m.name}
              disabled={!allowed(m)}
            />
          </div>
          {#if expanded === m.id}
            <div class="mt-3 flex flex-col gap-3 rounded-lg bg-surface-2 p-3">
              {#if m.description}<p class="text-xs text-muted">{m.description}</p>{/if}
              {#if m.replaced_by}<p class="text-xs">Replaced by <code>{m.replaced_by}</code></p>{/if}
              <div>
                <label class="label text-xs" for={'dn' + m.id}>Display name</label>
                <input
                  id={'dn' + m.id}
                  class="input"
                  value={m.display_name}
                  placeholder={m.name.split('/').pop()}
                  onchange={(e) => onpatch(m, { display_name: e.currentTarget.value })}
                />
              </div>
              {#if m.custom}
                <ModelDetails model={m} onpatch={(body) => onpatch(m, body)} />
                {#if m.manual}<button class="btn-ghost self-start text-danger" onclick={() => onremove(m)}>Remove model</button>{/if}
              {:else}
              <div>
                <p class="label text-xs">Capabilities</p>
                <dl class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 text-sm">
                  <dt>Web search tools</dt>
                  <dd class="text-right text-muted">{m.supports_tools ? 'Yes' : 'No'}</dd>
                  <dt>Vision (can see attached images)</dt>
                  <dd class="text-right text-muted">{m.supports_vision ? 'Yes' : 'No'}</dd>
                  <dt>Reasoning in chats</dt>
                  <dd class="text-right text-muted">{reasoningLabel(m.reasoning)}</dd>
                  <dt>Context window</dt>
                  <dd class="text-right text-muted">{m.context_length ? m.context_length.toLocaleString() + ' tokens' : 'Unknown'}</dd>
                </dl>
                <p class="mt-1 text-xs text-muted">As listed by {provider.name}, updated on every model sync.</p>
              </div>
              {/if}
            </div>
          {/if}
        </li>
      {:else}
        <li class="px-4 py-6 text-center text-sm text-muted">
          {listed.length ? 'No models match.' : offered.length ? 'Only deprecated models are offered.' : 'No models yet. Press Sync to check again.'}
        </li>
      {/each}
    </ul>
    {#if deprecated.length}
      <label class="flex items-center gap-2 text-sm text-muted">
        <input type="checkbox" bind:checked={showDeprecated} /> Show deprecated models ({deprecated.length})
      </label>
    {/if}
    {@render footer?.()}
  {/if}
</div>
