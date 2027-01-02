<script lang="ts">
  import ChatActions from './ChatActions.svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { link, router } from '../lib/router.svelte';
  import type { Conversation, SearchHit } from '../lib/types';
  import { dayGroup, snippetHtml } from '../lib/util';

  let query = $state('');
  let hits = $state<SearchHit[] | null>(null);
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  let actions: ReturnType<typeof ChatActions> | undefined = $state();

  const activeId = $derived(router.route.name === 'chat' ? router.route.id : undefined);
  const onFolders = $derived(router.route.name === 'folders' || router.route.name === 'folder');
  const onLive = $derived(router.route.name === 'live');
  const pinned = $derived(app.conversations.filter((c) => c.pinned));
  const recent = $derived(app.conversations.filter((c) => !c.pinned));
  const folderNames = $derived(new Map(app.folders.map((f) => [f.id, f.name])));
  // Only the most recent chats are listed, to keep the list short; older
  // ones are found with search. Chats in folders stay here too (with their
  // folder shown on the row), alongside the Folders page. Pinned chats are
  // always listed, and so are the open chat and any chat changed from a
  // chat's options this session: pinning or moving keeps a chat's place by
  // date, so an old chat unpinned or taken out of a folder would otherwise
  // vanish right after.
  const RECENT_LIMIT = 20;
  const shown = $derived(recent.filter((c, i) => i < RECENT_LIMIT || c.id === activeId || app.changedChats.has(c.id)));
  const groups = $derived.by(() => {
    const out: { label: string; items: Conversation[] }[] = [];
    for (const c of shown) {
      const label = dayGroup(c.updated_at);
      const g = out[out.length - 1];
      if (g && g.label === label) g.items.push(c);
      else out.push({ label, items: [c] });
    }
    return out;
  });

  function onSearch() {
    clearTimeout(searchTimer);
    if (!query.trim()) {
      hits = null;
      return;
    }
    searchTimer = setTimeout(async () => {
      try {
        hits = await api.get<SearchHit[]>('/api/search?q=' + encodeURIComponent(query));
      } catch (e) {
        app.error(e);
      }
    }, 250);
  }

  function close() {
    app.sidebarOpen = false;
  }

  function openHit(h: SearchHit) {
    router.focusMessage = h.message_id ?? null;
    router.go('/c/' + h.conversation_id);
    close();
  }
</script>

{#snippet convRow(c: Conversation)}
  {const folderName = $derived(c.folder_id !== null ? folderNames.get(c.folder_id) : undefined)}
  <div class="group relative flex items-center rounded-lg {activeId === c.id ? 'bg-surface-3' : 'hover:bg-surface-2'}">
    <a href={'/c/' + c.id} {@attach link} onclick={close} class="min-w-0 flex-1 py-2 pl-3 pr-1">
      <span class="block truncate text-sm">{c.title || 'New chat'}</span>
      {#if folderName}
        <span class="mt-0.5 flex items-center gap-1 text-xs text-muted">
          <Icon name="folder" size={12} class="shrink-0" />
          <span class="truncate">{folderName}</span>
        </span>
      {/if}
    </a>
    <button
      class="icon-btn size-8 opacity-100 sm:opacity-0 sm:group-hover:opacity-100 {activeId === c.id ? 'sm:opacity-100' : ''}"
      onclick={() => actions?.show(c)}
      aria-label="Chat options"
    >
      <Icon name="dots" size={18} />
    </button>
  </div>
{/snippet}

<nav class="safe-top flex h-full flex-col bg-surface-2/60">
  <div class="flex items-center gap-2 p-3 pb-2">
    <a href="/" {@attach link} onclick={close} class="btn-primary flex-1">
      <Icon name="plus" size={18} /> New chat
    </a>
  </div>
  <div class="px-3 pb-2">
    <div class="relative">
      <Icon name="search" size={16} class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted" />
      <input class="input pl-9" type="search" placeholder="Search chats" bind:value={query} oninput={onSearch} />
    </div>
  </div>

  <div class="min-h-0 flex-1 overflow-y-auto px-2 scroll-thin">
    <div class="flex min-h-full flex-col">
      <div>
        {#if hits !== null}
          {#if hits.length === 0}
            <p class="px-3 py-6 text-center text-sm text-muted">No matches</p>
          {/if}
          {#each hits as h (h.conversation_id)}
            <button class="block w-full rounded-lg px-3 py-2 text-left hover:bg-surface-2" onclick={() => openHit(h)}>
              <div class="truncate text-sm font-medium">{h.title || 'New chat'}</div>
              {#if h.snippet}
                <div class="line-clamp-2 text-xs text-muted">{@html snippetHtml(h.snippet)}</div>
              {/if}
            </button>
          {/each}
        {:else}
          {#if app.config?.live_enabled}
            <a
              href="/live"
              {@attach link}
              onclick={close}
              class="mt-1 flex items-center gap-3 rounded-lg px-3 py-2 text-sm {onLive ? 'bg-surface-3' : 'hover:bg-surface-2'}"
            >
              <Icon name="zap" size={18} class="text-muted" />
              <span class="flex-1">Live Wire</span>
            </a>
          {/if}
          <a
            href="/folders"
            {@attach link}
            onclick={close}
            class="mt-1 flex items-center gap-3 rounded-lg px-3 py-2 text-sm {onFolders ? 'bg-surface-3' : 'hover:bg-surface-2'}"
          >
            <Icon name="folder" size={18} class="text-muted" />
            <span class="flex-1">Folders</span>
            {#if app.folders.length}<span class="text-xs text-muted">{app.folders.length}</span>{/if}
          </a>

          {#if pinned.length}
            <div class="px-3 pb-1 pt-4 text-xs font-medium text-muted">Pinned</div>
            {#each pinned as c (c.id)}{@render convRow(c)}{/each}
          {/if}

          {#each groups as g (g.label)}
            <div class="px-3 pb-1 pt-4 text-xs font-medium text-muted">{g.label}</div>
            {#each g.items as c (c.id)}{@render convRow(c)}{/each}
          {/each}

          {#if recent.length > shown.length}
            <p class="px-3 pb-1 pt-3 text-xs text-muted">Older chats: use search to find them.</p>
          {/if}

          {#if app.conversations.length === 0}
            <p class="px-3 py-8 text-center text-sm text-muted">Your chats will show up here.</p>
          {/if}
        {/if}
      </div>

      <!-- Rarely used, so they scroll with the chats instead of taking up a
           fixed strip of the screen (most of it, on a phone on its side). -->
      <div class="safe-bottom mt-auto border-t border-line pt-2">
        {#if app.isAdmin}
          <a href="/admin" {@attach link} onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
            <Icon name="shield" size={18} class="text-muted" /> Admin
          </a>
        {/if}
        <a href="/settings" {@attach link} onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
          <Icon name="settings" size={18} class="text-muted" />
          <span class="flex-1">Settings</span>
          <span class="truncate text-xs text-muted">{app.user?.display_name || app.user?.username}</span>
        </a>
        <a href="/trash" {@attach link} onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
          <Icon name="trash" size={18} class="text-muted" /> Trash
        </a>
      </div>
    </div>
  </div>
</nav>

<ChatActions bind:this={actions} />
