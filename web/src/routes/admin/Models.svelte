<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import BuiltinProvider from './BuiltinProvider.svelte';
  import CustomProvider from './CustomProvider.svelte';
  import ProviderForm from './ProviderForm.svelte';
  import ProviderModels from './ProviderModels.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import { otherKind, providerKinds, type ProviderKind } from '../../lib/providerKinds';
  import type { AdminModel, ModelPatch, ProviderStatus, SystemSettings } from '../../lib/types';

  let providers = $state<ProviderStatus[] | null>(null);
  let models = $state<AdminModel[]>([]);
  let settings = $state<SystemSettings | null>(null);
  let syncing = $state(''); // the provider being synced
  let open = $state<Record<string, boolean>>({}); // providers whose model list is open
  let expanded = $state<number | null>(null);

  const enabledModels = $derived(models.filter((m) => m.enabled));
  const missingKey = $derived(models.filter((m) => m.enabled && !m.provider_configured));
  // Providers being set up in this visit (key card open, no key saved yet).
  let adding = $state<string[]>([]);
  let addMenu = $state(false);
  // Cards show only providers with a key (or being added); the rest wait in "Add provider".
  const shownProviders = $derived((providers ?? []).filter((p) => p.configured || adding.includes(p.id)));
  const addable = $derived((providers ?? []).filter((p) => !p.configured && !adding.includes(p.id)));
  function startAdding(p: ProviderStatus) {
    adding = [...adding, p.id];
    addMenu = false;
  }
  function stopAdding(p: ProviderStatus) {
    adding = adding.filter((id) => id !== p.id);
  }
  // Only label models with their provider once there's more than one to tell apart.
  const multiProvider = $derived((providers ?? []).filter((p) => p.configured).length > 1);
  let addingKind = $state<ProviderKind | null>(null); // the kind of server being added
  function providerName(id: string) {
    return providers?.find((p) => p.id === id)?.name ?? id;
  }

  async function load() {
    try {
      [providers, models, settings] = await Promise.all([
        api.get<ProviderStatus[]>('/api/admin/providers'),
        api.get<AdminModel[]>('/api/admin/models'),
        api.get<SystemSettings>('/api/admin/settings'),
      ]);
    } catch (e) {
      app.error(e);
    }
  }
  load();

  function setProvider(p: ProviderStatus) {
    if (providers) providers = providers.map((x) => (x.id === p.id ? p : x));
  }

  async function customSaved(p: ProviderStatus) {
    const isNew = !providers?.some((x) => x.id === p.id);
    if (isNew) providers = [...(providers ?? []), p];
    else setProvider(p);
    addingKind = null;
    app.toast('Saved');
    if (isNew) open[p.id] = true;
    await sync(p.id);
  }

  async function customRemoved(p: ProviderStatus) {
    providers = (providers ?? []).filter((x) => x.id !== p.id);
    await load();
    await app.loadBootstrap();
  }

  function modelAdded(m: AdminModel) {
    models = [...models.filter((x) => x.id !== m.id), m];
    expanded = m.id;
  }

  async function removeModel(m: AdminModel) {
    if (!confirm(`Remove ${m.display_name || m.name}?`)) return;
    try {
      await api.del(`/api/admin/models/${m.id}`);
      models = models.filter((x) => x.id !== m.id);
      settings = await api.get<SystemSettings>('/api/admin/settings');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    }
  }

  async function keySaved(p: ProviderStatus) {
    const isNew = !providers?.find((x) => x.id === p.id)?.configured;
    setProvider(p);
    stopAdding(p);
    if (isNew) open[p.id] = true;
    await sync(p.id);
  }

  async function keyRemoved(p: ProviderStatus) {
    setProvider({ ...p, configured: false, has_key: false, last4: undefined });
    await load();
    await app.loadBootstrap();
  }

  // The Sync button also checks again whether a custom provider is reachable.
  async function syncAndCheck(p: ProviderStatus) {
    await sync(p.id);
    if (p.custom) setProvider({ ...p });
  }

  async function sync(id: string) {
    syncing = id;
    try {
      const r = await api.post<{ total: number; added: number; auto_disabled: string[]; failed: Record<string, string> }>(
        '/api/admin/models/sync?provider=' + encodeURIComponent(id),
      );
      models = await api.get<AdminModel[]>('/api/admin/models');
      const failed = Object.entries(r.failed ?? {});
      let msg = `Synced ${r.total} models (${r.added} new).`;
      if (r.auto_disabled.length) msg += ` Disabled: ${r.auto_disabled.join(', ')}.`;
      for (const [name, err] of failed) msg += ` ${name} failed: ${err}`;
      app.toast(msg, r.auto_disabled.length || failed.length ? 'error' : 'info');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    } finally {
      syncing = '';
    }
  }

  async function patchModel(m: AdminModel, body: ModelPatch) {
    try {
      const updated = await api.patch<AdminModel>(`/api/admin/models/${m.id}`, body);
      const i = models.findIndex((x) => x.id === m.id);
      models[i] = updated;
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
      const i = models.findIndex((x) => x.id === m.id);
      models[i] = { ...m }; // revert the toggle
    }
  }

  async function saveSettings(patch: Partial<SystemSettings>) {
    if (!settings) return;
    if (patch.zdr_only === false && !confirm('Allow models without zero data retention? Partner-served models (e.g. Google, Anthropic) keep data under their own policies.')) return;
    try {
      // Only what changed: the server keeps the rest as they are.
      settings = await api.put<SystemSettings>('/api/admin/settings', patch);
      if (patch.zdr_only) models = await api.get<AdminModel[]>('/api/admin/models');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    }
  }
</script>

{#snippet modelList(p: ProviderStatus, footer?: Snippet)}
  <ProviderModels
    provider={p}
    models={models.filter((m) => m.provider === p.id)}
    zdrOnly={settings?.zdr_only ?? true}
    syncing={syncing === p.id}
    bind:open={() => open[p.id] ?? false, (v) => (open[p.id] = v)}
    bind:expanded
    onsync={() => syncAndCheck(p)}
    onpatch={patchModel}
    onremove={removeModel}
    {footer}
  />
{/snippet}

<div class="flex flex-col gap-4">
  <div class="flex flex-col gap-3">
  <h2 class="font-semibold">Providers</h2>
  {#if providers && shownProviders.length === 0}
    <p class="text-sm text-muted">Add a provider to start offering models: an online service such as DeepInfra or OpenRouter, or a server at home such as Ollama.</p>
  {/if}
  {#each shownProviders as p (p.id)}
    {#if p.custom}
      <CustomProvider provider={p} onsaved={customSaved} onremoved={() => customRemoved(p)} onmodeladded={modelAdded}>
        {#snippet models(footer)}{@render modelList(p, footer)}{/snippet}
      </CustomProvider>
    {:else}
      <BuiltinProvider
        provider={p}
        zdrOnly={settings?.zdr_only ?? true}
        onzdronly={(v) => saveSettings({ zdr_only: v })}
        onkeysaved={keySaved}
        onkeyremoved={() => keyRemoved(p)}
        oncancel={() => stopAdding(p)}
      >
        {#snippet models()}{@render modelList(p)}{/snippet}
      </BuiltinProvider>
    {/if}
  {/each}
  {#if addingKind}
    <section class="card">
      <h3 class="mb-2 font-semibold">{addingKind === otherKind ? 'OpenAI-compatible server' : addingKind.name}</h3>
      <ProviderForm kind={addingKind} onsaved={customSaved} oncancel={() => (addingKind = null)} />
    </section>
  {/if}
  {#if providers}
    <div class="relative">
      <button
        class="btn-outline"
        onclick={() => (addMenu = !addMenu)}
        disabled={!!addingKind}
        aria-expanded={addMenu}
      >
        <span aria-hidden="true">+</span> Add provider
      </button>
      {#if addMenu}
        <ul class="absolute z-10 mt-1 min-w-48 rounded-lg border border-line bg-surface p-1 shadow-lg">
          {#each addable as p (p.id)}
            <li><button class="w-full rounded px-3 py-2 text-left text-sm hover:bg-surface-2" onclick={() => startAdding(p)}>{p.name}<span class="block text-xs text-muted">Online, with zero data retention</span></button></li>
          {/each}
          {#each providerKinds as k (k.id)}
            <li>
              <button
                class="w-full rounded px-3 py-2 text-left text-sm hover:bg-surface-2"
                onclick={() => ((addingKind = k), (addMenu = false))}
              >
                {k.name}
                <span class="block text-xs text-muted">{k.summary}</span>
              </button>
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {/if}
  </div>

  {#if settings && enabledModels.length}
    <section class="card flex flex-col gap-4">
      <h2 class="font-semibold">Defaults</h2>
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="label" for="dm">Default model for new chats</label>
          <select id="dm" class="input" value={settings.default_model_id} onchange={(e) => saveSettings({ default_model_id: Number(e.currentTarget.value) })}>
            <option value={0}>First enabled model</option>
            {#each enabledModels as m (m.id)}<option value={m.id}>{m.display_name || m.name}{multiProvider ? ` (${providerName(m.provider)})` : ''}</option>{/each}
          </select>
        </div>
        <div>
          <label class="label" for="tm">Model for chat titles</label>
          <select id="tm" class="input" value={settings.title_model_id} onchange={(e) => saveSettings({ title_model_id: Number(e.currentTarget.value) })}>
            <option value={0}>Same as the chat</option>
            {#each enabledModels as m (m.id)}<option value={m.id}>{m.display_name || m.name}{multiProvider ? ` (${providerName(m.provider)})` : ''}</option>{/each}
          </select>
          <p class="mt-1 text-xs text-muted">A small, cheap model works best.</p>
        </div>
      </div>
    </section>
  {/if}

  {#if missingKey.length}
    <div class="flex items-start gap-2 rounded-xl bg-surface-2 px-4 py-3 text-sm">
      <Icon name="alert" size={18} class="mt-0.5 shrink-0 text-accent" />
      <div>
        Hidden from everyone until {[...new Set(missingKey.map((m) => providerName(m.provider)))].join(' and ')} has an API key:
        {#each missingKey as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>{/each}.
      </div>
    </div>
  {/if}
</div>
