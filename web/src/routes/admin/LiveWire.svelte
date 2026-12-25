<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import LiveAddSource from '../../components/LiveAddSource.svelte';
  import Toggle from '../../components/Toggle.svelte';
  import { api } from '../../lib/api';
  import { app } from '../../lib/app.svelte';
  import type { AdminLive, AdminModel, LiveRun, LiveSource, ReasoningEffort, SystemSettings } from '../../lib/types';
  import { siteName, soon, timeAgo } from '../../lib/util';

  let live = $state<AdminLive | null>(null);
  let models = $state<AdminModel[]>([]);
  let s = $state<SystemSettings | null>(null);
  let starting = $state(false);

  const usable = $derived(models.filter((m) => m.enabled && m.available && m.provider_configured));
  const model = $derived(models.find((m) => m.id === s?.live_model_id));
  // The same choices and default as in a chat.
  const efforts = $derived<[ReasoningEffort, string][]>(
    model?.reasoning
      ? [...(model.reasoning === 'toggle' ? [['none', 'Off'] as [ReasoningEffort, string]] : []), ['low', 'Low'], ['medium', 'Medium'], ['high', 'High']]
      : [],
  );
  const effort = $derived(efforts.some(([k]) => k === s?.live_reasoning_effort) ? s!.live_reasoning_effort : efforts[0]?.[0]);

  const intervals: [number, string][] = [
    [30, '30 minutes'],
    [60, 'hour'],
    [120, '2 hours'],
    [180, '3 hours'],
    [360, '6 hours'],
    [720, '12 hours'],
    [1440, '24 hours'],
  ];
  const hours = Array.from({ length: 24 }, (_, h) => [h, new Date(2000, 0, 1, h).toLocaleTimeString(undefined, { hour: 'numeric' })] as const);

  async function refresh() {
    live = await api.get<AdminLive>('/api/admin/live');
  }
  Promise.all([
    refresh(),
    api.get<AdminModel[]>('/api/admin/models').then((r) => (models = r)),
    api.get<SystemSettings>('/api/admin/settings').then((r) => (s = r)),
  ]).catch((e) => app.error(e));

  async function save(change: Partial<SystemSettings>) {
    if (!s) return;
    s = { ...s, ...change };
    try {
      // Only what changed: the server keeps the rest as they are.
      s = await api.put<SystemSettings>('/api/admin/settings', change);
      app.toast('Saved');
      await Promise.all([app.loadBootstrap(), refresh()]);
    } catch (e) {
      app.error(e);
      // Put the controls back to what's saved.
      s = await api.get<SystemSettings>('/api/admin/settings').catch(() => s);
    }
  }

  async function runNow() {
    starting = true;
    try {
      await api.post('/api/admin/live/run');
      await refresh();
    } catch (e) {
      app.error(e);
    } finally {
      starting = false;
    }
  }

  // Follow a refresh while it's running.
  $effect(() => {
    if (!live?.status.running) return;
    const t = setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      refresh()
        .then(() => {
          if (!live?.status.running) app.refreshLive();
        })
        .catch(() => {});
    }, 3000);
    return () => clearInterval(t);
  });

  async function add(url: string) {
    live = await api.post<AdminLive>('/api/admin/live/sources', { url });
  }
  async function remove(src: LiveSource) {
    try {
      live = await api.del<AdminLive>('/api/admin/live/sources/' + src.id);
    } catch (e) {
      app.error(e);
    }
  }

  const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
  function took(r: LiveRun) {
    const secs = Math.max(1, Math.round((r.finished_at - r.started_at) / 1000));
    return secs < 90 ? `${secs} s` : `${Math.round(secs / 60)} min`;
  }
</script>

{#if s && live}
  <div class="flex flex-col gap-4">
    <section class="card flex flex-col gap-4">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="font-semibold">Live Wire</h2>
          <p class="mt-1 text-sm text-muted">
            A news feed for each person: a model reads the sources they picked and sums up what's new, with coverage of the same story combined.
          </p>
        </div>
        <Toggle
          checked={s.live_enabled}
          label="Live Wire"
          disabled={!s.live_enabled && !s.live_model_id}
          onchange={(on) => save({ live_enabled: on })}
        />
      </div>
      {#if live.status.paused}
        <p class="flex items-start gap-2 rounded-lg bg-danger-soft px-3 py-2 text-sm text-danger">
          <Icon name="alert" size={18} class="mt-0.5 shrink-0" />
          <span>Paused. {live.status.paused}</span>
        </p>
      {/if}
      <div class="grid gap-3 sm:grid-cols-2">
        <div>
          <label class="label" for="lm">Model</label>
          <select id="lm" class="input" value={s.live_model_id} onchange={(e) => save({ live_model_id: Number(e.currentTarget.value) })}>
            {#if !usable.some((m) => m.id === s?.live_model_id)}
              <option value={s.live_model_id} disabled>{model ? `${model.display_name || model.name} (unavailable)` : 'Pick a model'}</option>
            {/if}
            {#each usable as m (m.id)}<option value={m.id}>{m.display_name || m.name}</option>{/each}
          </select>
          <p class="mt-1 text-xs text-muted">
            {#if usable.length}A small, cheap model is a good start.{:else}Turn on a model under Models first.{/if}
          </p>
        </div>
        <div>
          <label class="label" for="le">Thinking level</label>
          <select id="le" class="input" value={effort} disabled={!efforts.length} onchange={(e) => save({ live_reasoning_effort: e.currentTarget.value as ReasoningEffort })}>
            {#each efforts as [k, label] (k)}<option value={k}>{label}</option>{:else}<option>{model ? 'No setting for this model' : '—'}</option>{/each}
          </select>
          {#if efforts.length}<p class="mt-1 text-xs text-muted">Higher levels cost more and take longer.</p>{/if}
        </div>
        <div>
          <label class="label" for="li">Refresh every</label>
          <select id="li" class="input" value={s.live_interval_minutes} onchange={(e) => save({ live_interval_minutes: Number(e.currentTarget.value) })}>
            {#each intervals as [m, label] (m)}<option value={m}>{label}</option>{/each}
          </select>
        </div>
        <div>
          <label class="label" for="lc">New items per source</label>
          <input
            id="lc"
            class="input"
            type="number"
            min="1"
            max="100"
            value={s.live_item_cap}
            onchange={(e) => save({ live_item_cap: Number(e.currentTarget.value) })}
          />
          <p class="mt-1 text-xs text-muted">The most each refresh takes from one source. Older ones are skipped.</p>
        </div>
        <div class="sm:col-span-2">
          <span class="label" id="lq">Quiet hours</span>
          <div class="flex items-center gap-2" role="group" aria-labelledby="lq">
            <select class="input" aria-label="From" value={s.live_quiet_start} onchange={(e) => save({ live_quiet_start: Number(e.currentTarget.value) })}>
              {#each hours as [h, label] (h)}<option value={h}>{label}</option>{/each}
            </select>
            <span class="text-sm text-muted">to</span>
            <select class="input" aria-label="To" value={s.live_quiet_end} onchange={(e) => save({ live_quiet_end: Number(e.currentTarget.value) })}>
              {#each hours as [h, label] (h)}<option value={h}>{label}</option>{/each}
            </select>
          </div>
          <p class="mt-1 text-xs text-muted">
            {s.live_quiet_start === s.live_quiet_end ? 'The same time twice: no quiet hours.' : "Nothing is refreshed during these hours, in the server's time zone."}
          </p>
        </div>
      </div>
    </section>

    <section class="card flex flex-col gap-3">
      <div>
        <h2 class="font-semibold">Suggested sources</h2>
        <p class="mt-1 text-sm text-muted">
          Everyone can switch these on in their Live Wire settings; they start switched off. Sources that people add themselves are private and aren't
          listed here.
        </p>
      </div>
      {#if live.sources.length}
        <ul class="divide-y divide-line">
          {#each live.sources as src (src.id)}
            <li class="flex items-center gap-2 py-2">
              <div class="min-w-0 flex-1">
                <div class="truncate text-sm">{src.title}</div>
                <div class="truncate text-xs text-muted">{siteName(src.site_url || src.url)}{src.page ? ' · no feed found' : ''}{src.checked_at ? ` · checked ${timeAgo(src.checked_at)}` : ''}</div>
                {#if src.error}<div class="text-xs text-danger">{src.error}</div>{/if}
              </div>
              <button class="icon-btn size-8" onclick={() => remove(src)} aria-label="Remove {src.title}"><Icon name="x" size={16} /></button>
            </li>
          {/each}
        </ul>
      {/if}
      <div><LiveAddSource added={(url) => !!live?.sources.some((x) => x.url === url)} onAdd={add} /></div>
    </section>

    <section class="card flex flex-col gap-3">
      <div class="flex items-start justify-between gap-4">
        <div>
          <h2 class="font-semibold">Refreshes</h2>
          <p class="mt-1 text-sm text-muted">
            {#if live.status.running}Refreshing now…
            {:else if live.status.next_run}Next one {soon(live.status.next_run)}.
            {:else if live.status.paused}None until a model is available.
            {:else}None while Live Wire is off, but you can try it with Run now.{/if}
          </p>
        </div>
        <button class="btn-outline shrink-0" onclick={runNow} disabled={starting || live.status.running || !s.live_model_id}>
          {live.status.running ? 'Running…' : 'Run now'}
        </button>
      </div>
      {#if live.runs.length}
        <ul class="divide-y divide-line">
          {#each live.runs as r (r.id)}
            <li class="py-2 text-sm">
              <div class="flex justify-between gap-3">
                <span>{timeAgo(r.started_at)}{#if r.manual}<span class="text-muted">{' · Run now'}</span>{/if}</span>
                <span class="shrink-0 text-muted">{r.finished_at ? took(r) : 'running…'}</span>
              </div>
              <div class="text-xs text-muted">
                {count(r.sources, 'source', 'sources')} checked{#if r.failed}, <span class="text-danger">{r.failed} failed</span>{/if}
                · {count(r.items, 'new item', 'new items')} · {count(r.entries, 'story', 'stories')} written
              </div>
              {#if r.error}<div class="text-xs text-danger">{r.error}</div>{/if}
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  </div>
{/if}
