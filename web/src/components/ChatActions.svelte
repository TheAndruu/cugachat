<script lang="ts">
  // The options sheet for one chat: rename, pin, move to a folder, delete.
  // Open it with show(conversation).
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { link, router } from '../lib/router.svelte';
  import type { Conversation } from '../lib/types';

  let conv = $state<Conversation | null>(null);
  let open = $state(false);
  let renameValue = $state('');
  let mode = $state<'menu' | 'rename' | 'move'>('menu');

  export function show(c: Conversation) {
    conv = c;
    renameValue = c.title;
    mode = 'menu';
    open = true;
  }

  async function patch(body: Record<string, unknown>) {
    if (!conv) return;
    try {
      const c = await api.patch<Conversation>(`/api/conversations/${conv.id}`, body);
      app.upsertConversation(c);
      app.changedChats.add(c.id);
      open = false;
    } catch (e) {
      app.error(e);
    }
  }

  async function trash() {
    if (!conv) return;
    const id = conv.id;
    try {
      await api.del(`/api/conversations/${id}`);
      app.conversations = app.conversations.filter((c) => c.id !== id);
      open = false;
      app.toast('Moved to trash. It will be deleted in 30 days.');
      if (router.route.name === 'chat' && router.route.id === id) router.go('/');
    } catch (e) {
      app.error(e);
    }
  }
</script>

<Sheet bind:open title={mode === 'rename' ? 'Rename chat' : mode === 'move' ? 'Move to folder' : conv?.title || 'Chat'}>
  {#if conv}
    {#if mode === 'menu'}
      <div class="flex flex-col">
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => (mode = 'rename')}>
          <Icon name="edit" size={18} /> Rename
        </button>
        <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => patch({ pinned: !conv!.pinned })}>
          <Icon name="pin" size={18} /> {conv.pinned ? 'Unpin' : 'Pin'}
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
          {#if conv.folder_id === null}<Icon name="check" size={16} class="ml-auto text-accent" />{/if}
        </button>
        {#each app.folders as f (f.id)}
          <button class="flex items-center gap-3 rounded-lg px-3 py-3 text-left hover:bg-surface-2" onclick={() => patch({ folder_id: f.id })}>
            <Icon name="folder" size={18} /> {f.name}
            {#if conv.folder_id === f.id}<Icon name="check" size={16} class="ml-auto text-accent" />{/if}
          </button>
        {/each}
        {#if app.folders.length === 0}
          <p class="px-3 py-2 text-sm text-muted">
            No folders yet. Create one on the
            <a href="/folders" {@attach link} onclick={() => ((open = false), (app.sidebarOpen = false))} class="text-accent underline">Folders</a> page.
          </p>
        {/if}
      </div>
    {/if}
  {/if}
</Sheet>
