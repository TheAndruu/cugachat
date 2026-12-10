<script lang="ts">
  import PageLayout from './PageLayout.svelte';
  import Icon from '../components/Icon.svelte';
  import Toggle from '../components/Toggle.svelte';
  import { api } from '../lib/api';
  import { app, applyTheme } from '../lib/app.svelte';
  import type { UserSettings } from '../lib/types';
  import { tapDebug } from '../lib/tapdebug.svelte';
  import { copyText } from '../lib/util';

  let s = $state<UserSettings>({ ...app.user!.settings });
  let saving = $state(false);
  let current = $state('');
  let next = $state('');
  let pwMsg = $state('');

  async function save(patch: Partial<UserSettings> = {}) {
    Object.assign(s, patch);
    if (patch.theme) applyTheme(patch.theme);
    saving = true;
    try {
      const saved = await api.put<UserSettings>('/api/me/settings', s);
      app.user!.settings = saved;
    } catch (e) {
      app.error(e);
    } finally {
      saving = false;
    }
  }

  async function changePassword(e: SubmitEvent) {
    e.preventDefault();
    pwMsg = '';
    try {
      await api.post('/api/me/password', { current_password: current, new_password: next });
      current = next = '';
      app.toast('Password changed. Other devices were signed out.');
    } catch (err) {
      pwMsg = err instanceof Error ? err.message : 'Failed';
    }
  }
</script>

<PageLayout title="Settings">
  <div class="flex flex-col gap-4">
    <section class="card">
      <h2 class="mb-3 font-semibold">Appearance</h2>
      <div class="grid grid-cols-3 gap-2">
        {#each [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']] as [v, label]}
          <button
            class="rounded-lg border px-3 py-2.5 text-sm {s.theme === v ? 'border-accent bg-accent-soft text-accent' : 'border-line hover:bg-surface-2'}"
            onclick={() => save({ theme: v as UserSettings['theme'] })}>{label}</button
          >
        {/each}
      </div>
    </section>

    <section class="card flex flex-col gap-4">
      <h2 class="font-semibold">Chat defaults</h2>
      <div>
        <label class="label" for="dm">Default model</label>
        <select id="dm" class="input" bind:value={s.default_model_id} onchange={() => save()}>
          <option value={0}>Admin's default</option>
          {#each app.models as m (m.id)}
            <option value={m.id}>{m.label}</option>
          {/each}
        </select>
      </div>
      {#if app.config?.web_search_enabled}
        <div class="flex items-center justify-between gap-4">
          <div>
            <div class="text-sm font-medium">Web search on by default</div>
            <div class="text-xs text-muted">You can still toggle it per message.</div>
          </div>
          <Toggle bind:checked={s.web_search} label="Web search by default" onchange={() => save()} />
        </div>
      {/if}
      <div>
        <label class="label" for="sp">Custom instructions</label>
        <textarea
          id="sp"
          class="input min-h-28 resize-y"
          bind:value={s.system_prompt}
          placeholder="Anything the assistant should always know, e.g. 'I'm 12 and like simple explanations.'"
          maxlength="8000"
        ></textarea>
        <div class="mt-2 flex justify-end">
          <button class="btn-outline" onclick={() => save().then(() => app.toast('Saved'))} disabled={saving}>Save instructions</button>
        </div>
      </div>
    </section>

    <section class="card">
      <h2 class="mb-3 font-semibold">Password</h2>
      <form onsubmit={changePassword} class="flex flex-col gap-3">
        <input class="input" type="password" placeholder="Current password" bind:value={current} autocomplete="current-password" required />
        <input class="input" type="password" placeholder="New password (10+ characters)" bind:value={next} autocomplete="new-password" minlength="10" required />
        {#if pwMsg}<p class="text-sm text-danger">{pwMsg}</p>{/if}
        <div class="flex justify-end"><button class="btn-outline">Change password</button></div>
      </form>
    </section>

    <section class="card flex flex-col gap-3">
      <h2 class="font-semibold">Your data</h2>
      <p class="text-sm text-muted">
        Chats are stored only on this server. Download everything as JSON at any time.
      </p>
      <div class="flex flex-wrap gap-2">
        <a class="btn-outline" href="/api/export" download><Icon name="download" size={16} /> Export my chats</a>
        <button class="btn-ghost text-danger" onclick={() => app.signOut()}><Icon name="logout" size={16} /> Sign out</button>
      </div>
    </section>

    <!-- TEMPORARY: tap diagnostic, see lib/tapdebug.svelte.ts -->
    <section class="card flex flex-col gap-3">
      <div class="flex items-center justify-between gap-4">
        <div>
          <h2 class="font-semibold">Tap tester</h2>
          <div class="text-xs text-muted">
            Temporary. Shows a dot where each tap lands and records rotations and taps on this device.
          </div>
        </div>
        <Toggle checked={tapDebug.enabled} label="Tap tester" onchange={(v) => tapDebug.setEnabled(v)} />
      </div>
      {#if tapDebug.enabled}
        <div class="flex flex-wrap gap-2">
          <button
            class="btn-outline"
            onclick={async () => app.toast((await copyText(tapDebug.text())) ? 'Tap log copied' : 'Copy failed', 'info')}
          >
            Copy tap log
          </button>
          <button class="btn-ghost" onclick={() => ((tapDebug.log = []), app.toast('Tap log cleared'))}>Clear log</button>
        </div>
      {/if}
    </section>

    <p class="pb-4 text-center text-xs text-muted">
      Signed in as {app.user?.username} · CugaChat {app.config?.version}
    </p>
  </div>
</PageLayout>
