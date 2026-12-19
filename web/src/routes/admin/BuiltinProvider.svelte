<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { ProviderStatus } from '../../lib/types';

  // The card for a provider CugaChat knows about (DeepInfra): its key, its
  // zero data retention policy and its models.
  let {
    provider,
    zdrOnly,
    onzdronly,
    onkeysaved,
    onkeyremoved,
    oncancel,
    models,
  }: {
    provider: ProviderStatus;
    zdrOnly: boolean;
    onzdronly: (v: boolean) => void;
    onkeysaved: (p: ProviderStatus) => void;
    onkeyremoved: () => void;
    oncancel: () => void; // gave up on adding it
    models: Snippet;
  } = $props();

  let key = $state('');
  let editing = $state(false);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    try {
      const p = await api.put<ProviderStatus>(`/api/admin/providers/${provider.id}`, { api_key: key });
      key = '';
      editing = false;
      app.toast('API key saved (encrypted at rest)');
      onkeysaved(p);
    } catch (err) {
      app.error(err);
    }
  }

  async function remove() {
    if (!confirm(`Remove the ${provider.name} key? Its models are hidden from everyone until a new key is added.`)) return;
    try {
      await api.del(`/api/admin/providers/${provider.id}`);
      onkeyremoved();
    } catch (e) {
      app.error(e);
    }
  }
</script>

<section class="card">
  <div class="mb-2 flex items-center justify-between">
    <h3 class="font-semibold">{provider.name}</h3>
    {#if provider.configured}<span class="badge bg-accent-soft text-ok">connected</span>{/if}
  </div>
  {#if provider.configured && !editing}
    <div class="flex flex-wrap items-center gap-2">
      <code class="rounded bg-surface-2 px-2 py-1 text-sm">•••• {provider.last4}</code>
      <div class="flex-1"></div>
      <button class="btn-outline" onclick={() => (editing = true)}>Replace key</button>
      <button class="btn-ghost text-danger" onclick={remove}>Remove</button>
    </div>
    <p class="mt-2 text-xs text-muted">The key is encrypted on the server and never sent to browsers.</p>
  {:else}
    <form onsubmit={save} class="flex flex-col gap-2 sm:flex-row">
      <input class="input font-mono" type="password" placeholder={provider.name + ' API key'} bind:value={key} autocomplete="off" required />
      <button class="btn-primary shrink-0">Save key</button>
      <button type="button" class="btn-ghost" onclick={() => ((key = ''), editing ? (editing = false) : oncancel())}>Cancel</button>
    </form>
    <p class="mt-2 text-xs text-muted">{provider.key_help}</p>
  {/if}
  {#if provider.configured}
    {#if provider.zdr_note}
      <div class="mt-3 flex items-start justify-between gap-4 border-t border-line pt-3">
        <div>
          <div class="flex items-center gap-2 text-sm font-medium"><Icon name="shield" size={18} class="text-ok" /> Zero data retention only</div>
          <p class="mt-1 text-xs text-muted">Only offer models with zero data retention. {provider.zdr_note}</p>
        </div>
        <!-- Bound this way, it always shows the saved setting, e.g. after cancelling. -->
        <Toggle bind:checked={() => zdrOnly, onzdronly} label="ZDR only" />
      </div>
    {/if}
    {@render models()}
  {/if}
</section>
