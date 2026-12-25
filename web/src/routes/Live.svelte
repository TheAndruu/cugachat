<script lang="ts">
  import PageLayout from './PageLayout.svelte';
  import Icon from '../components/Icon.svelte';
  import LiveEntryCard from '../components/LiveEntryCard.svelte';
  import LiveSettingsSheet from '../components/LiveSettingsSheet.svelte';
  import Sheet from '../components/Sheet.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { router } from '../lib/router.svelte';
  import type { LiveEntry, LiveFeed } from '../lib/types';
  import { soon } from '../lib/util';

  let feed = $state<LiveFeed | null>(null);
  let failed = $state('');
  let loadingMore = $state(false);
  let moreFailed = $state(false);
  let top: HTMLDivElement | undefined = $state();
  let settings: ReturnType<typeof LiveSettingsSheet> | undefined = $state();

  async function load(quiet = false) {
    try {
      feed = await api.get<LiveFeed>('/api/live');
      failed = '';
      app.liveUnread = 0;
      if (feed.entries.length) await api.post('/api/live/opened');
    } catch (e) {
      if (!feed) failed = e instanceof Error ? e.message : String(e);
      else if (!quiet) app.error(e);
    }
  }
  if (app.config?.live_enabled) load();

  async function loadMore() {
    if (!feed?.more || loadingMore) return;
    loadingMore = true;
    moreFailed = false;
    try {
      const next = await api.get<LiveFeed>('/api/live?before=' + feed.entries[feed.entries.length - 1].id);
      feed.entries.push(...next.entries);
      feed.more = next.more;
    } catch {
      moreFailed = true;
    } finally {
      loadingMore = false;
    }
  }

  /** Svelte action: load the next page once the end of the list is near. */
  function nearEnd(node: HTMLElement) {
    const o = new IntersectionObserver((e) => e.some((x) => x.isIntersecting) && loadMore());
    o.observe(node);
    return { destroy: () => o.disconnect() };
  }

  async function showNew() {
    await load();
    top?.scrollIntoView();
  }

  // Someone waiting for their first stories sees them arrive.
  $effect(() => {
    if (!feed?.following || feed.entries.length) return;
    const look = () => document.visibilityState === 'visible' && load(true);
    if (app.liveUnread) look(); // they're here
    const t = setInterval(look, feed.status.running ? 10_000 : 60_000);
    return () => clearInterval(t);
  });

  // The model gets the articles themselves through the links, or the summary
  // if reading links is turned off.
  function ask(e: LiveEntry) {
    const links = e.links.slice(0, 5).map((l) => l.url);
    const details = app.config?.fetch_enabled ? links : [e.summary, '', ...links];
    app.draft = `Tell me more about this story: ${e.title}\n\n${details.join('\n')}`;
    router.go('/');
  }

  // --- excluding a topic ---
  let excluding = $state<LiveEntry | null>(null);
  let excludeOpen = $state(false);
  let topic = $state('');
  function startExclude(e: LiveEntry) {
    excluding = e;
    topic = '';
    excludeOpen = true;
  }
  async function exclude(t: string) {
    t = t.trim();
    if (!t) return;
    try {
      await api.post('/api/live/excludes', { add: [t] });
      excludeOpen = false;
      app.toast(`New stories about “${t}” will be left out`);
    } catch (e) {
      app.error(e);
    }
  }
</script>

<PageLayout title="Live Wire">
  {#snippet actions()}
    {#if app.config?.live_enabled}
      <button class="btn-ghost" onclick={() => settings?.show()}><Icon name="settings" size={18} /> Settings</button>
    {/if}
  {/snippet}

  {#if !app.config?.live_enabled}
    <p class="py-16 text-center text-muted">Live Wire is turned off.</p>
  {:else if failed}
    <div class="flex flex-col items-center gap-3 py-16 text-center text-muted">
      <p>{failed}</p>
      <button class="btn-outline" onclick={() => load()}>Try again</button>
    </div>
  {:else if !feed}
    <p class="py-16 text-center text-muted">Loading…</p>
  {:else}
    <div class="mx-auto flex max-w-xl flex-col gap-4" bind:this={top}>
      {#if feed.status.paused}
        <div class="flex items-start gap-2 rounded-xl bg-surface-2 px-4 py-3 text-sm">
          <Icon name="alert" size={18} class="mt-0.5 shrink-0 text-accent" />
          <p>Live Wire is paused, so no new stories are coming in. {app.isAdmin ? feed.status.paused : 'Ask your admin to check it.'}</p>
        </div>
      {/if}
      {#if app.liveUnread && feed.entries.length}
        <button class="btn-primary sticky top-2 z-10 self-center rounded-full shadow-lg" onclick={showNew}>
          Show {app.liveUnread} new {app.liveUnread === 1 ? 'story' : 'stories'}
        </button>
      {/if}

      {#if feed.following === 0 && feed.entries.length === 0}
        <div class="flex flex-col items-center gap-3 py-16 text-center text-muted">
          <Icon name="zap" size={32} />
          <p class="font-medium text-text">Pick what you want to follow</p>
          <p class="max-w-sm text-sm">Add news sites and feeds you like. Live Wire checks them through the day and sums up what's new here.</p>
          <button class="btn-primary" onclick={() => settings?.show()}><Icon name="settings" size={18} /> Live Wire settings</button>
        </div>
      {:else if feed.entries.length === 0}
        <div class="flex flex-col items-center gap-3 py-16 text-center text-muted">
          <Icon name="zap" size={32} />
          {#if feed.status.running}
            <p class="font-medium text-text">Checking your sources…</p>
            <p class="max-w-sm text-sm">Stories show up here when they're ready, usually within a few minutes.</p>
          {:else}
            <p class="font-medium text-text">No stories yet</p>
            {#if feed.status.next_run}<p class="max-w-sm text-sm">Your sources will be checked {soon(feed.status.next_run)}.</p>{/if}
          {/if}
        </div>
      {/if}

      {#each feed.entries as e (e.id)}
        <LiveEntryCard entry={e} onAsk={() => ask(e)} onExclude={() => startExclude(e)} />
      {/each}

      {#if feed.more}
        <!-- Reaches up into the list, so the next page is there in time. The
             key makes a new one after each page, in case it's still in view. -->
        <div class="relative">
          {#key feed.entries.length}
            <div use:nearEnd class="pointer-events-none absolute bottom-0 h-[1000px] w-px"></div>
          {/key}
          <div class="py-2 text-center text-sm text-muted">
            {#if moreFailed}<button class="btn-outline" onclick={loadMore}>Load more</button>{:else}Loading…{/if}
          </div>
        </div>
      {:else if feed.entries.length}
        <p class="py-4 text-center text-xs text-muted">That's everything from the last week.</p>
      {/if}
    </div>
  {/if}
</PageLayout>

<LiveSettingsSheet
  bind:this={settings}
  onChange={(n) => {
    if (feed) feed.following = n;
  }}
/>

<Sheet bind:open={excludeOpen} title="Exclude a topic">
  <p class="text-sm text-muted">New stories about it will be left out of your feed. You can undo this in Live Wire settings.</p>
  {#if excluding?.topics.length}
    <div class="mt-3 flex flex-wrap gap-2">
      {#each excluding.topics as t}
        <button class="btn-outline rounded-full" onclick={() => exclude(t)}>{t}</button>
      {/each}
    </div>
  {/if}
  <form
    class="mt-3 flex gap-2"
    onsubmit={(e) => {
      e.preventDefault();
      exclude(topic);
    }}
  >
    <input class="input" bind:value={topic} placeholder="Another topic" aria-label="Another topic" maxlength="100" />
    <button class="btn-primary shrink-0" disabled={!topic.trim()}>Exclude</button>
  </form>
</Sheet>
