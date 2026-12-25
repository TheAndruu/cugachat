<script lang="ts">
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { SearchStats, SystemSettings } from '../../lib/types';

  let s = $state<SystemSettings | null>(null);
  let testing = $state(false);
  let testResult = $state<{ title: string; url: string }[] | null>(null);
  let testError = $state('');
  let stats = $state<SearchStats | null>(null);
  let statsLoading = $state(false);
  let statsError = $state('');

  api.get<SystemSettings>('/api/admin/settings').then((r) => (s = r)).catch((e) => app.error(e));

  async function save() {
    if (!s) return;
    try {
      // Only this page's fields: the server keeps the rest as they are.
      s = await api.put<SystemSettings>('/api/admin/settings', {
        web_search_enabled: s.web_search_enabled,
        searxng_url: s.searxng_url,
        search_results: s.search_results,
        max_tool_rounds: s.max_tool_rounds,
        safe_search: s.safe_search,
        fetch_enabled: s.fetch_enabled,
      });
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

  async function loadStats() {
    if (!s) return;
    statsLoading = true;
    statsError = '';
    try {
      stats = await api.get<SearchStats>('/api/admin/search/stats?searxng_url=' + encodeURIComponent(s.searxng_url));
    } catch (e) {
      stats = null;
      statsError = e instanceof Error ? e.message : String(e);
    } finally {
      statsLoading = false;
    }
  }

  // "SearxEngineAccessDeniedException" → "access denied", "curl_cffi.requests.exceptions.Timeout" → "timeout"
  function errorLabel(e: { kind: string; message: string }) {
    const k = (e.kind.split('.').pop() ?? '').replace(/^SearxEngine/, '').replace(/Exception$/, '');
    if (!k) return e.message || 'error';
    return k.replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
  }
  function secs(n: number) {
    return n ? n.toFixed(1) + 's' : '—';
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
      <div class="grid gap-3 sm:grid-cols-3">
        <div>
          <label class="label" for="rc">Results per search</label>
          <input id="rc" class="input" type="number" min="1" max="20" bind:value={s.search_results} />
        </div>
        <div>
          <label class="label" for="tr">Search rounds per reply</label>
          <input id="tr" class="input" type="number" min="1" max="20" bind:value={s.max_tool_rounds} />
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
      <p class="-mt-1 text-xs text-muted">
        Search rounds: how many times a model may search or read pages before it has to answer. Searches it makes together count as one round.
      </p>
      <div class="flex justify-end"><button class="btn-primary" onclick={save}>Save</button></div>
    </section>

    <section class="card flex flex-col gap-3">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="font-semibold">Search engines</h2>
          <p class="mt-1 text-sm text-muted">Which engines SearXNG uses and how they're doing. Counts start over when SearXNG restarts.</p>
        </div>
        <button class="btn-outline shrink-0" onclick={loadStats} disabled={statsLoading}>
          {statsLoading ? 'Loading…' : stats ? 'Refresh' : 'Show stats'}
        </button>
      </div>
      {#if statsError}<p class="text-sm text-danger">{statsError}</p>{/if}
      {#if stats}
        {#if !stats.metrics_available}
          <p class="text-xs text-muted">
            This SearXNG doesn't share usage stats (the bundled one does), so only the enabled engines are listed.
          </p>
        {/if}
        <div class="-mx-1 overflow-x-auto">
          <table class="w-full min-w-[20rem] text-left text-sm">
            <thead class="text-xs text-muted">
              <tr>
                <th class="px-1 py-1 font-medium">Engine</th>
                {#if stats.metrics_available}
                  <th class="px-1 py-1 text-right font-medium">Searches</th>
                  <th class="px-1 py-1 text-right font-medium" title="Share of searches that worked">Reliability</th>
                  <th class="px-1 py-1 text-right font-medium" title="Typical response time">Time</th>
                  <th class="px-1 py-1 text-right font-medium" title="Typical results per search">Results</th>
                {/if}
              </tr>
            </thead>
            <tbody>
              {#each stats.engines as e (e.name)}
                <tr class="border-t border-line">
                  <td class="px-1 py-1.5">
                    {e.name}{#if !e.enabled}<span class="ml-1 text-xs text-muted">(off)</span>{/if}
                    {#if e.errors.length}
                      <div class="text-xs text-danger">
                        {#each e.errors as er, i}{i ? ', ' : ''}{errorLabel(er)} ({er.percent}%){/each}
                      </div>
                    {/if}
                  </td>
                  {#if stats.metrics_available}
                    <td class="px-1 py-1.5 text-right tabular-nums">{e.requests}</td>
                    <td
                      class="px-1 py-1.5 text-right tabular-nums {e.requests && e.reliability < 80 ? 'text-danger' : ''}"
                    >{e.requests ? Math.round(e.reliability) + '%' : '—'}</td>
                    <td class="px-1 py-1.5 text-right tabular-nums">{secs(e.seconds)}</td>
                    <td class="px-1 py-1.5 text-right tabular-nums">{e.requests ? Math.round(e.results) : '—'}</td>
                  {/if}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </section>

    <section class="card flex items-start justify-between gap-4">
      <div>
        <h2 class="font-semibold">Read links</h2>
        <p class="mt-1 text-sm text-muted">
          Fetch web pages pasted into messages, up to 10 per message (and let tool-capable models open search results). Private and local network addresses are always blocked.
        </p>
      </div>
      <Toggle bind:checked={s.fetch_enabled} label="Read links" onchange={save} />
    </section>
  </div>
{/if}
