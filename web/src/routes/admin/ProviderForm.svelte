<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { ProviderStatus } from '../../lib/types';

  // Adds an OpenAI-compatible server, or edits a saved one.
  let { provider, onsaved, oncancel }: { provider?: ProviderStatus; onsaved: (p: ProviderStatus) => void; oncancel: () => void } = $props();

  const uid = $props.id();
  let name = $state(untrack(() => provider?.name ?? ''));
  let baseUrl = $state(untrack(() => provider?.base_url ?? ''));
  let key = $state('');
  let removeKey = $state(false);
  let saving = $state(false);
  let testing = $state(false);
  let result = $state<{ ok: boolean; text: string } | null>(null);

  const body = () => ({ name, base_url: baseUrl, api_key: key.trim(), remove_key: removeKey });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    try {
      onsaved(
        provider
          ? await api.patch<ProviderStatus>(`/api/admin/providers/${provider.id}`, body())
          : await api.post<ProviderStatus>('/api/admin/providers', body()),
      );
    } catch (err) {
      app.error(err);
    } finally {
      saving = false;
    }
  }

  async function test() {
    testing = true;
    result = null;
    try {
      const r = await api.post<{ models: number; has_list: boolean; ms: number }>('/api/admin/providers/test', {
        ...body(),
        id: provider?.id ?? '',
      });
      result = r.has_list
        ? { ok: true, text: `✓ Connected in ${r.ms} ms: ${r.models} ${r.models === 1 ? 'model' : 'models'} listed` }
        : {
            ok: false,
            text: 'The server answered, but there is no model list at this address. Check the base URL, which usually ends in /v1. If it’s right, save it and add models by name.',
          };
    } catch (err) {
      result = { ok: false, text: err instanceof Error ? err.message : String(err) };
    } finally {
      testing = false;
    }
  }
</script>

<form onsubmit={save} class="flex flex-col gap-3">
  <div>
    <label class="label" for="{uid}-name">Name</label>
    <input id="{uid}-name" class="input" bind:value={name} placeholder="Ollama" maxlength="40" autocomplete="off" required />
    <p class="mt-1 text-xs text-muted">Shown next to its models in the model picker.</p>
  </div>
  <div>
    <label class="label" for="{uid}-url">Base URL</label>
    <input
      id="{uid}-url"
      class="input font-mono"
      type="url"
      bind:value={baseUrl}
      placeholder="http://192.168.1.50:11434/v1"
      autocomplete="off"
      required
    />
    <p class="mt-1 text-xs text-muted">
      The part before <code>/chat/completions</code>, usually ending in <code>/v1</code>. For a server on the same computer, use that
      computer's network address: in Docker, <code>localhost</code> is CugaChat itself.
    </p>
  </div>
  <div>
    <label class="label" for="{uid}-key">API key</label>
    <input
      id="{uid}-key"
      class="input font-mono"
      type="password"
      bind:value={key}
      disabled={removeKey}
      placeholder={provider?.has_key ? `Saved${provider.last4 ? ' (•••• ' + provider.last4 + ')' : ''}. Type to replace it` : 'Optional for local servers'}
      autocomplete="off"
    />
    <p class="mt-1 text-xs text-muted">
      Encrypted on the server, never sent to browsers, and only used with this provider.
      {#if provider?.has_key}To move to another server, enter the key again or remove it.{/if}
    </p>
    {#if provider?.has_key}
      <label class="mt-2 flex items-center gap-2 text-sm">
        <input type="checkbox" bind:checked={removeKey} onchange={() => (key = '')} /> Remove the saved key
      </label>
    {/if}
  </div>
  {#if result}<p class="text-sm {result.ok ? 'text-ok' : 'text-danger'}" role="status">{result.text}</p>{/if}
  <div class="flex flex-wrap items-center gap-2">
    <button class="btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
    <button type="button" class="btn-outline" onclick={test} disabled={testing || !baseUrl.trim()}>{testing ? 'Testing…' : 'Test'}</button>
    <button type="button" class="btn-ghost" onclick={oncancel}>Cancel</button>
  </div>
</form>
