<script lang="ts">
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { SystemSettings } from '../../lib/types';

  let s = $state<SystemSettings | null>(null);
  let testing = $state(false);
  let testResult = $state<{ title: string; url: string }[] | null>(null);
  let testError = $state('');

  api.get<SystemSettings>('/api/admin/settings').then((r) => (s = r)).catch((e) => app.error(e));

  async function save() {
    if (!s) return;
    try {
      s = await api.put<SystemSettings>('/api/admin/settings', s);
      await app.loadBootstrap();
      app.toast('Saved');
    } catch (e) {
      app.error(e);
    }
  }

  async function test() {
    if (!s) return;
    testing = true;
    testResult = null;
    testError = '';
    try {
      testResult = await api.post('/api/admin/search/test', { query: 'zero data retention', searxng_url: s.searxng_url });
    } catch (e) {
      testError = e instanceof Error ? e.message : String(e);
    } finally {
      testing = false;
    }
  }
</script>

{#if s}
  <div class="flex flex-col gap-4">
    <section class="card flex flex-col gap-4">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="font-semibold">Web search</h2>
          <p class="mt-1 text-sm text-muted">Adds a search toggle to the composer. Searches go through your own SearXNG instance.</p>
        </div>
        <Toggle bind:checked={s.web_search_enabled} label="Web search" onchange={save} />
      </div>
      <div>
        <label class="label" for="sx">SearXNG URL</label>
        <div class="flex gap-2">
          <input id="sx" class="input font-mono" bind:value={s.searxng_url} placeholder="http://searxng:8080" />
          <button class="btn-outline shrink-0" onclick={test} disabled={testing}>{testing ? 'Testing…' : 'Test'}</button>
        </div>
        <p class="mt-1 text-xs text-muted">With the bundled compose file this is <code>http://searxng:8080</code>.</p>
        {#if testError}<p class="mt-2 text-sm text-danger">{testError}</p>{/if}
        {#if testResult}
          <div class="mt-2 rounded-lg bg-surface-2 p-3 text-sm">
            <p class="mb-1 text-ok">✓ {testResult.length} results</p>
            {#each testResult as r}<div class="truncate text-xs text-muted">{r.title} · {r.url}</div>{/each}
          </div>
        {/if}
      </div>
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="label" for="rc">Results per search</label>
          <input id="rc" class="input" type="number" min="1" max="20" bind:value={s.search_results} />
        </div>
        <div>
          <label class="label" for="ss">Safe search</label>
          <select id="ss" class="input" bind:value={s.safe_search}>
            <option value={0}>Off</option>
            <option value={1}>Moderate</option>
            <option value={2}>Strict</option>
          </select>
        </div>
      </div>
      <div class="flex justify-end"><button class="btn-primary" onclick={save}>Save</button></div>
    </section>

    <section class="card flex items-start justify-between gap-4">
      <div>
        <h2 class="font-semibold">Read links</h2>
        <p class="mt-1 text-sm text-muted">
          Fetch web pages pasted into messages (and let tool-capable models open search results). Private and local network addresses are always blocked.
        </p>
      </div>
      <Toggle bind:checked={s.fetch_enabled} label="Read links" onchange={save} />
    </section>
  </div>
{/if}
