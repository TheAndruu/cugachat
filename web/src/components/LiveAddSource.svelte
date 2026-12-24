<script lang="ts">
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import type { LivePreview } from '../lib/types';
  import { siteName, timeAgo } from '../lib/util';

  // Checks an address and shows what's there before anything is added.
  let { added, onAdd }: { added: (url: string) => boolean; onAdd: (url: string) => Promise<void> } = $props();

  let address = $state('');
  let checking = $state(false);
  let adding = $state('');
  let error = $state('');
  let feeds = $state<LivePreview[]>([]);
  const page = $derived(feeds.some((f) => f.page));

  async function check(e: SubmitEvent) {
    e.preventDefault();
    if (!address.trim() || checking) return;
    checking = true;
    error = '';
    feeds = [];
    try {
      feeds = (await api.post<{ feeds: LivePreview[] }>('/api/live/preview', { url: address })).feeds;
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      checking = false;
    }
  }

  async function add(f: LivePreview) {
    adding = f.url;
    error = '';
    try {
      await onAdd(f.url);
      // Done, unless the site has more feeds to pick from.
      if (feeds.length === 1) {
        feeds = [];
        address = '';
      }
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      adding = '';
    }
  }
</script>

<form class="flex gap-2" onsubmit={check}>
  <input
    class="input"
    bind:value={address}
    placeholder="Website or feed address"
    aria-label="Website or feed address"
    inputmode="url"
    autocapitalize="none"
    autocorrect="off"
    spellcheck="false"
  />
  <button class="btn-outline shrink-0" disabled={checking || !address.trim()}>{checking ? 'Checking…' : 'Check'}</button>
</form>
{#if checking}
  <p class="mt-2 text-xs text-muted">Looking for a feed and trying a few articles. This can take a minute.</p>
{/if}
{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
{#if page && feeds.length === 1}
  <p class="mt-3 text-sm text-muted">
    <span class="font-medium text-text">No RSS or Atom feed was found.</span> Live Wire can read the page itself instead and look for what's new each time. A feed
    works better, so if you know the site has one, enter the feed's own address.
  </p>
{:else if page}
  <p class="mt-3 text-sm text-muted">The feeds found here may not be about this page, so you can also follow the page itself. Add the ones you want.</p>
{:else if feeds.length > 1}
  <p class="mt-3 text-sm text-muted">This site has more than one feed. Add the ones you want.</p>
{/if}
{#each feeds as f (f.url)}
  <div class="mt-3 rounded-lg border border-line p-3">
    <div class="flex items-start gap-3">
      <div class="min-w-0 flex-1">
        <div class="text-sm font-medium">{f.title}</div>
        <div class="truncate text-xs text-muted">{f.page ? 'No feed, reads the page: ' : ''}{f.url.replace(/^https?:\/\/(www\.)?/, '') || siteName(f.url)}</div>
      </div>
      {#if added(f.url)}
        <span class="flex shrink-0 items-center gap-1 py-1 text-sm text-ok"><Icon name="check" size={16} /> Added</span>
      {:else}
        <button class="btn-primary shrink-0 py-1.5" onclick={() => add(f)} disabled={!!adding}>{adding === f.url ? 'Adding…' : 'Add'}</button>
      {/if}
    </div>
    <ul class="mt-2 flex flex-col gap-1 text-xs text-muted">
      {#each f.items as it}
        <li class="flex gap-2">
          <span class="min-w-0 flex-1 truncate">{it.title}</span>
          {#if it.published_at}<span class="shrink-0">{timeAgo(it.published_at)}</span>{/if}
        </li>
      {/each}
    </ul>
    {#if f.mixed}
      <p class="mt-2 text-xs text-muted">Some of its articles need a subscription or can't be read. Those will be skipped.</p>
    {/if}
  </div>
{/each}
