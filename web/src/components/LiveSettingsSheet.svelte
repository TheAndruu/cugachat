<script lang="ts">
  import Icon from './Icon.svelte';
  import LiveAddSource from './LiveAddSource.svelte';
  import Sheet from './Sheet.svelte';
  import Toggle from './Toggle.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import type { LiveSettings, LiveSource } from '../lib/types';
  import { siteName, soon, timeAgo } from '../lib/util';

  // onChange gets the number of sources followed after a change.
  let { onChange }: { onChange: (following: number) => void } = $props();

  let open = $state(false);
  let settings = $state<LiveSettings | null>(null);
  let topic = $state('');

  const own = $derived(settings?.sources.filter((s) => !s.suggested) ?? []);
  const suggested = $derived(settings?.sources.filter((s) => s.suggested) ?? []);

  export async function show() {
    open = true;
    settings = null;
    try {
      settings = await api.get<LiveSettings>('/api/live/settings');
    } catch (e) {
      open = false;
      app.error(e);
    }
  }

  function changed(s: LiveSettings) {
    settings = s;
    onChange(s.sources.filter((x) => x.following).length);
  }

  async function add(url: string) {
    changed(await api.post<LiveSettings>('/api/live/sources', { url }));
  }

  async function follow(s: LiveSource, on: boolean) {
    try {
      const path = '/api/live/sources/' + s.id;
      changed(on ? await api.put<LiveSettings>(path) : await api.del<LiveSettings>(path));
    } catch (e) {
      app.error(e);
      s.following = !on; // put the switch back
    }
  }

  // Asks first: the next source moves up to where this one's button was, so a
  // second press would remove that too.
  function remove(s: LiveSource) {
    if (confirm(`Remove ${s.title}?`)) follow(s, false);
  }

  async function exclude(change: { add?: string[]; remove?: string[] }) {
    try {
      const r = await api.post<{ excludes: string[] }>('/api/live/excludes', change);
      if (settings) settings.excludes = r.excludes;
      return true;
    } catch (e) {
      app.error(e);
      return false;
    }
  }

  async function addTopics(e: SubmitEvent) {
    e.preventDefault();
    // "crime, murder" is two topics.
    const add = topic.split(',').filter((t) => t.trim());
    if (add.length && (await exclude({ add }))) topic = '';
  }
</script>

{#snippet about(s: LiveSource)}
  <div class="min-w-0 flex-1">
    <div class="truncate text-sm">{s.title}</div>
    {#if s.following && s.error}
      <div class="text-xs text-danger">{s.error} {s.retry_at > Date.now() ? `Trying again ${soon(s.retry_at)} or later.` : 'Trying again at the next refresh.'}</div>
    {:else}
      <div class="truncate text-xs text-muted">
        {siteName(s.site_url || s.url)}{s.page ? ' · no feed found' : ''}{#if s.following}{s.checked_at ? ` · checked ${timeAgo(s.checked_at)}` : ' · starts at the next refresh'}{/if}
      </div>
    {/if}
  </div>
{/snippet}

<Sheet bind:open title="Live Wire settings">
  {#if !settings}
    <p class="py-6 text-center text-sm text-muted">Loading…</p>
  {:else}
    <div class="flex flex-col gap-6">
      <section>
        <h3 class="text-sm font-medium">Your sources</h3>
        <p class="mb-2 mt-0.5 text-xs text-muted">Add a news site, a blog, an RSS feed or any page that gets updates. Only you can see what you add here.</p>
        {#if own.length}
          <ul class="mb-3 divide-y divide-line">
            {#each own as s (s.id)}
              <li class="flex items-center gap-2 py-2">
                {@render about(s)}
                <button class="icon-btn size-8" onclick={() => remove(s)} aria-label="Remove {s.title}"><Icon name="trash" size={16} /></button>
              </li>
            {/each}
          </ul>
        {/if}
        <LiveAddSource added={(url) => !!settings?.sources.some((s) => s.following && s.url === url)} onAdd={add} />
      </section>

      {#if suggested.length}
        <section>
          <h3 class="text-sm font-medium">Suggested sources</h3>
          <ul class="mt-1 divide-y divide-line">
            {#each suggested as s (s.id)}
              <li class="flex items-center gap-3 py-2">
                {@render about(s)}
                <Toggle bind:checked={s.following} label={s.title} onchange={(on) => follow(s, on)} />
              </li>
            {/each}
          </ul>
        </section>
      {/if}

      <section>
        <h3 class="text-sm font-medium">Topics to leave out</h3>
        <p class="mb-2 mt-0.5 text-xs text-muted">Stories about these are skipped, whichever source they come from. This applies from the next refresh.</p>
        {#if settings.excludes.length}
          <ul class="mb-3 flex flex-wrap gap-1.5">
            {#each settings.excludes as t (t)}
              <li class="flex max-w-full items-center gap-1 rounded-full bg-surface-2 py-1 pl-3 pr-1 text-sm">
                <span class="truncate">{t}</span>
                <button class="icon-btn size-6 rounded-full" onclick={() => exclude({ remove: [t] })} aria-label="Remove {t}"><Icon name="x" size={14} /></button>
              </li>
            {/each}
          </ul>
        {/if}
        <form class="flex gap-2" onsubmit={addTopics}>
          <input class="input" bind:value={topic} placeholder="For example: crime, celebrity gossip" aria-label="Topics to leave out" />
          <button class="btn-outline shrink-0" disabled={!topic.trim()}>Add</button>
        </form>
      </section>

      <p class="text-xs text-muted">
        {#if settings.status.running}Live Wire is refreshing now.
        {:else if settings.status.next_run}Next refresh {soon(settings.status.next_run)}.
        {:else if settings.status.paused}Live Wire is paused at the moment.{/if}
        Stories are kept for a week.
      </p>
    </div>
  {/if}
</Sheet>
