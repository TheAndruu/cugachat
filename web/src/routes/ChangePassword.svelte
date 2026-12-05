<script lang="ts">
  import AuthLayout from './AuthLayout.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';

  let current = $state('');
  let next = $state('');
  let confirm = $state('');
  let error = $state('');
  let submitting = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    if (next !== confirm) {
      error = "Passwords don't match";
      return;
    }
    submitting = true;
    try {
      await api.post('/api/me/password', { current_password: current, new_password: next });
      await app.afterSignIn();
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not change password';
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout title="Choose a new password" subtitle="Replace the temporary password you were given">
  <form onsubmit={submit} class="flex flex-col gap-4">
    <div>
      <label class="label" for="c0">Temporary password</label>
      <input id="c0" class="input" type="password" bind:value={current} autocomplete="current-password" required />
    </div>
    <div>
      <label class="label" for="n">New password</label>
      <input id="n" class="input" type="password" bind:value={next} autocomplete="new-password" minlength="10" required />
      <p class="mt-1 text-xs text-muted">At least 10 characters.</p>
    </div>
    <div>
      <label class="label" for="c1">Confirm new password</label>
      <input id="c1" class="input" type="password" bind:value={confirm} autocomplete="new-password" required />
    </div>
    {#if error}<p class="text-sm text-danger">{error}</p>{/if}
    <button class="btn-primary py-2.5" disabled={submitting}>Save password</button>
    <button type="button" class="btn-ghost" onclick={() => app.signOut()}>Sign out</button>
  </form>
</AuthLayout>
