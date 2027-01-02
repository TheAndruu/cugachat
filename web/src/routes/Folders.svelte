<script lang="ts">
  import PageLayout from './PageLayout.svelte';
  import FolderSheet from '../components/FolderSheet.svelte';
  import Icon from '../components/Icon.svelte';
  import { app } from '../lib/app.svelte';
  import { link } from '../lib/router.svelte';
  import { relativeDate } from '../lib/util';

  let sheet: ReturnType<typeof FolderSheet> | undefined = $state();

  // Chat count and latest activity per folder.
  const stats = $derived.by(() => {
    const m = new Map<number, { count: number; latest: number }>();
    for (const c of app.conversations) {
      if (c.folder_id === null) continue;
      const s = m.get(c.folder_id) ?? { count: 0, latest: 0 };
      s.count++;
      s.latest = Math.max(s.latest, c.updated_at);
      m.set(c.folder_id, s);
    }
    return m;
  });
</script>

<PageLayout title="Folders">
  {#snippet actions()}
    <button class="btn-ghost" onclick={() => sheet?.create()}><Icon name="folder-plus" size={18} /> New folder</button>
  {/snippet}

  {#if app.folders.length === 0}
    <div class="flex flex-col items-center gap-3 py-16 text-center text-muted">
      <Icon name="folder" size={32} />
      <p>No folders yet.</p>
      <button class="btn-primary" onclick={() => sheet?.create()}><Icon name="folder-plus" size={18} /> New folder</button>
    </div>
  {:else}
    <ul class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
      {#each app.folders as f (f.id)}
        {const s = $derived(stats.get(f.id))}
        <li class="group relative rounded-xl border border-line bg-surface hover:border-accent/50 hover:bg-surface-2">
          <a href={'/folders/' + f.id} {@attach link} class="flex items-center gap-3 p-4 pr-12">
            <span class="flex size-10 shrink-0 items-center justify-center rounded-lg bg-accent-soft text-accent">
              <Icon name="folder" size={20} />
            </span>
            <span class="min-w-0">
              <span class="block truncate font-medium">{f.name}</span>
              <span class="block truncate text-xs text-muted">
                {s ? `${s.count} ${s.count === 1 ? 'chat' : 'chats'} · ${relativeDate(s.latest)}` : 'Empty'}
              </span>
            </span>
          </a>
          <button
            class="icon-btn absolute right-2 top-1/2 size-8 -translate-y-1/2 sm:opacity-0 sm:group-hover:opacity-100 sm:focus-visible:opacity-100"
            onclick={() => sheet?.edit(f)}
            aria-label="Folder options"
          >
            <Icon name="dots" size={18} />
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</PageLayout>

<FolderSheet bind:this={sheet} />
