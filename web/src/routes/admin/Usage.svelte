<script lang="ts">
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { UsageRow } from '../../lib/types';
  import { dollars } from '../../lib/util';

  const now = new Date();
  let month = $state(`${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`);
  let rows = $state<UsageRow[]>([]);

  const byUser = $derived.by(() => {
    const m = new Map<string, { rows: UsageRow[]; cost: number; tokens: number }>();
    for (const r of rows) {
      if (!m.has(r.username)) m.set(r.username, { rows: [], cost: 0, tokens: 0 });
      const u = m.get(r.username)!;
      u.rows.push(r);
      u.cost += r.cost_cents;
      u.tokens += r.prompt_tokens + r.completion_tokens;
    }
    return [...m.entries()].sort((a, b) => b[1].cost - a[1].cost);
  });
  // Only name providers once there's more than one to tell apart.
  const multiProvider = $derived(new Set(rows.map((r) => r.provider)).size > 1);
  const total = $derived(rows.reduce((s, r) => s + r.cost_cents, 0));

  $effect(() => {
    api
      .get<{ rows: UsageRow[] }>('/api/admin/usage?month=' + month)
      .then((r) => (rows = r.rows))
      .catch((e) => app.error(e));
  });

  const fmt = (n: number) => (n >= 1e6 ? (n / 1e6).toFixed(1) + 'M' : n >= 1e3 ? (n / 1e3).toFixed(1) + 'k' : String(n));
</script>

<div class="mb-4 flex items-center gap-3">
  <input class="input w-auto" type="month" bind:value={month} />
  <div class="ml-auto text-right">
    <div class="text-xs text-muted">Estimated total</div>
    <div class="text-xl font-semibold tabular-nums">{dollars(total)}</div>
  </div>
</div>

{#if rows.length === 0}
  <p class="rounded-xl border border-dashed border-line p-6 text-center text-sm text-muted">No usage this month.</p>
{/if}
<div class="flex flex-col gap-3">
  {#each byUser as [name, u] (name)}
    <section class="card p-0">
      <div class="flex items-center justify-between border-b border-line px-4 py-3">
        <span class="font-medium">@{name}</span>
        <span class="text-sm tabular-nums"><span class="text-muted">{fmt(u.tokens)} tokens ·</span> {dollars(u.cost)}</span>
      </div>
      <ul class="divide-y divide-line">
        {#each u.rows as r (r.provider + ' ' + r.model_name + ' ' + r.live)}
          <li class="flex items-center gap-2 px-4 py-2 text-sm">
            <span class="min-w-0 flex-1 truncate">{#if r.live}Live Wire<span class="text-xs text-muted">{' · ' + r.model_name.split('/').pop()}</span>{:else}{r.model_name.split('/').pop()}{/if}{#if multiProvider}<span class="text-xs text-muted">{' · ' + (r.provider_name || r.provider)}</span>{/if}</span>
            <span class="text-xs text-muted tabular-nums">{r.requests} req · {fmt(r.prompt_tokens)} in · {fmt(r.completion_tokens)} out</span>
            <span class="w-16 text-right tabular-nums">{dollars(r.cost_cents)}</span>
          </li>
        {/each}
      </ul>
    </section>
  {/each}
</div>
<p class="mt-4 text-xs text-muted">Costs use the provider's reported charge when available, otherwise the prices under Models at the time of the request.</p>
