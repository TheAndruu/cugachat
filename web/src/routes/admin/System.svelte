<script lang="ts">
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import { formatBytes, relativeDate } from '../../lib/util';

  interface SystemInfo {
    version: string;
    go_version: string;
    arch: string;
    db_bytes: number;
    backups: { name: string; size: number; created_at: number }[];
  }
  let info = $state<SystemInfo | null>(null);
  let busy = $state(false);

  async function load() {
    info = await api.get<SystemInfo>('/api/admin/system').catch((e) => (app.error(e), null));
  }
  load();

  async function backup() {
    busy = true;
    try {
      await api.post('/api/admin/backup');
      app.toast('Backup written');
      await load();
    } catch (e) {
      app.error(e);
    } finally {
      busy = false;
    }
  }
</script>

{#if info}
  <div class="flex flex-col gap-4">
    <section class="card">
      <dl class="grid grid-cols-2 gap-y-2 text-sm">
        <dt class="text-muted">Version</dt><dd class="font-mono">{info.version}</dd>
        <dt class="text-muted">Platform</dt><dd class="font-mono">{info.arch}</dd>
        <dt class="text-muted">Go</dt><dd class="font-mono">{info.go_version}</dd>
        <dt class="text-muted">Database</dt><dd>{formatBytes(info.db_bytes)}</dd>
      </dl>
    </section>
    <section class="card">
      <div class="mb-3 flex items-center justify-between">
        <h2 class="font-semibold">Backups</h2>
        <button class="btn-outline" onclick={backup} disabled={busy}>Back up now</button>
      </div>
      <p class="mb-3 text-sm text-muted">
        A snapshot is written nightly around 3 am to <code>/data/backups</code>, keeping one per day for the last 14 days. Copy that folder off the device for real safety.
      </p>
      <ul class="divide-y divide-line text-sm">
        {#each info.backups as b (b.name)}
          <li class="flex justify-between py-2"><span class="font-mono text-xs">{b.name}</span><span class="text-muted">{formatBytes(b.size)} · {relativeDate(b.created_at)}</span></li>
        {:else}
          <li class="py-2 text-muted">No backups yet.</li>
        {/each}
      </ul>
    </section>
  </div>
{/if}
