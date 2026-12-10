<script lang="ts">
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { link, router } from '../lib/router.svelte';
  import type { Conversation, Folder, SearchHit } from '../lib/types';
  import { SvelteSet } from 'svelte/reactivity';
  import { dayGroup, snippetHtml } from '../lib/util';

  let query = $state('');
  let hits = $state<SearchHit[] | null>(null);
  let searchTimer: ReturnType<typeof setTimeout> | undefined;
  let collapsed = $state<Record<number, boolean>>(JSON.parse(localStorage.getItem('collapsedFolders') || '{}'));

  // action sheets
  let actionConv = $state<Conversation | null>(null);
  let actionOpen = $state(false);
  let renameValue = $state('');
  let mode = $state<'menu' | 'rename' | 'move'>('menu');
  let folderSheet = $state(false);
  let folderEditing = $state<Folder | null>(null);
  let folderName = $state('');

  const activeId = $derived(router.route.name === 'chat' ? router.route.id : undefined);
  const pinned = $derived(app.conversations.filter((c) => c.pinned));
  const unfiled = $derived(app.conversations.filter((c) => !c.pinned && c.folder_id === null));
  // Only the most recent loose chats are listed, to keep the list short;
  // older ones are found with search. Pinned and foldered chats are always
  // listed, and so are the open chat and any chat changed here this session:
  // pinning or moving keeps a chat's place by date, so an old chat taken out
  // of a folder would otherwise vanish right after the move.
  const RECENT_LIMIT = 20;
  const kept = new SvelteSet<string>();
  const shown = $derived(unfiled.filter((c, i) => i < RECENT_LIMIT || c.id === activeId || kept.has(c.id)));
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
  const byFolder = $derived.by(() => {
    const m = new Map<number, Conversation[]>();
    for (const c of app.conversations) {
      if (c.pinned || c.folder_id === null) continue;
      if (!m.has(c.folder_id)) m.set(c.folder_id, []);
      m.get(c.folder_id)!.push(c);
    }
    return m;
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

  function toggleFolder(id: number) {
    collapsed[id] = !collapsed[id];
    localStorage.setItem('collapsedFolders', JSON.stringify(collapsed));
  }

  function openActions(c: Conversation) {
    actionConv = c;
    renameValue = c.title;
    mode = 'menu';
    actionOpen = true;
  }

  async function patch(body: Record<string, unknown>) {
    if (!actionConv) return;
    try {
      const c = await api.patch<Conversation>(`/api/conversations/${actionConv.id}`, body);
      app.upsertConversation(c);
      kept.add(c.id);
      actionOpen = false;
    } catch (e) {
      app.error(e);
    }
  }

  async function trash() {
    if (!actionConv) return;
    const id = actionConv.id;
    try {
      await api.del(`/api/conversations/${id}`);
      app.conversations = app.conversations.filter((c) => c.id !== id);
      actionOpen = false;
      app.toast('Moved to trash. It will be deleted in 30 days.');
      if (activeId === id) router.go('/');
    } catch (e) {
      app.error(e);
    }
  }

  function newFolder() {
    folderEditing = null;
    folderName = '';
    folderSheet = true;
  }
  function editFolder(f: Folder) {
    folderEditing = f;
    folderName = f.name;
    folderSheet = true;
  }
  async function saveFolder() {
    try {
      if (folderEditing) await api.patch(`/api/folders/${folderEditing.id}`, { name: folderName });
      else await api.post('/api/folders', { name: folderName });
      await app.refreshFolders();
      folderSheet = false;
    } catch (e) {
      app.error(e);
    }
  }
  async function deleteFolder() {
    if (!folderEditing || !confirm(`Delete folder “${folderEditing.name}”? Its chats are kept and moved out of the folder.`)) return;
    try {
      await api.del(`/api/folders/${folderEditing.id}`);
      await Promise.all([app.refreshFolders(), app.refreshConversations()]);
      folderSheet = false;
    } catch (e) {
      app.error(e);
    }
  }
</script>

{#snippet convRow(c: Conversation)}
  <div class="group relative flex items-center rounded-lg {activeId === c.id ? 'bg-surface-3' : 'hover:bg-surface-2'}">
    <a href={'/c/' + c.id} use:link onclick={close} class="min-w-0 flex-1 truncate py-2 pl-3 pr-1 text-sm">
      {c.title || 'New chat'}
    </a>
    <button
      class="icon-btn size-8 opacity-100 sm:opacity-0 sm:group-hover:opacity-100 {activeId === c.id ? 'sm:opacity-100' : ''}"
      onclick={() => openActions(c)}
      aria-label="Chat options"
    >
      <Icon name="dots" size={18} />
    </button>
  </div>
{/snippet}

<nav class="safe-top flex h-full flex-col bg-surface-2/60">
  <div class="flex items-center gap-2 p-3 pb-2">
    <a href="/" use:link onclick={close} class="btn-primary flex-1">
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
          {#if pinned.length}
            <div class="px-3 pb-1 pt-3 text-xs font-medium text-muted">Pinned</div>
            {#each pinned as c (c.id)}{@render convRow(c)}{/each}
          {/if}

          <div class="flex items-center justify-between pl-3 pt-3">
            <span class="text-xs font-medium text-muted">Folders</span>
            <button class="icon-btn size-8" onclick={newFolder} aria-label="New folder" title="New folder">
              <Icon name="folder-plus" size={17} />
            </button>
          </div>
          {#each app.folders as f (f.id)}
            <div class="group mt-1 flex items-center rounded-lg hover:bg-surface-2">
              <button class="flex min-w-0 flex-1 items-center gap-2 py-2 pl-3 text-left text-sm font-medium" onclick={() => toggleFolder(f.id)}>
                <Icon name={collapsed[f.id] ? 'chevron' : 'chevron-down'} size={14} class="text-muted" />
                <Icon name="folder" size={16} class="text-muted" />
                <span class="truncate">{f.name}</span>
                <span class="text-xs font-normal text-muted">{byFolder.get(f.id)?.length ?? 0}</span>
              </button>
              <button class="icon-btn size-8 sm:opacity-0 sm:group-hover:opacity-100" onclick={() => editFolder(f)} aria-label="Folder options">
                <Icon name="dots" size={18} />
              </button>
            </div>
            {#if !collapsed[f.id]}
              <div class="ml-4 border-l border-line pl-1">
                {#each byFolder.get(f.id) ?? [] as c (c.id)}{@render convRow(c)}{/each}
              </div>
            {/if}
          {/each}

          {#each groups as g (g.label)}
            <div class="px-3 pb-1 pt-4 text-xs font-medium text-muted">{g.label}</div>
            {#each g.items as c (c.id)}{@render convRow(c)}{/each}
          {/each}

          {#if unfiled.length > shown.length}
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
          <a href="/admin" use:link onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
            <Icon name="shield" size={18} class="text-muted" /> Admin
          </a>
        {/if}
        <a href="/settings" use:link onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
          <Icon name="settings" size={18} class="text-muted" />
          <span class="flex-1">Settings</span>
          <span class="truncate text-xs text-muted">{app.user?.display_name || app.user?.username}</span>
        </a>
        <a href="/trash" use:link onclick={close} class="flex items-center gap-3 rounded-lg px-3 py-2 text-sm hover:bg-surface-2">
          <Icon name="trash" size={18} class="text-muted" /> Trash
        </a>
      </div>
    </div>
  </div>
</nav>

<Sheet bind:open={actionOpen} title={mode === 'rename' ? 'Rename chat' : mode === 'move' ? 'Move to folder' : actionConv?.title || 'Chat'}>
  {#if actionConv}
    {#if mode === 'menu'}
      <div class="flex flex-col">
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => (mode = 'rename')}>
          <Icon name="edit" size={18} /> Rename
        </button>
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => patch({ pinned: !actionConv!.pinned })}>
          <Icon name="pin" size={18} /> {actionConv.pinned ? 'Unpin' : 'Pin'}
        </button>
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => (mode = 'move')}>
          <Icon name="folder" size={18} /> Move to folder
        </button>
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left text-danger hover:bg-danger-soft" onclick={trash}>
          <Icon name="trash" size={18} /> Delete
        </button>
      </div>
    {:else if mode === 'rename'}
      <form
        onsubmit={(e) => {
          e.preventDefault();
          patch({ title: renameValue });
        }}
      >
        <!-- svelte-ignore a11y_autofocus -->
        <input class="input" bind:value={renameValue} autofocus maxlength="120" />
        <div class="mt-3 flex justify-end gap-2">
          <button type="button" class="btn-ghost" onclick={() => (mode = 'menu')}>Back</button>
          <button class="btn-primary">Save</button>
        </div>
      </form>
    {:else}
      <div class="flex flex-col">
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => patch({ folder_id: 0 })}>
          <Icon name="x" size={18} /> No folder
          {#if actionConv.folder_id === null}<Icon name="check" size={16} class="ml-auto text-accent" />{/if}
        </button>
        {#each app.folders as f (f.id)}
          <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => patch({ folder_id: f.id })}>
            <Icon name="folder" size={18} /> {f.name}
            {#if actionConv.folder_id === f.id}<Icon name="check" size={16} class="ml-auto text-accent" />{/if}
          </button>
        {/each}
        {#if app.folders.length === 0}
          <p class="px-3 py-2 text-sm text-muted">No folders yet. Create one with the folder button at the top of the sidebar.</p>
        {/if}
      </div>
    {/if}
  {/if}
</Sheet>

<Sheet bind:open={folderSheet} title={folderEditing ? 'Edit folder' : 'New folder'}>
  <form
    onsubmit={(e) => {
      e.preventDefault();
      saveFolder();
    }}
  >
    <!-- svelte-ignore a11y_autofocus -->
    <input class="input" bind:value={folderName} placeholder="Folder name" maxlength="60" autofocus />
    <div class="mt-3 flex items-center gap-2">
      {#if folderEditing}
        <button type="button" class="btn-ghost text-danger" onclick={deleteFolder}>Delete</button>
      {/if}
      <div class="flex-1"></div>
      <button type="button" class="btn-ghost" onclick={() => (folderSheet = false)}>Cancel</button>
      <button class="btn-primary" disabled={!folderName.trim()}>Save</button>
    </div>
  </form>
</Sheet>
