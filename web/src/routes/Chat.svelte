<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import Composer from '../components/Composer.svelte';
  import Icon from '../components/Icon.svelte';
  import MessageView from '../components/MessageView.svelte';
  import { api, ApiError } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { link, router } from '../lib/router.svelte';
  import { deepestLeaf, defaultLeaf, pathTo, siblings } from '../lib/tree';
  import type { Attachment, Conversation, Message, ToolStep } from '../lib/types';

  let { id }: { id?: string } = $props();

  let conv = $state<Conversation | null>(null);
  let messages = $state<Message[]>([]);
  let leafId = $state('');
  let loading = $state(false);
  let notFound = $state(false);
  let modelId = $state<number | null>(app.pickModel());
  let webOn = $state(app.user?.settings.web_search ?? false);
  let scroller: HTMLDivElement | undefined = $state();
  let stick = true;

  const path = $derived(pathTo(messages, leafId));
  const busy = $derived(messages.some((m) => m.status === 'streaming'));
  const model = $derived(app.models.find((m) => m.id === modelId));
  const webAvailable = $derived(!!app.config?.web_search_enabled);

  // --- live streams ---
  interface Stream {
    es: EventSource;
    lastId: string;
  }
  const streams = new Map<string, Stream>();

  function msgById(mid: string) {
    return messages.find((m) => m.id === mid);
  }

  function attach(genId: string, from = '0') {
    streams.get(genId)?.es.close();
    const es = new EventSource(`/api/generations/${genId}/stream?from=${from}`);
    const st: Stream = { es, lastId: from };
    streams.set(genId, st);
    const track = (e: MessageEvent) => {
      if (e.lastEventId) st.lastId = e.lastEventId;
      return JSON.parse(e.data);
    };
    es.addEventListener('delta', (e) => {
      const m = msgById(genId);
      const d = track(e as MessageEvent) as string;
      if (m) m.content += d;
      if (stick) scrollToBottom();
    });
    es.addEventListener('reasoning', (e) => {
      const m = msgById(genId);
      const d = track(e as MessageEvent) as string;
      if (m) m.reasoning = (m.reasoning || '') + d;
    });
    es.addEventListener('tool', (e) => {
      const m = msgById(genId);
      const steps = track(e as MessageEvent) as ToolStep[];
      if (m) m.tool_steps = steps;
    });
    es.addEventListener('title', (e) => {
      const title = track(e as MessageEvent) as string;
      if (conv && !conv.title) {
        conv.title = title;
        app.upsertConversation({ ...conv });
      }
    });
    es.addEventListener('done', (e) => {
      const final = track(e as MessageEvent) as Message;
      es.close();
      streams.delete(genId);
      const i = messages.findIndex((m) => m.id === genId);
      if (i >= 0 && final?.id) messages[i] = { ...messages[i], ...final, attachments: messages[i].attachments };
      else if (i >= 0) messages[i].status = 'done';
      app.refreshConversations().catch(() => {});
      // Titles can land just after the reply on slow title models.
      if (conv && !conv.title) setTimeout(() => app.refreshConversations().catch(() => {}), 4000);
    });
    es.onerror = () => {
      // EventSource retries on its own; if the browser gave up (e.g. after the
      // phone slept), reconnect from the last event we saw.
      if (es.readyState === EventSource.CLOSED && streams.get(genId) === st) {
        setTimeout(() => {
          if (streams.get(genId) === st && msgById(genId)?.status === 'streaming') attach(genId, st.lastId);
        }, 2000);
      }
    };
  }

  function closeStreams() {
    streams.forEach((s) => s.es.close());
    streams.clear();
  }

  function onVisible() {
    if (document.visibilityState !== 'visible') return;
    for (const m of messages) {
      if (m.status !== 'streaming') continue;
      const s = streams.get(m.id);
      if (!s || s.es.readyState === EventSource.CLOSED) attach(m.id, s?.lastId ?? '0');
    }
  }
  document.addEventListener('visibilitychange', onVisible);
  onDestroy(() => {
    document.removeEventListener('visibilitychange', onVisible);
    closeStreams();
  });

  // --- loading ---
  $effect(() => {
    const target = id;
    if (target && conv?.id === target) return; // we just created it; already loaded
    load(target);
  });

  async function load(target?: string) {
    closeStreams();
    notFound = false;
    if (!target) {
      conv = null;
      messages = [];
      leafId = '';
      modelId = app.pickModel();
      return;
    }
    loading = true;
    try {
      const d = await api.get<{ conversation: Conversation; messages: Message[]; active_generations: string[] }>(
        `/api/conversations/${target}`,
      );
      if (id !== target) return; // navigated away meanwhile
      conv = d.conversation;
      messages = d.messages;
      leafId = d.conversation.current_leaf_id || defaultLeaf(d.messages);
      modelId = app.pickModel(d.conversation.model_id);
      for (const g of d.active_generations) {
        const m = msgById(g);
        if (m) {
          // Replay the whole generation from the server's buffer.
          m.content = '';
          m.reasoning = '';
          m.tool_steps = [];
          attach(g, '0');
        }
      }
      await tick();
      if (router.focusMessage) focusMessage(router.focusMessage);
      else scrollToBottom(true);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) notFound = true;
      else app.error(e);
    } finally {
      loading = false;
    }
  }

  async function focusMessage(mid: string) {
    router.focusMessage = null;
    if (!msgById(mid)) return;
    if (!path.some((m) => m.id === mid)) leafId = deepestLeaf(messages, mid);
    await tick();
    const el = document.getElementById('m-' + mid);
    el?.scrollIntoView({ block: 'center' });
    el?.animate([{ backgroundColor: 'var(--accent-soft)' }, { backgroundColor: 'transparent' }], { duration: 1800 });
  }

  function scrollToBottom(force = false) {
    if (!scroller) return;
    if (force) stick = true;
    requestAnimationFrame(() => scroller && (scroller.scrollTop = scroller.scrollHeight));
  }

  function onScroll() {
    if (!scroller) return;
    stick = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 80;
  }

  // --- actions ---
  async function ensureConversation(): Promise<Conversation> {
    if (conv) return conv;
    const c = await api.post<Conversation>('/api/conversations', { model_id: modelId });
    conv = c;
    app.upsertConversation(c);
    router.go('/c/' + c.id);
    return c;
  }

  async function send(content: string, attachments: Attachment[], parentId?: string | null): Promise<boolean> {
    if (!modelId) {
      app.toast('No model selected', 'error');
      return false;
    }
    try {
      const c = await ensureConversation();
      const parent = parentId !== undefined ? parentId : (path[path.length - 1]?.id ?? null);
      const r = await api.post<{ user_message: Message; assistant_message: Message }>(`/api/conversations/${c.id}/messages`, {
        content,
        parent_id: parent,
        attachment_ids: attachments.map((a) => a.id),
        model_id: modelId,
        web_search: webOn && webAvailable,
      });
      messages.push(r.user_message, r.assistant_message);
      leafId = r.assistant_message.id;
      scrollToBottom(true);
      attach(r.assistant_message.id);
      return true;
    } catch (e) {
      app.error(e);
      return false;
    }
  }

  async function regenerate(m: Message) {
    if (!conv || !modelId) return;
    try {
      const r = await api.post<{ assistant_message: Message }>(`/api/conversations/${conv.id}/messages/${m.id}/regenerate`, {
        model_id: modelId,
        web_search: webOn && webAvailable,
      });
      messages.push(r.assistant_message);
      leafId = r.assistant_message.id;
      scrollToBottom(true);
      attach(r.assistant_message.id);
    } catch (e) {
      app.error(e);
    }
  }

  async function switchSibling(m: Message, dir: -1 | 1) {
    if (!conv) return;
    const sibs = siblings(messages, m);
    const target = sibs[sibs.findIndex((s) => s.id === m.id) + dir];
    if (!target) return;
    leafId = deepestLeaf(messages, target.id);
    api.put(`/api/conversations/${conv.id}/leaf`, { message_id: target.id }).catch((e) => app.error(e));
  }

  function stop() {
    for (const m of messages) if (m.status === 'streaming') api.post(`/api/generations/${m.id}/stop`).catch(() => {});
  }
</script>

<div class="flex h-full flex-col">
  <header class="safe-top flex shrink-0 items-center gap-1 border-b border-line bg-bg/90 px-2 py-1.5 backdrop-blur md:border-transparent">
    <button class="icon-btn md:hidden" onclick={() => (app.sidebarOpen = true)} aria-label="Open menu"><Icon name="menu" /></button>
    <div class="flex min-w-0 flex-1 justify-center md:justify-start">
      {#if app.models.length}
        <label class="relative flex min-w-0 items-center">
          <span class="sr-only">Model</span>
          <select
            class="max-w-[60vw] cursor-pointer appearance-none truncate rounded-lg bg-transparent py-2 pl-3 pr-8 text-[15px] font-medium hover:bg-surface-2 md:max-w-md"
            bind:value={modelId}
          >
            {#each app.models as m (m.id)}
              <option value={m.id}>{m.label}</option>
            {/each}
          </select>
          <Icon name="chevron-down" size={16} class="pointer-events-none absolute right-2.5 text-muted" />
        </label>
      {/if}
    </div>
    <a href="/" use:link class="icon-btn md:hidden" aria-label="New chat"><Icon name="plus" /></a>
  </header>

  <div bind:this={scroller} onscroll={onScroll} class="min-h-0 flex-1 overflow-y-auto scroll-thin">
    {#if notFound}
      <div class="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <p class="text-muted">This chat doesn't exist or was deleted.</p>
        <a href="/" use:link class="btn-outline">Start a new chat</a>
      </div>
    {:else if !id && messages.length === 0}
      <div class="flex h-full flex-col items-center justify-center gap-2 p-6 text-center">
        <div class="mb-2 flex size-12 items-center justify-center rounded-2xl bg-accent-soft text-accent">
          <Icon name="sparkle" size={26} />
        </div>
        <h1 class="text-xl font-semibold">How can I help{app.user?.display_name ? `, ${app.user.display_name}` : ''}?</h1>
        {#if app.models.length === 0}
          {#if app.isAdmin}
            <p class="max-w-sm text-sm text-muted">
              No models are enabled yet. Add your DeepInfra key and pick models in
              <a href="/admin/models" use:link class="text-accent underline">Admin → Models</a>.
            </p>
          {:else}
            <p class="max-w-sm text-sm text-muted">No models are available yet. Ask your admin to enable some.</p>
          {/if}
        {:else if model}
          <p class="text-sm text-muted">
            {model.label}{model.zdr ? ' · zero data retention' : ''}
          </p>
        {/if}
      </div>
    {:else}
      <div class="mx-auto flex max-w-3xl flex-col gap-6 px-4 py-6">
        {#if loading && messages.length === 0}
          <p class="text-center text-sm text-muted">Loading…</p>
        {/if}
        {#each path as m (m.id)}
          {@const sibs = siblings(messages, m)}
          <MessageView
            message={m}
            siblingIndex={sibs.findIndex((s) => s.id === m.id)}
            siblingCount={sibs.length}
            {busy}
            onSwitch={(dir) => switchSibling(m, dir)}
            onEdit={(text) => send(text, [], m.parent_id)}
            onRegenerate={() => regenerate(m)}
          />
        {/each}
      </div>
    {/if}
  </div>

  {#if !notFound}
    <Composer
      {busy}
      {webAvailable}
      bind:webOn
      supportsVision={!!model?.supports_vision}
      disabled={app.models.length === 0 || !!conv?.deleted_at}
      onSend={(c, a) => send(c, a)}
      onStop={stop}
    />
  {/if}
</div>
