<script lang="ts">
  import PageLayout from './PageLayout.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import type { Conversation } from '../lib/types';

  let items = $state<Conversation[] | null>(null);
  const DAY = 86_400_000;

  async function load() {
    try {
      items = await api.get<Conversation[]>('/api/conversations?trash=1');
    } catch (e) {
      app.error(e);
    }
  }
  load();

  function daysLeft(c: Conversation) {
    return Math.max(0, Math.ceil(((c.deleted_at ?? 0) + 30 * DAY - Date.now()) / DAY));
  }

  async function restore(c: Conversation) {
    try {
      await api.post(`/api/conversations/${c.id}/restore`);
      items = items!.filter((x) => x.id !== c.id);
      await app.refreshConversations();
      app.toast('Restored');
    } catch (e) {
      app.error(e);
    }
  }

  async function destroy(c: Conversation) {
    if (!confirm(`Permanently delete “${c.title || 'New chat'}”? This can't be undone.`)) return;
    try {
      await api.del(`/api/conversations/${c.id}/permanent`);
      items = items!.filter((x) => x.id !== c.id);
    } catch (e) {
      app.error(e);
    }
  }

  async function emptyTrash() {
    if (!confirm("Permanently delete everything in the trash? This can't be undone.")) return;
    try {
      await api.post('/api/trash/empty');
      items = [];
    } catch (e) {
      app.error(e);
    }
  }
</script>

<PageLayout title="Trash">
  {#snippet actions()}
    {#if items?.length}
      <button class="btn-ghost text-danger" onclick={emptyTrash}>Empty trash</button>
    {/if}
  {/snippet}
  <p class="mb-4 text-sm text-muted">Deleted chats stay here for 30 days, then they're removed for good.</p>
  {#if items === null}
    <p class="text-sm text-muted">Loading…</p>
  {:else if items.length === 0}
    <div class="flex flex-col items-center gap-2 py-16 text-muted">
      <Icon name="trash" size={32} />
      <p>Trash is empty</p>
    </div>
  {:else}
    <ul class="divide-y divide-line rounded-xl border border-line bg-surface">
      {#each items as c (c.id)}
        <li class="flex items-center gap-2 px-4 py-3">
          <div class="min-w-0 flex-1">
            <div class="truncate text-sm font-medium">{c.title || 'New chat'}</div>
            <div class="text-xs text-muted">Deleted forever in {daysLeft(c)} {daysLeft(c) === 1 ? 'day' : 'days'}</div>
          </div>
          <button class="btn-outline px-3" onclick={() => restore(c)}><Icon name="restore" size={16} /> Restore</button>
          <button class="icon-btn text-danger" onclick={() => destroy(c)} aria-label="Delete forever"><Icon name="trash" size={18} /></button>
        </li>
      {/each}
    </ul>
  {/if}
</PageLayout>
