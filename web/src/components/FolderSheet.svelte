<script lang="ts">
  // Create, rename or delete a folder. Open it with create() or edit(folder).
  import Sheet from './Sheet.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { router } from '../lib/router.svelte';
  import type { Folder } from '../lib/types';

  let open = $state(false);
  let editing = $state<Folder | null>(null);
  let name = $state('');
  let busy = $state(false); // a double click on Save would create two folders

  export function create() {
    editing = null;
    name = '';
    open = true;
  }

  export function edit(f: Folder) {
    editing = f;
    name = f.name;
    open = true;
  }

  async function save() {
    if (busy) return;
    busy = true;
    try {
      if (editing) await api.patch(`/api/folders/${editing.id}`, { name });
      else await api.post('/api/folders', { name });
      await app.refreshFolders();
      open = false;
    } catch (e) {
      app.error(e);
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (busy || !editing || !confirm(`Delete folder “${editing.name}”? Its chats are kept and moved out of the folder.`)) return;
    const id = editing.id;
    busy = true;
    try {
      await api.del(`/api/folders/${id}`);
      await Promise.all([app.refreshFolders(), app.refreshConversations()]);
      open = false;
      if (router.route.name === 'folder' && router.route.id === id) router.go('/folders', { replace: true });
    } catch (e) {
      app.error(e);
    } finally {
      busy = false;
    }
  }
</script>

<Sheet bind:open title={editing ? 'Edit folder' : 'New folder'}>
  <form
    onsubmit={(e) => {
      e.preventDefault();
      save();
    }}
  >
    <!-- svelte-ignore a11y_autofocus -->
    <input class="input" bind:value={name} placeholder="Folder name" maxlength="60" autofocus />
    <div class="mt-3 flex items-center gap-2">
      {#if editing}
        <button type="button" class="btn-ghost text-danger" onclick={remove} disabled={busy}>Delete</button>
      {/if}
      <div class="flex-1"></div>
      <button type="button" class="btn-ghost" onclick={() => (open = false)}>Cancel</button>
      <button class="btn-primary" disabled={busy || !name.trim()}>Save</button>
    </div>
  </form>
</Sheet>
