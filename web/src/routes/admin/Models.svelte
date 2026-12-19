<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import CustomProvider from './CustomProvider.svelte';
  import ModelDetails from './ModelDetails.svelte';
  import ProviderForm from './ProviderForm.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { AdminModel, ProviderStatus, ReasoningMode, SystemSettings } from '../../lib/types';
  import { contextLabel, pricePerM } from '../../lib/util';

  let providers = $state<ProviderStatus[] | null>(null);
  let models = $state<AdminModel[]>([]);
  let settings = $state<SystemSettings | null>(null);
  let keyInputs = $state<Record<string, string>>({});
  let editingKey = $state<Record<string, boolean>>({});
  let syncing = $state(false);
  let filter = $state('');
  let show = $state<'enabled' | 'zdr' | 'zdr-all' | 'all'>('zdr');
  let fromProvider = $state(''); // '' = every provider
  let expanded = $state<number | null>(null);

  // ZDR-only doesn't apply to servers the admin added.
  const allowed = (m: AdminModel) => m.zdr || m.custom;
  const visible = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    return models
      .filter((m) => m.available || m.enabled)
      .filter((m) =>
        show === 'enabled' ? m.enabled : show === 'zdr' ? allowed(m) && !m.deprecated : show === 'zdr-all' ? allowed(m) : true,
      )
      .filter((m) => !fromProvider || m.provider === fromProvider)
      .filter((m) => !q || m.name.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
      .sort((a, b) => Number(b.enabled) - Number(a.enabled) || a.name.localeCompare(b.name));
  });
  const enabledModels = $derived(models.filter((m) => m.enabled));
  const flagged = $derived(models.filter((m) => m.flag && !m.enabled));
  const deprecatedInUse = $derived(models.filter((m) => m.enabled && m.deprecated));
  const missingKey = $derived(models.filter((m) => m.enabled && !m.provider_configured));
  const anyConfigured = $derived(!!providers?.some((p) => p.configured));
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
    keyInputs[p.id] = '';
  }
  // Only label models with their provider once there's more than one to tell apart.
  const configured = $derived((providers ?? []).filter((p) => p.configured));
  const multiProvider = $derived(configured.length > 1);
  const anyCustom = $derived(configured.some((p) => p.custom));
  let addingCustom = $state(false);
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
      if (models.length > 0 && !models.some((m) => m.enabled)) show = 'zdr';
      else if (models.some((m) => m.enabled)) show = 'enabled';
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
    addingCustom = false;
    app.toast('Saved');
    await sync(p.id);
    if (isNew) showProvider(p.id);
  }

  // Lists everything a provider offers, ready to turn on.
  function showProvider(id: string) {
    fromProvider = id;
    show = 'zdr';
    filter = '';
  }

  async function customRemoved(p: ProviderStatus) {
    providers = (providers ?? []).filter((x) => x.id !== p.id);
    if (fromProvider === p.id) fromProvider = '';
    await load();
    await app.loadBootstrap();
  }

  function modelAdded(m: AdminModel) {
    models = [...models.filter((x) => x.id !== m.id), m];
    showProvider(m.provider);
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

  async function saveKey(e: SubmitEvent, p: ProviderStatus) {
    e.preventDefault();
    try {
      setProvider(await api.put<ProviderStatus>(`/api/admin/providers/${p.id}`, { api_key: keyInputs[p.id] ?? '' }));
      keyInputs[p.id] = '';
      editingKey[p.id] = false;
      adding = adding.filter((id) => id !== p.id);
      app.toast('API key saved (encrypted at rest)');
      if (!models.some((m) => m.provider === p.id)) await sync();
      else {
        models = await api.get<AdminModel[]>('/api/admin/models');
        await app.loadBootstrap();
      }
    } catch (err) {
      app.error(err);
    }
  }

  async function removeKey(p: ProviderStatus) {
    if (!confirm(`Remove the ${p.name} key? Its models are hidden from everyone until a new key is added.`)) return;
    try {
      await api.del(`/api/admin/providers/${p.id}`);
      setProvider({ ...p, configured: false, last4: undefined });
      models = await api.get<AdminModel[]>('/api/admin/models');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    }
  }

  // Syncs one provider, or all of them.
  async function sync(only = '') {
    syncing = true;
    try {
      const r = await api.post<{ total: number; added: number; auto_disabled: string[]; failed: Record<string, string> }>(
        '/api/admin/models/sync' + (only ? '?provider=' + encodeURIComponent(only) : ''),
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
      syncing = false;
    }
  }

  // Capabilities follow the provider's listing on every sync; not admin settings.
  function reasoningLabel(r: ReasoningMode): string {
    if (r === 'toggle') return 'Off, Low, Medium, High';
    if (r === 'effort') return "Low, Medium, High (can't be turned off)";
    return 'None';
  }

  async function patchModel(m: AdminModel, body: Partial<AdminModel>) {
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
    if (patch.zdr_only === false && !confirm('Allow models without zero data retention? Partner-served models (e.g. Google, Anthropic) keep data under their own policies.')) {
      settings = { ...settings };
      return;
    }
    try {
      settings = await api.put<SystemSettings>('/api/admin/settings', { ...settings, ...patch });
      if (patch.zdr_only) models = await api.get<AdminModel[]>('/api/admin/models');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    }
  }

  const price = pricePerM;
  const ctx = contextLabel;
</script>

<div class="flex flex-col gap-4">
  <div class="flex flex-col gap-3">
  <h2 class="font-semibold">Providers</h2>
  {#if providers && shownProviders.length === 0}
    <p class="text-sm text-muted">Add a provider to start offering models: DeepInfra, or any OpenAI-compatible server such as Ollama or llama.cpp.</p>
  {/if}
  {#each shownProviders as p (p.id)}
    {#if p.custom}
      <CustomProvider provider={p} onsaved={customSaved} onremoved={() => customRemoved(p)} onmodeladded={modelAdded} />
    {:else}
    <section class="card">
      <div class="mb-2 flex items-center justify-between">
        <h2 class="font-semibold">{p.name}</h2>
        {#if p.configured}<span class="badge bg-accent-soft text-ok">connected</span>{/if}
      </div>
      {#if p.configured && !editingKey[p.id]}
        <div class="flex flex-wrap items-center gap-2">
          <code class="rounded bg-surface-2 px-2 py-1 text-sm">•••• {p.last4}</code>
          <div class="flex-1"></div>
          <button class="btn-outline" onclick={() => (editingKey[p.id] = true)}>Replace key</button>
          <button class="btn-ghost text-danger" onclick={() => removeKey(p)}>Remove</button>
        </div>
        <p class="mt-2 text-xs text-muted">The key is encrypted on the server and never sent to browsers.</p>
      {:else}
        <form onsubmit={(e) => saveKey(e, p)} class="flex flex-col gap-2 sm:flex-row">
          <input
            class="input font-mono"
            type="password"
            placeholder={p.name + ' API key'}
            bind:value={keyInputs[p.id]}
            autocomplete="off"
            required
          />
          <button class="btn-primary shrink-0">Save key</button>
          {#if editingKey[p.id]}<button type="button" class="btn-ghost" onclick={() => (editingKey[p.id] = false)}>Cancel</button>
          {:else if !p.configured}<button type="button" class="btn-ghost" onclick={() => stopAdding(p)}>Cancel</button>{/if}
        </form>
        <p class="mt-2 text-xs text-muted">{p.key_help}</p>
      {/if}
    </section>
    {/if}
  {/each}
  {#if addingCustom}
    <section class="card">
      <h3 class="mb-2 font-semibold">OpenAI-compatible server</h3>
      <ProviderForm onsaved={customSaved} oncancel={() => (addingCustom = false)} />
    </section>
  {/if}
  {#if providers}
    <div class="relative">
      <button
        class="btn-outline"
        onclick={() => (addMenu = !addMenu)}
        disabled={addingCustom}
        aria-expanded={addMenu}
      >
        <span aria-hidden="true">+</span> Add provider
      </button>
      {#if addMenu}
        <ul class="absolute z-10 mt-1 min-w-48 rounded-lg border border-line bg-surface p-1 shadow-lg">
          {#each addable as p (p.id)}
            <li><button class="w-full rounded px-3 py-2 text-left text-sm hover:bg-surface-2" onclick={() => startAdding(p)}>{p.name}</button></li>
          {/each}
          <li>
            <button
              class="w-full rounded px-3 py-2 text-left text-sm hover:bg-surface-2"
              onclick={() => ((addingCustom = true), (addMenu = false))}
            >
              OpenAI-compatible server
              <span class="block text-xs text-muted">Ollama, llama.cpp, OpenRouter…</span>
            </button>
          </li>
        </ul>
      {/if}
    </div>
  {/if}
  </div>

  {#if settings}
    <section class="card flex flex-col gap-4">
      <div class="flex items-start justify-between gap-4">
        <div>
          <div class="flex items-center gap-2 font-semibold"><Icon name="shield" size={18} class="text-ok" /> Zero data retention only</div>
          <p class="mt-1 text-sm text-muted">
            For providers that report zero data retention, only offer the models that have it.
            {#if anyCustom}Servers you add yourself are up to you.{/if}
          </p>
          {#each (providers ?? []).filter((p) => p.configured && p.zdr_note) as p (p.id)}
            <p class="mt-1 text-xs text-muted">{multiProvider ? p.name + ': ' : ''}{p.zdr_note}</p>
          {/each}
        </div>
        <Toggle checked={settings.zdr_only} label="ZDR only" onchange={(v) => saveSettings({ zdr_only: v })} />
      </div>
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

  {#if deprecatedInUse.length}
    <div class="flex items-start gap-2 rounded-xl bg-surface-2 px-4 py-3 text-sm">
      <Icon name="alert" size={18} class="mt-0.5 shrink-0 text-accent" />
      <div>
        Deprecated by {[...new Set(deprecatedInUse.map((m) => providerName(m.provider)))].join(' and ')}:
        {#each deprecatedInUse as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>{m.replaced_by ? ` (replacement: ${m.replaced_by})` : ''}{/each}.
        Consider enabling the replacement and disabling the old model.
      </div>
    </div>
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

  {#if flagged.length}
    <div class="flex items-start gap-2 rounded-xl bg-danger-soft px-4 py-3 text-sm text-danger">
      <Icon name="alert" size={18} class="mt-0.5 shrink-0" />
      <div>
        Automatically disabled:
        {#each flagged as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>
          ({m.flag === 'lost_zdr' ? 'no longer ZDR' : m.flag === 'unavailable' ? 'no longer offered' : 'not ZDR'}){/each}
      </div>
    </div>
  {/if}

  <section>
    <div class="mb-3 flex flex-wrap items-center gap-2">
      <h2 class="mr-auto font-semibold">Models <span class="text-sm font-normal text-muted">{enabledModels.length} enabled</span></h2>
      <button class="btn-outline" onclick={() => sync()} disabled={syncing || !anyConfigured} title={anyConfigured ? 'Refresh the models of every provider' : 'Add a provider first'}>
        <Icon name="refresh" size={16} /> {syncing ? 'Syncing…' : 'Sync models'}
      </button>
    </div>
    {#if models.length}
      <div class="mb-3 flex flex-col gap-2 sm:flex-row">
        <input class="input" type="search" placeholder="Filter models" bind:value={filter} />
        <select class="input sm:w-64" bind:value={show} aria-label="Which models to show">
          <option value="enabled">Enabled</option>
          <option value="zdr">{anyCustom ? 'ZDR and your own servers' : 'ZDR models (current)'}</option>
          <option value="zdr-all">{anyCustom ? 'The same, incl. deprecated' : 'ZDR models incl. deprecated'}</option>
          {#if !settings?.zdr_only}<option value="all">All models</option>{/if}
        </select>
        {#if multiProvider}
          <select class="input sm:w-48" bind:value={fromProvider} aria-label="Which provider's models to show">
            <option value="">All providers</option>
            {#each configured as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
          </select>
        {/if}
      </div>
      <ul class="divide-y divide-line rounded-xl border border-line bg-surface">
        {#each visible as m (m.id)}
          <li class="px-4 py-3">
            <div class="flex items-center gap-3">
              <button class="min-w-0 flex-1 text-left" onclick={() => (expanded = expanded === m.id ? null : m.id)}>
                <div class="truncate text-sm font-medium">{m.display_name || m.name.split('/').pop()}</div>
                <div class="truncate text-xs text-muted">{m.name}</div>
                <div class="mt-1 flex flex-wrap items-center gap-1">
                  {#if multiProvider}<span class="badge bg-surface-2 text-muted">{providerName(m.provider)}</span>{/if}
                  {#if !m.provider_configured}<span class="badge bg-surface-2 text-accent" title="Hidden from users until this provider has an API key">no key</span>{/if}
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
                checked={m.enabled}
                label={'Enable ' + m.name}
                disabled={settings?.zdr_only && !allowed(m)}
                onchange={(v) => patchModel(m, { enabled: v })}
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
                    onchange={(e) => patchModel(m, { display_name: e.currentTarget.value })}
                  />
                </div>
                {#if m.custom}
                  <ModelDetails model={m} onpatch={(body) => patchModel(m, body)} />
                  {#if m.manual}<button class="btn-ghost self-start text-danger" onclick={() => removeModel(m)}>Remove model</button>{/if}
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
                  <p class="mt-1 text-xs text-muted">As listed by {providerName(m.provider)}, updated on every model sync.</p>
                </div>
                {/if}
              </div>
            {/if}
          </li>
        {:else}
          <li class="px-4 py-6 text-center text-sm text-muted">
            No models match.
            {#if show === 'zdr' && models.some((m) => m.zdr && m.deprecated)}
              <button class="text-accent underline" onclick={() => (show = 'zdr-all')}>Show deprecated ZDR models</button>
            {/if}
          </li>
        {/each}
      </ul>
    {:else}
      <p class="rounded-xl border border-dashed border-line p-6 text-center text-sm text-muted">
        No models yet. Add a provider above; its models sync automatically.
      </p>
    {/if}
  </section>
</div>
