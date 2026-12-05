<script lang="ts">
  import AuthLayout from './AuthLayout.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';

  let token = $state('');
  let username = $state('');
  let displayName = $state('');
  let password = $state('');
  let confirm = $state('');
  let error = $state('');
  let submitting = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = '';
    if (password !== confirm) {
      error = "Passwords don't match";
      return;
    }
    submitting = true;
    try {
      await api.post('/api/setup', { token, username, display_name: displayName, password });
      await app.afterSignIn();
    } catch (err) {
      error = err instanceof Error ? err.message : 'Setup failed';
    } finally {
      submitting = false;
    }
  }
</script>

<AuthLayout title="Welcome to CougarChat" subtitle="Create the admin account">
  <form onsubmit={submit} class="flex flex-col gap-4">
    <div>
      <label class="label" for="t">Setup token</label>
      <input id="t" class="input font-mono" bind:value={token} autocomplete="off" autocapitalize="none" spellcheck="false" required />
      <p class="mt-1 text-xs text-muted">Printed in the server log on first start (<code>docker compose logs cougarchat</code>).</p>
    </div>
    <div>
      <label class="label" for="u">Username</label>
      <input id="u" class="input" bind:value={username} autocomplete="username" autocapitalize="none" spellcheck="false" required />
    </div>
    <div>
      <label class="label" for="d">Display name <span class="font-normal text-muted">(optional)</span></label>
      <input id="d" class="input" bind:value={displayName} />
    </div>
    <div>
      <label class="label" for="p">Password</label>
      <input id="p" class="input" type="password" bind:value={password} autocomplete="new-password" minlength="10" required />
      <p class="mt-1 text-xs text-muted">At least 10 characters.</p>
    </div>
    <div>
      <label class="label" for="c">Confirm password</label>
      <input id="c" class="input" type="password" bind:value={confirm} autocomplete="new-password" required />
    </div>
    {#if error}<p class="text-sm text-danger">{error}</p>{/if}
    <button class="btn-primary py-2.5" disabled={submitting}>Create admin account</button>
  </form>
</AuthLayout>
