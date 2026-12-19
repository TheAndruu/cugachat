<script lang="ts">
  import type { Snippet } from 'svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import { kindOf, otherKind } from '../../lib/providerKinds';
  import type { AdminModel, ProviderStatus } from '../../lib/types';
  import OpenRouterPrivacy from './OpenRouterPrivacy.svelte';
  import ProviderForm from './ProviderForm.svelte';

  // The card for an OpenAI-compatible server the admin added.
  let {
    provider,
    onsaved,
    onremoved,
    onmodeladded,
    models,
  }: {
    provider: ProviderStatus;
    onsaved: (p: ProviderStatus) => void;
    onremoved: () => void;
    onmodeladded: (m: AdminModel) => void;
    models: Snippet<[footer: Snippet]>; // the model list, with this card's footer
  } = $props();

  const kind = $derived(kindOf(provider.kind));
  let editing = $state(false);
  let status = $state<'checking' | 'online' | 'offline'>('checking');
  let problem = $state('');
  let modelName = $state('');

  // Looks again whenever the provider is saved or synced.
  $effect(() => {
    const id = provider.id;
    let stale = false;
    status = 'checking';
    api
      .post('/api/admin/providers/test', { id })
      .then(() => !stale && ((status = 'online'), (problem = '')))
      .catch((e) => !stale && ((status = 'offline'), (problem = e instanceof Error ? e.message : String(e))));
    return () => (stale = true);
  });

  async function remove() {
    if (!confirm(`Remove ${provider.name} and its models? Chats that used them are kept and continue with another model.`)) return;
    try {
      await api.del(`/api/admin/providers/${provider.id}`);
      onremoved();
    } catch (e) {
      app.error(e);
    }
  }

  async function addModel(e: SubmitEvent) {
    e.preventDefault();
    try {
      onmodeladded(await api.post<AdminModel>('/api/admin/models', { provider: provider.id, name: modelName }));
      modelName = '';
    } catch (err) {
      app.error(err);
    }
  }
</script>

{#snippet addByName()}
  <details class="text-sm">
    <summary class="cursor-pointer text-muted">Add a model by name</summary>
    <form onsubmit={addModel} class="mt-2 flex gap-2">
      <input class="input font-mono" aria-label="Model name" placeholder="llama3.2:3b" bind:value={modelName} autocomplete="off" required />
      <button class="btn-outline shrink-0">Add</button>
    </form>
    <p class="mt-1 text-xs text-muted">Only needed if the server doesn't list its models.</p>
  </details>
{/snippet}

<section class="card">
  <div class="mb-2 flex items-center justify-between gap-2">
    <h3 class="min-w-0 truncate font-semibold">
      {provider.name}{#if kind !== otherKind && kind.name !== provider.name}<span class="ml-2 text-xs font-normal text-muted">{kind.name}</span>{/if}
    </h3>
    {#if status === 'online'}<span class="badge bg-accent-soft text-ok">connected</span>
    {:else if status === 'offline'}<span class="badge bg-danger-soft text-danger">not available</span>
    {:else}<span class="badge bg-surface-2 text-muted">checking…</span>{/if}
  </div>
  {#if editing}
    <ProviderForm
      {kind}
      {provider}
      onsaved={(p) => {
        editing = false;
        onsaved(p);
      }}
      oncancel={() => (editing = false)}
    />
  {:else}
    <div class="flex flex-wrap items-center gap-2">
      <code class="min-w-0 break-all rounded bg-surface-2 px-2 py-1 text-sm">{provider.base_url}</code>
      <span class="text-xs text-muted">{provider.has_key ? (provider.last4 ? `key •••• ${provider.last4}` : 'key saved') : 'no key'}</span>
      <div class="flex-1"></div>
      <button class="btn-outline" onclick={() => (editing = true)}>Edit</button>
      <button class="btn-ghost text-danger" onclick={remove}>Remove</button>
    </div>
    {#if problem}<p class="mt-2 text-sm text-danger">{problem}</p>{/if}
    {#if kind.id === 'openrouter'}<div class="mt-2"><OpenRouterPrivacy /></div>{/if}
  {/if}
  {@render models(addByName)}
</section>
