<script lang="ts">
  import Sidebar from './components/Sidebar.svelte';
  import Toasts from './components/Toasts.svelte';
  import Chat from './routes/Chat.svelte';
  import Login from './routes/Login.svelte';
  import Setup from './routes/Setup.svelte';
  import ChangePassword from './routes/ChangePassword.svelte';
  import Settings from './routes/Settings.svelte';
  import Trash from './routes/Trash.svelte';
  import Folders from './routes/Folders.svelte';
  import Live from './routes/Live.svelte';
  import Admin from './routes/Admin.svelte';
  import { app } from './lib/app.svelte';
  import { link, router } from './lib/router.svelte';

  app.boot();

  const r = $derived(router.route);
  const bare = $derived(r.name === 'login' || r.name === 'setup' || r.name === 'password');
</script>

<Toasts />

{#if !app.booted}
  <div class="flex h-full items-center justify-center text-muted">Loading…</div>
{:else if r.name === 'login'}
  <Login />
{:else if r.name === 'setup'}
  <Setup />
{:else if r.name === 'password'}
  <ChangePassword />
{:else if app.user && !bare}
  <div class="flex h-full">
    <!-- Sidebar: persistent on desktop and tablets, a drawer on phones (either way up) -->
    <aside class="hidden w-72 shrink-0 border-r border-line wide:block">
      <Sidebar />
    </aside>
    {#if app.sidebarOpen}
      <div class="fixed inset-0 z-40 wide:hidden">
        <button class="absolute inset-0 bg-black/40" aria-label="Close menu" onclick={() => (app.sidebarOpen = false)}></button>
        <aside
          class="absolute inset-y-0 left-0 w-[85%] max-w-80 border-r border-line bg-bg shadow-xl"
          style="padding-left: env(safe-area-inset-left)"
        >
          <Sidebar />
        </aside>
      </div>
    {/if}
    <main class="min-w-0 flex-1">
      <!-- One branch for both, so the folder page's Chat carries on as the
           new chat when its first message moves the URL to /c/:id. -->
      {#if r.name === 'chat' || r.name === 'folder'}
        <Chat id={r.name === 'chat' ? r.id : undefined} folderId={r.name === 'folder' ? r.id : undefined} />
      {:else if r.name === 'folders'}
        <Folders />
      {:else if r.name === 'live'}
        <Live />
      {:else if r.name === 'settings'}
        <Settings />
      {:else if r.name === 'trash'}
        <Trash />
      {:else if r.name === 'admin' && app.isAdmin}
        <Admin tab={r.tab} />
      {:else}
        <div class="flex h-full flex-col items-center justify-center gap-3 text-muted">
          <p>Page not found</p>
          <a href="/" {@attach link} class="btn-outline">Go home</a>
        </div>
      {/if}
    </main>
  </div>
{/if}
