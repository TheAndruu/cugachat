<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import Sheet from '../../components/Sheet.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { User } from '../../lib/types';
  import { copyText } from '../../lib/util';

  let users = $state<User[]>([]);
  let addOpen = $state(false);
  let username = $state('');
  let displayName = $state('');
  let role = $state<'user' | 'admin'>('user');
  let secret = $state<{ user: string; password: string } | null>(null);
  let selected = $state<User | null>(null);
  let manageOpen = $state(false);

  async function load() {
    try {
      users = await api.get<User[]>('/api/admin/users');
    } catch (e) {
      app.error(e);
    }
  }
  load();

  async function create(e: SubmitEvent) {
    e.preventDefault();
    try {
      const r = await api.post<{ user: User; temporary_password: string }>('/api/admin/users', {
        username,
        display_name: displayName,
        role,
      });
      addOpen = false;
      secret = { user: r.user.username, password: r.temporary_password };
      username = displayName = '';
      role = 'user';
      load();
    } catch (err) {
      app.error(err);
    }
  }

  function manage(u: User) {
    selected = { ...u };
    manageOpen = true;
  }

  async function update(body: Record<string, unknown>) {
    if (!selected) return;
    try {
      selected = await api.patch<User>(`/api/admin/users/${selected.id}`, body);
      load();
    } catch (e) {
      app.error(e);
    }
  }

  async function resetPassword() {
    if (!selected || !confirm(`Reset ${selected.username}'s password? They'll be signed out everywhere.`)) return;
    try {
      const r = await api.post<{ temporary_password: string }>(`/api/admin/users/${selected.id}/reset-password`);
      manageOpen = false;
      secret = { user: selected.username, password: r.temporary_password };
    } catch (e) {
      app.error(e);
    }
  }

  async function remove() {
    if (!selected) return;
    if (!confirm(`Delete ${selected.username} and ALL of their chats and files? This can't be undone.`)) return;
    try {
      await api.del(`/api/admin/users/${selected.id}`);
      manageOpen = false;
      load();
    } catch (e) {
      app.error(e);
    }
  }
</script>

<div class="mb-3 flex items-center justify-between">
  <p class="text-sm text-muted">Family members sign in with accounts you create here.</p>
  <button class="btn-primary" onclick={() => (addOpen = true)}><Icon name="plus" size={16} /> Add</button>
</div>

<ul class="divide-y divide-line rounded-xl border border-line bg-surface">
  {#each users as u (u.id)}
    <li>
      <button class="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-2" onclick={() => manage(u)}>
        <div class="flex size-9 items-center justify-center rounded-full bg-surface-2 text-sm font-semibold uppercase">
          {(u.display_name || u.username)[0]}
        </div>
        <div class="min-w-0 flex-1">
          <div class="truncate text-sm font-medium">
            {u.display_name || u.username}
            {#if u.id === app.user?.id}<span class="text-muted">(you)</span>{/if}
          </div>
          <div class="text-xs text-muted">@{u.username}</div>
        </div>
        {#if u.role === 'admin'}<span class="badge bg-accent-soft text-accent">admin</span>{/if}
        {#if u.disabled}<span class="badge bg-danger-soft text-danger">disabled</span>{/if}
        {#if u.must_change_password && !u.disabled}<span class="badge bg-surface-2 text-muted">pending</span>{/if}
        <Icon name="chevron" size={16} class="text-muted" />
      </button>
    </li>
  {/each}
</ul>

<Sheet bind:open={addOpen} title="Add a user">
  <form onsubmit={create} class="flex flex-col gap-3">
    <div>
      <label class="label" for="nu">Username</label>
      <input id="nu" class="input" bind:value={username} autocapitalize="none" spellcheck="false" required />
    </div>
    <div>
      <label class="label" for="nd">Display name</label>
      <input id="nd" class="input" bind:value={displayName} />
    </div>
    <div>
      <label class="label" for="nr">Role</label>
      <select id="nr" class="input" bind:value={role}>
        <option value="user">User</option>
        <option value="admin">Admin</option>
      </select>
    </div>
    <p class="text-xs text-muted">A temporary password is generated. They choose their own at first sign-in.</p>
    <button class="btn-primary">Create user</button>
  </form>
</Sheet>

<Sheet open={!!secret} title="Temporary password">
  {#if secret}
    <p class="text-sm text-muted">Give this to <b class="text-text">{secret.user}</b>. It's shown only once.</p>
    <div class="my-4 flex items-center gap-2 rounded-lg bg-surface-2 p-3">
      <code class="flex-1 select-all text-lg">{secret.password}</code>
      <button class="icon-btn" onclick={() => copyText(secret!.password).then(() => app.toast('Copied'))} aria-label="Copy"><Icon name="copy" /></button>
    </div>
    <button class="btn-primary w-full" onclick={() => (secret = null)}>Done</button>
  {/if}
</Sheet>

<Sheet bind:open={manageOpen} title={selected ? `@${selected.username}` : ''}>
  {#if selected}
    {const self = $derived(selected.id === app.user?.id)}
    <div class="flex flex-col gap-3">
      <div>
        <label class="label" for="ed">Display name</label>
        <input id="ed" class="input" value={selected.display_name} onchange={(e) => update({ display_name: e.currentTarget.value })} />
      </div>
      <div>
        <label class="label" for="er">Role</label>
        <select id="er" class="input" value={selected.role} disabled={self} onchange={(e) => update({ role: e.currentTarget.value })}>
          <option value="user">User</option>
          <option value="admin">Admin</option>
        </select>
      </div>
      <div class="flex flex-col gap-1 pt-2">
        <button class="btn-outline justify-start" onclick={resetPassword}><Icon name="refresh" size={16} /> Reset password</button>
        {#if !self}
          <button class="btn-outline justify-start" onclick={() => update({ disabled: !selected!.disabled })}>
            <Icon name={selected.disabled ? 'check' : 'x'} size={16} />
            {selected.disabled ? 'Enable account' : 'Disable account'}
          </button>
          <button class="btn-outline justify-start text-danger" onclick={remove}><Icon name="trash" size={16} /> Delete user and their chats</button>
        {/if}
      </div>
    </div>
  {/if}
</Sheet>
