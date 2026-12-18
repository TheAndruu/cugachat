<script lang="ts">
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { SpeechKeyStatus } from '../../lib/types';

  // A speech server's optional API key. `value` is what's typed but not
  // saved yet, so the page can try it out. The key is saved for the server at
  // `baseUrl` (as typed) and never sent to another.
  let { path, label, baseUrl, value = $bindable('') }: { path: string; label: string; baseUrl: string; value?: string } = $props();

  let key = $state<SpeechKeyStatus | null>(null);
  let editing = $state(false);

  $effect(() => {
    api
      .get<SpeechKeyStatus>(path)
      .then((k) => (key = k))
      .catch((e) => app.error(e));
  });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    try {
      key = await api.put<SpeechKeyStatus>(path, { api_key: value, base_url: baseUrl });
      value = '';
      editing = false;
      app.toast('API key saved (encrypted at rest)');
    } catch (err) {
      app.error(err);
    }
  }

  async function remove() {
    if (!confirm(`Remove the ${label} server's API key?`)) return;
    try {
      await api.del(path);
      key = { configured: false };
    } catch (e) {
      app.error(e);
    }
  }
</script>

{#if key}
  <div>
    <span class="label">API key</span>
    {#if key.configured && !editing}
      <div class="flex flex-wrap items-center gap-2">
        <code class="rounded bg-surface-2 px-2 py-1 text-sm">•••• {key.last4}</code>
        <div class="flex-1"></div>
        <button class="btn-outline" onclick={() => (editing = true)}>Replace key</button>
        <button class="btn-ghost text-danger" onclick={remove}>Remove</button>
      </div>
      <p class="mt-1 text-xs text-muted">
        The key is encrypted on the server, never sent to browsers, and only used with {key.server || 'this speech server'}. To change
        servers, enter the key again or remove it.
      </p>
    {:else}
      <form onsubmit={save} class="flex flex-col gap-2 sm:flex-row">
        <input
          class="input font-mono"
          type="password"
          aria-label="API key for {label}"
          placeholder="Optional for local servers"
          bind:value
          autocomplete="off"
          required
        />
        <button class="btn-primary shrink-0">Save key</button>
        {#if editing}<button type="button" class="btn-ghost" onclick={() => ((editing = false), (value = ''))}>Cancel</button>{/if}
      </form>
      <p class="mt-1 text-xs text-muted">Sent as <code>Authorization: Bearer …</code>. Leave empty if the server needs none.</p>
    {/if}
  </div>
{/if}
