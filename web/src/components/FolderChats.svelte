<script lang="ts">
  // A folder's chats, shown above the composer on the folder's page.
  import ChatActions from './ChatActions.svelte';
  import FolderSheet from './FolderSheet.svelte';
  import Icon from './Icon.svelte';
  import { app } from '../lib/app.svelte';
  import { link } from '../lib/router.svelte';
  import type { Folder } from '../lib/types';
  import { relativeDate } from '../lib/util';

  let { folder }: { folder: Folder } = $props();

  let actions: ReturnType<typeof ChatActions> | undefined = $state();
  let sheet: ReturnType<typeof FolderSheet> | undefined = $state();

  const chats = $derived(app.conversations.filter((c) => c.folder_id === folder.id));
</script>

<div class="mx-auto flex max-w-3xl flex-col px-4 py-6">
  <a href="/folders" {@attach link} class="inline-flex items-center gap-1 self-start text-sm text-muted hover:text-text">
    <Icon name="left" size={16} /> Folders
  </a>
  <div class="mt-3 flex items-center gap-3">
    <span class="flex size-10 shrink-0 items-center justify-center rounded-lg bg-accent-soft text-accent">
      <Icon name="folder" size={20} />
    </span>
    <h1 class="min-w-0 flex-1 truncate text-xl font-semibold">{folder.name}</h1>
    <button class="icon-btn size-9" onclick={() => sheet?.edit(folder)} aria-label="Folder options" title="Rename or delete folder">
      <Icon name="dots" size={18} />
    </button>
  </div>

  {#if chats.length === 0}
    <p class="mt-10 text-center text-sm text-muted">No chats in this folder yet. Send a message below to start one here.</p>
  {:else}
    <ul class="mt-5 divide-y divide-line rounded-xl border border-line bg-surface">
      {#each chats as c (c.id)}
        <li class="group flex items-center hover:bg-surface-2">
          <a href={'/c/' + c.id} {@attach link} class="flex min-w-0 flex-1 items-center gap-2 py-3 pl-4 pr-1">
            {#if c.pinned}<Icon name="pin" size={14} class="shrink-0 text-muted" />{/if}
            <span class="min-w-0 flex-1 truncate text-sm font-medium">{c.title || 'New chat'}</span>
            <span class="shrink-0 text-xs text-muted">{relativeDate(c.updated_at)}</span>
          </a>
          <button
            class="icon-btn mr-1 size-8 sm:opacity-0 sm:group-hover:opacity-100 sm:focus-visible:opacity-100"
            onclick={() => actions?.show(c)}
            aria-label="Chat options"
          >
            <Icon name="dots" size={18} />
          </button>
        </li>
      {/each}
    </ul>
  {/if}
</div>

<ChatActions bind:this={actions} />
<FolderSheet bind:this={sheet} />
