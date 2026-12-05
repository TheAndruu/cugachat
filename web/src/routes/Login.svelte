<script lang="ts">
  import AuthLayout from './AuthLayout.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';

  let username = $state('');
  let password = $state('');
  let error = $state('');
  let submitting = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    submitting = true;
    try {
      await api.post('/api/login', { username, password });
      await app.afterSignIn();
    } catch (err) {
      error = err instanceof Error ? err.message : 'Sign-in failed';
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout title="CougarChat" subtitle="Sign in to continue">
  <form onsubmit={submit} class="flex flex-col gap-4">
    <div>
      <label class="label" for="u">Username</label>
      <input id="u" class="input" bind:value={username} autocomplete="username" autocapitalize="none" spellcheck="false" required />
    </div>
    <div>
      <label class="label" for="p">Password</label>
      <input id="p" class="input" type="password" bind:value={password} autocomplete="current-password" required />
    </div>
    {#if error}<p class="text-sm text-danger">{error}</p>{/if}
    <button class="btn-primary py-2.5" disabled={submitting}>{submitting ? 'Signing in…' : 'Sign in'}</button>
    <p class="text-center text-xs text-muted">Forgot your password? Ask your admin to reset it.</p>
  </form>
</AuthLayout>
