<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { AdminModel, SystemSettings } from '../../lib/types';

  interface ProviderInfo {
    configured: boolean;
    last4?: string;
    updated_at?: number;
  }

  let provider = $state<ProviderInfo | null>(null);
  let models = $state<AdminModel[]>([]);
  let settings = $state<SystemSettings | null>(null);
  let keyInput = $state('');
  let editingKey = $state(false);
  let syncing = $state(false);
  let filter = $state('');
  let show = $state<'enabled' | 'zdr' | 'zdr-all' | 'all'>('zdr');
  let expanded = $state<number | null>(null);

  const visible = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    return models
      .filter((m) => m.available || m.enabled)
      .filter((m) =>
        show === 'enabled' ? m.enabled : show === 'zdr' ? m.zdr && !m.deprecated : show === 'zdr-all' ? m.zdr : true,
      )
      .filter((m) => !q || m.name.toLowerCase().includes(q) || m.display_name.toLowerCase().includes(q))
      .sort((a, b) => Number(b.enabled) - Number(a.enabled) || a.name.localeCompare(b.name));
  });
  const enabledModels = $derived(models.filter((m) => m.enabled));
  const flagged = $derived(models.filter((m) => m.flag && !m.enabled));
  const deprecatedInUse = $derived(models.filter((m) => m.enabled && m.deprecated));

  async function load() {
    try {
      [provider, models, settings] = await Promise.all([
        api.get<ProviderInfo>('/api/admin/provider'),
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

  async function saveKey(e: SubmitEvent) {
    e.preventDefault();
    try {
      provider = await api.put<ProviderInfo>('/api/admin/provider', { api_key: keyInput });
      keyInput = '';
      editingKey = false;
      app.toast('API key saved (encrypted at rest)');
      if (models.length === 0) await sync();
    } catch (err) {
      app.error(err);
    }
  }

  async function removeKey() {
    if (!confirm('Remove the DeepInfra key? Chats will stop working until a new key is added.')) return;
    await api.del('/api/admin/provider').catch((e) => app.error(e));
    provider = { configured: false };
  }

  async function sync() {
    syncing = true;
    try {
      const r = await api.post<{ total: number; added: number; auto_disabled: string[] }>('/api/admin/models/sync');
      models = await api.get<AdminModel[]>('/api/admin/models');
      let msg = `Synced ${r.total} models (${r.added} new).`;
      if (r.auto_disabled.length) msg += ` Disabled: ${r.auto_disabled.join(', ')}`;
      app.toast(msg, r.auto_disabled.length ? 'error' : 'info');
      await app.loadBootstrap();
    } catch (e) {
      app.error(e);
    } finally {
      syncing = false;
    }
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

  function price(c: number) {
    const d = c / 100;
    if (d === 0) return '—';
    // Small prices need more digits: $0.098, $0.003.
    return '$' + (d >= 1 ? d.toFixed(2) : Number(d.toPrecision(2)).toString());
  }
  function ctx(n: number) {
    return n >= 1000 ? Math.round(n / 1000) + 'k' : String(n || '—');
  }
</script>

<div class="flex flex-col gap-4">
  <section class="card">
    <div class="mb-2 flex items-center justify-between">
      <h2 class="font-semibold">DeepInfra</h2>
      {#if provider?.configured}<span class="badge bg-accent-soft text-ok">connected</span>{/if}
    </div>
    {#if provider?.configured && !editingKey}
      <div class="flex flex-wrap items-center gap-2">
        <code class="rounded bg-surface-2 px-2 py-1 text-sm">•••• {provider.last4}</code>
        <div class="flex-1"></div>
        <button class="btn-outline" onclick={() => (editingKey = true)}>Replace key</button>
        <button class="btn-ghost text-danger" onclick={removeKey}>Remove</button>
      </div>
      <p class="mt-2 text-xs text-muted">The key is encrypted on the server and never sent to browsers.</p>
    {:else if provider}
      <form onsubmit={saveKey} class="flex flex-col gap-2 sm:flex-row">
        <input class="input font-mono" type="password" placeholder="DeepInfra API key" bind:value={keyInput} autocomplete="off" required />
        <button class="btn-primary shrink-0">Save key</button>
        {#if editingKey}<button type="button" class="btn-ghost" onclick={() => (editingKey = false)}>Cancel</button>{/if}
      </form>
      <p class="mt-2 text-xs text-muted">Create one at deepinfra.com → Dashboard → API keys.</p>
    {/if}
  </section>

  {#if settings}
    <section class="card flex flex-col gap-4">
      <div class="flex items-start justify-between gap-4">
        <div>
          <div class="flex items-center gap-2 font-semibold"><Icon name="shield" size={18} class="text-ok" /> Zero data retention only</div>
          <p class="mt-1 text-sm text-muted">
            Only models DeepInfra hosts itself with ZDR (prompts are processed in memory and never stored). Partner-served models are hidden.
          </p>
        </div>
        <Toggle checked={settings.zdr_only} label="ZDR only" onchange={(v) => saveSettings({ zdr_only: v })} />
      </div>
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="label" for="dm">Default model for new chats</label>
          <select id="dm" class="input" value={settings.default_model_id} onchange={(e) => saveSettings({ default_model_id: Number(e.currentTarget.value) })}>
            <option value={0}>First enabled model</option>
            {#each enabledModels as m (m.id)}<option value={m.id}>{m.display_name || m.name}</option>{/each}
          </select>
        </div>
        <div>
          <label class="label" for="tm">Model for chat titles</label>
          <select id="tm" class="input" value={settings.title_model_id} onchange={(e) => saveSettings({ title_model_id: Number(e.currentTarget.value) })}>
            <option value={0}>Same as the chat</option>
            {#each enabledModels as m (m.id)}<option value={m.id}>{m.display_name || m.name}</option>{/each}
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
        DeepInfra has deprecated:
        {#each deprecatedInUse as m, i (m.id)}{i ? ', ' : ''}<b>{m.display_name || m.name}</b>{m.replaced_by ? ` (replacement: ${m.replaced_by})` : ''}{/each}.
        Consider enabling the replacement and disabling the old model.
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
      <button class="btn-outline" onclick={sync} disabled={syncing}><Icon name="refresh" size={16} /> {syncing ? 'Syncing…' : 'Sync from DeepInfra'}</button>
    </div>
    {#if models.length}
      <div class="mb-3 flex flex-col gap-2 sm:flex-row">
        <input class="input" type="search" placeholder="Filter models" bind:value={filter} />
        <select class="input sm:w-64" bind:value={show} aria-label="Which models to show">
          <option value="enabled">Enabled</option>
          <option value="zdr">ZDR models (current)</option>
          <option value="zdr-all">ZDR models incl. deprecated</option>
          {#if !settings?.zdr_only}<option value="all">All models</option>{/if}
        </select>
      </div>
      <ul class="divide-y divide-line rounded-xl border border-line bg-surface">
        {#each visible as m (m.id)}
          <li class="px-4 py-3">
            <div class="flex items-center gap-3">
              <button class="min-w-0 flex-1 text-left" onclick={() => (expanded = expanded === m.id ? null : m.id)}>
                <div class="truncate text-sm font-medium">{m.display_name || m.name.split('/').pop()}</div>
                <div class="truncate text-xs text-muted">{m.name}</div>
                <div class="mt-1 flex flex-wrap items-center gap-1">
                  {#if m.zdr}<span class="badge bg-accent-soft text-ok" title="Zero data retention">ZDR</span>{:else}<span class="badge bg-danger-soft text-danger">no ZDR</span>{/if}
                  {#if m.supports_vision}<span class="badge bg-surface-2 text-muted">vision</span>{/if}
                  {#if m.supports_tools}<span class="badge bg-surface-2 text-muted">tools</span>{/if}
                  {#if m.deprecated}<span class="badge bg-surface-2 text-accent">deprecated</span>{/if}
                  <span class="text-[11px] text-muted">{ctx(m.context_length)} ctx · {#if m.cached_input_cents_per_mtok}{price(m.cached_input_cents_per_mtok)} cached · {/if}{price(m.input_cents_per_mtok)} in / {price(m.output_cents_per_mtok)} out per 1M</span>
                  {#if m.discount > 0}<span class="badge bg-accent-soft text-ok" title="DeepInfra discount, already included in the prices shown">{Math.round(m.discount * 100)}% off</span>{/if}
                </div>
              </button>
              <Toggle
                checked={m.enabled}
                label={'Enable ' + m.name}
                disabled={settings?.zdr_only && !m.zdr}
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
                <div class="flex items-center justify-between text-sm">
                  <span>Supports web search tools</span>
                  <Toggle checked={m.supports_tools} label="Tools" onchange={(v) => patchModel(m, { supports_tools: v })} />
                </div>
                <div class="flex items-center justify-between text-sm">
                  <span>Accepts images</span>
                  <Toggle checked={m.supports_vision} label="Vision" onchange={(v) => patchModel(m, { supports_vision: v })} />
                </div>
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
        No models yet. Save your API key, then sync.
      </p>
    {/if}
  </section>
</div>
