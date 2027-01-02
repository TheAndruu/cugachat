<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import Composer from '../components/Composer.svelte';
  import FolderChats from '../components/FolderChats.svelte';
  import Icon from '../components/Icon.svelte';
  import MessageView from '../components/MessageView.svelte';
  import Markdown from '../components/Markdown.svelte';
  import ModelPicker from '../components/ModelPicker.svelte';
  import Sheet from '../components/Sheet.svelte';
  import { api, ApiError } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import { link, router } from '../lib/router.svelte';
  import { deepestLeaf, defaultLeaf, pathTo, siblings } from '../lib/tree';
  import { canRecord } from '../lib/recorder';
  import type { Attachment, ContextEstimate, Conversation, ForkLink, Folder, Message, ReasoningEffort, Summary, ToolStep } from '../lib/types';

  // With folderId and no id: the folder's page, a new chat that is saved in
  // the folder, with the folder's chats listed above the composer.
  let { id, folderId }: { id?: string; folderId?: number } = $props();

  let conv = $state<Conversation | null>(null);
  let messages = $state<Message[]>([]);
  let leafId = $state('');
  let loading = $state(false);
  let notFound = $state(false);
  let modelId = $state<number | null>(app.pickModel());
  let webOn = $state(app.user?.settings.web_search ?? false);
  // New chats start with the last effort picked; existing chats keep their own.
  const lastEffort = () => (localStorage.getItem('reasoningEffort') || '') as ReasoningEffort;
  let effort = $state<ReasoningEffort>(lastEffort());
  let scroller: HTMLDivElement | undefined = $state();
  let stick = true;

  const path = $derived(pathTo(messages, leafId));
  // The summary the model currently gets in place of older messages on this
  // branch: the furthest-reaching one whose last message is on the path.
  let summaries = $state<Summary[]>([]);
  let summaryOpen = $state(false);
  let forks = $state<ForkLink[]>([]);
  let forkedFrom = $state<ForkLink | null>(null);
  const activeSummary = $derived.by(() => {
    let best: Summary | null = null;
    let bestAt = -1;
    for (const s of summaries) {
      const at = path.findIndex((m) => m.id === s.through_message_id);
      if (at >= bestAt && at >= 0) [best, bestAt] = [s, at];
    }
    return best;
  });
  const busy = $derived(messages.some((m) => m.status === 'streaming'));
  const model = $derived(app.models.find((m) => m.id === modelId));
  const webAvailable = $derived(!!app.config?.web_search_enabled);
  const sttAvailable = $derived(!!app.config?.stt_enabled && canRecord());
  const composerDisabled = $derived(app.models.length === 0 || !!conv?.deleted_at);
  const folder = $derived(folderId === undefined ? undefined : app.folders.find((f) => f.id === folderId));
  const folderMissing = $derived(!id && folderId !== undefined && !folder);
  // The open chat's folder, shown in the header. Read from the chat list,
  // which the options menu updates, so a move while the chat is open shows.
  const chatFolder = $derived.by(() => {
    if (!id || !conv) return undefined;
    const listed = app.conversations.find((c) => c.id === conv!.id);
    const fid = listed ? listed.folder_id : conv.folder_id;
    return fid === null ? undefined : app.folders.find((f) => f.id === fid);
  });
  // The header's new chat button stays in the folder being looked at: from
  // a chat in a folder, or the folder's own page, it starts one there.
  const newChatFolder = $derived(chatFolder ?? (id ? undefined : folder));
  const newChatHref = $derived(newChatFolder ? '/folders/' + newChatFolder.id : '/');
  function onNewChat(e: MouseEvent) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    // Already on that new chat page: nothing to navigate to, so go to the box.
    // (Compared by route, not path: /folders/5/ is the same page as /folders/5.)
    if (!id && newChatFolder?.id === folderId) composer?.focus();
    else router.go(newChatHref);
  }

  // --- context estimate for the meter in the composer ---
  let contextEst = $state<ContextEstimate | null>(null);
  let estSeq = 0;
  $effect(() => {
    // Re-estimate when the branch, model or web search changes, and once a
    // reply has finished (not while it streams).
    const params = new URLSearchParams();
    if (!modelId || busy) return;
    params.set('model_id', String(modelId));
    const leaf = path[path.length - 1]?.id;
    if (conv && leaf) {
      params.set('conversation_id', conv.id);
      params.set('leaf_id', leaf);
    }
    if (webOn && webAvailable) params.set('web', '1');
    const seq = ++estSeq;
    const t = setTimeout(() => {
      api
        .get<ContextEstimate>('/api/context?' + params)
        .then((e) => seq === estSeq && (contextEst = e))
        .catch(() => seq === estSeq && (contextEst = null));
    }, 250);
    return () => clearTimeout(t);
  });

  let composer: ReturnType<typeof Composer> | undefined = $state();
  // Text another page left for a new chat, such as a Live Wire story.
  $effect(() => {
    if (id || !composer || !app.draft) return;
    composer.setText(app.draft);
    composer.focus();
    app.draft = '';
  });

  // --- drag and drop files anywhere on the chat ---
  let dragDepth = 0;
  let dragging = $state(false);
  const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes('Files');
  function onDragEnter(e: DragEvent) {
    if (!hasFiles(e) || composerDisabled || notFound || folderMissing) return;
    dragDepth++;
    dragging = true;
  }
  function onDragOver(e: DragEvent) {
    if (!hasFiles(e) || composerDisabled || notFound || folderMissing) return;
    e.preventDefault();
    e.dataTransfer!.dropEffect = 'copy';
  }
  function onDragLeave(e: DragEvent) {
    if (!hasFiles(e)) return;
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) dragging = false;
  }
  function onDrop(e: DragEvent) {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dragDepth = 0;
    dragging = false;
    const files = e.dataTransfer?.files;
    if (files?.length && !composerDisabled && !notFound && !folderMissing) {
      composer?.addFiles(files);
      composer?.focus();
    }
  }

  // --- live streams ---
  // Replies keep generating on the server while the page is hidden. iOS
  // suspends hidden pages and often leaves their connections looking open
  // though nothing arrives, so the page catches up on its own: it reopens
  // streams when it comes back, when the network returns and when they go
  // quiet, and reloads the chat after a longer absence.
  interface Stream {
    es: EventSource;
    lastId: string;
    lastSeen: number; // any event, including the server's 15 s ping
  }
  const streams = new Map<string, Stream>();
  const STALL_MS = 35_000; // a bit over two missed pings
  const REFRESH_AFTER_MS = 30_000; // away this long: reload the chat
  let hiddenAt = 0;
  let offlineAt = 0;
  // Bumped when this page starts a send or regenerate, so a refresh that
  // was already in flight doesn't overwrite the new messages with its
  // older snapshot.
  let localSeq = 0;

  function msgById(mid: string) {
    return messages.find((m) => m.id === mid);
  }

  function attach(genId: string, from = '0') {
    streams.get(genId)?.es.close();
    const es = new EventSource(`/api/generations/${genId}/stream?from=${from}`);
    const st: Stream = { es, lastId: from, lastSeen: Date.now() };
    streams.set(genId, st);
    // Skip events at or below the last id applied. The server's replay
    // starts after `from`, so this is a safety net for overlapping
    // connections, not the main guard; callers that replay from 0 clear the
    // message first (load, refresh, resume).
    const on = <T,>(type: string, fn: (data: T) => void) =>
      es.addEventListener(type, (ev) => {
        const e = ev as MessageEvent;
        if (streams.get(genId) !== st) return; // replaced by a newer connection
        st.lastSeen = Date.now();
        // Id 0 is the saved reply of a generation that finished long ago:
        // always applied. Events without an id (pings) report the last one.
        const n = Number(e.lastEventId);
        if (n > 0 && type !== 'ping') {
          if (n <= Number(st.lastId)) return;
          st.lastId = e.lastEventId;
        }
        fn(JSON.parse(e.data) as T);
      });
    on('ping', () => {});
    on<string>('delta', (d) => {
      const m = msgById(genId);
      if (m) m.content += d;
      if (stick) scrollToBottom();
    });
    on<string>('reasoning', (d) => {
      const m = msgById(genId);
      if (m) m.reasoning = (m.reasoning || '') + d;
    });
    on<ToolStep[]>('tool', (steps) => {
      const m = msgById(genId);
      if (m) m.tool_steps = steps;
    });
    on<string>('title', (title) => {
      if (conv && !conv.title) {
        conv.title = title;
        app.upsertConversation({ ...conv });
      }
    });
    on<Message>('done', (final) => {
      es.close();
      streams.delete(genId);
      const i = messages.findIndex((m) => m.id === genId);
      if (i >= 0 && final?.id) messages[i] = { ...messages[i], ...final, attachments: messages[i].attachments };
      else if (i >= 0) messages[i].status = 'done';
      if (conv && msgById(genId)?.tool_steps?.some((s) => s.tool === 'summarize' && !s.error)) {
        const cid = conv.id;
        api
          .get<{ summaries: Summary[] }>(`/api/conversations/${cid}`)
          .then((d) => conv?.id === cid && (summaries = d.summaries))
          .catch(() => {});
      }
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

  // Reopen every unfinished reply from its last event. Deliberately done
  // even when the connection reports itself open: iOS leaves suspended
  // connections looking open though nothing will arrive. The server replays
  // what was missed, or sends the saved reply if it finished meanwhile.
  function resume() {
    for (const m of messages) {
      if (m.status !== 'streaming') continue;
      const s = streams.get(m.id);
      if (!s) {
        // No position to resume from: replay it all over a clean slate.
        m.content = '';
        m.reasoning = '';
        m.tool_steps = [];
      }
      attach(m.id, s?.lastId ?? '0');
    }
  }

  // Reload the open chat in place: replies that finished while away, and
  // messages sent from another device. Keeps the branch being viewed,
  // following it to any newer replies.
  async function refresh() {
    const target = conv?.id;
    if (!target || loading) return resume();
    const seq = localSeq;
    try {
      const d = await api.get<{
        conversation: Conversation;
        messages: Message[];
        summaries: Summary[];
        active_generations: string[];
        forks: ForkLink[];
        forked_from: ForkLink | null;
      }>(`/api/conversations/${target}`);
      if (conv?.id !== target) return; // navigated away meanwhile
      if (localSeq !== seq) return resume(); // a send started meanwhile; this snapshot is older
      closeStreams();
      const leaf = leafId;
      // Adopt model and effort only if they changed on the server (another
      // device); otherwise keep a choice made here that isn't sent yet.
      if (conv && d.conversation.model_id !== conv.model_id) modelId = app.pickModel(d.conversation.model_id);
      if (conv && d.conversation.reasoning_effort !== conv.reasoning_effort) effort = d.conversation.reasoning_effort;
      conv = d.conversation;
      messages = d.messages;
      summaries = d.summaries ?? [];
      forks = d.forks ?? [];
      forkedFrom = d.forked_from ?? null;
      leafId = leaf && msgById(leaf) ? deepestLeaf(messages, leaf) : d.conversation.current_leaf_id || defaultLeaf(messages);
      for (const g of d.active_generations) {
        const m = msgById(g);
        if (m) {
          m.content = '';
          m.reasoning = '';
          m.tool_steps = [];
          attach(g, '0');
        }
      }
      if (stick) scrollToBottom();
    } catch (e) {
      if (e instanceof ApiError && e.status === 404 && conv?.id === target) {
        // Deleted (e.g. from another device): say so, as load() does.
        closeStreams();
        notFound = true;
        return;
      }
      // Offline or a server hiccup: stay quiet and reconnect what's streaming.
      resume();
    }
  }

  function catchUp(away: number) {
    app.refreshConversations().catch(() => {});
    if (away >= REFRESH_AFTER_MS) refresh();
    else resume();
  }

  function onVisibility() {
    if (document.visibilityState === 'hidden') {
      hiddenAt = Date.now();
      return;
    }
    const away = hiddenAt ? Date.now() - hiddenAt : 0;
    hiddenAt = 0;
    catchUp(away);
  }
  // Restored from the back/forward cache: treat as a long absence.
  const onPageShow = (e: PageTransitionEvent) => e.persisted && catchUp(REFRESH_AFTER_MS);
  // Back online: catch up for as long as the connection was gone. While
  // hidden, leave it to the visibility handler (no connections in a
  // suspended page).
  const onOffline = () => (offlineAt = Date.now());
  const onOnline = () => {
    const away = offlineAt ? Date.now() - offlineAt : 0;
    offlineAt = 0;
    if (document.visibilityState === 'visible') catchUp(away);
  };

  // Streams that go quiet while the page is visible (a Wi-Fi to cellular
  // switch, a proxy dropping the connection) are reopened.
  const watchdog = setInterval(() => {
    if (document.visibilityState !== 'visible') return;
    const now = Date.now();
    for (const [genId, st] of streams) {
      if (now - st.lastSeen > STALL_MS && msgById(genId)?.status === 'streaming') attach(genId, st.lastId);
    }
  }, 10_000);

  document.addEventListener('visibilitychange', onVisibility);
  window.addEventListener('pageshow', onPageShow);
  window.addEventListener('online', onOnline);
  window.addEventListener('offline', onOffline);
  onDestroy(() => {
    document.removeEventListener('visibilitychange', onVisibility);
    window.removeEventListener('pageshow', onPageShow);
    window.removeEventListener('online', onOnline);
    window.removeEventListener('offline', onOffline);
    clearInterval(watchdog);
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
    // Consume it up front so a failed or superseded navigation can't leave
    // it set for an unrelated chat.
    const focusComposer = router.focusComposer === target && !!target;
    router.focusComposer = null;
    if (!target) {
      conv = null;
      messages = [];
      summaries = [];
      forks = [];
      forkedFrom = null;
      leafId = '';
      modelId = app.pickModel();
      effort = lastEffort();
      return;
    }
    loading = true;
    try {
      const d = await api.get<{
        conversation: Conversation;
        messages: Message[];
        summaries: Summary[];
        active_generations: string[];
        forks: ForkLink[];
        forked_from: ForkLink | null;
      }>(`/api/conversations/${target}`);
      if (id !== target) return; // navigated away meanwhile
      conv = d.conversation;
      messages = d.messages;
      summaries = d.summaries ?? [];
      forks = d.forks ?? [];
      forkedFrom = d.forked_from ?? null;
      leafId = d.conversation.current_leaf_id || defaultLeaf(d.messages);
      modelId = app.pickModel(d.conversation.model_id);
      effort = d.conversation.reasoning_effort;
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
      if (focusComposer) composer?.focus();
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
    const c = await api.post<Conversation>('/api/conversations', { model_id: modelId, folder_id: folder?.id ?? null });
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
    localSeq++;
    try {
      const c = await ensureConversation();
      const parent = parentId !== undefined ? parentId : (path[path.length - 1]?.id ?? null);
      const r = await api.post<{ user_message: Message; assistant_message: Message }>(`/api/conversations/${c.id}/messages`, {
        content,
        parent_id: parent,
        attachment_ids: attachments.map((a) => a.id),
        model_id: modelId,
        web_search: webOn && webAvailable,
        reasoning_effort: effort,
      });
      if (conv) conv.reasoning_effort = effort;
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
    localSeq++;
    try {
      const r = await api.post<{ assistant_message: Message }>(`/api/conversations/${conv.id}/messages/${m.id}/regenerate`, {
        model_id: modelId,
        web_search: webOn && webAvailable,
        reasoning_effort: effort,
      });
      conv.reasoning_effort = effort;
      messages.push(r.assistant_message);
      leafId = r.assistant_message.id;
      scrollToBottom(true);
      attach(r.assistant_message.id);
    } catch (e) {
      app.error(e);
    }
  }

  async function fork(m: Message) {
    if (!conv) return;
    try {
      const c = await api.post<Conversation>(`/api/conversations/${conv.id}/messages/${m.id}/fork`);
      app.upsertConversation(c);
      router.focusComposer = c.id;
      router.go('/c/' + c.id);
    } catch (e) {
      app.error(e);
    }
  }

  function openForkSource(e: MouseEvent) {
    if (!forkedFrom || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    router.focusMessage = forkedFrom.message_id || null;
    router.go('/c/' + forkedFrom.conversation_id);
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

{#snippet folderChip(f: Folder)}
  <!-- Under the model name on a phone, a pill beside it on a wide screen. -->
  <a
    href={'/folders/' + f.id}
    {@attach link}
    class="-mt-1.5 inline-flex min-w-0 max-w-[60vw] items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium text-accent hover:bg-accent-soft
      wide:ml-1 wide:mt-0 wide:max-w-xs wide:bg-accent-soft wide:px-2.5 wide:py-1 wide:hover:text-text"
    title="In folder {f.name}: open the folder"
  >
    <Icon name="folder" size={13} class="shrink-0" />
    <span class="truncate">{f.name}</span>
    <Icon name="chevron" size={12} class="shrink-0 opacity-70" />
  </a>
{/snippet}

<div
  class="relative flex h-full flex-col"
  ondragenter={onDragEnter}
  ondragover={onDragOver}
  ondragleave={onDragLeave}
  ondrop={onDrop}
  role="presentation"
>
  {#if dragging}
    <div
      class="pointer-events-none absolute inset-2 z-30 flex flex-col items-center justify-center gap-2 rounded-2xl border-2 border-dashed border-accent bg-bg/85 text-accent"
    >
      <Icon name="paperclip" size={28} />
      <p class="font-medium">Drop files to attach</p>
      <p class="text-xs text-muted">Images, PDFs and text files</p>
    </div>
  {/if}
  <header class="safe-top flex shrink-0 items-center gap-1 border-b border-line bg-bg px-2 py-1.5 wide:border-transparent">
    <button class="header-btn wide:hidden" onclick={() => (app.sidebarOpen = true)} aria-label="Open menu"><Icon name="menu" /></button>
    <div class="flex min-w-0 flex-1 flex-col items-center wide:flex-row wide:justify-start">
      {#if app.models.length}
        <div class="flex min-w-0 max-w-[70vw] wide:max-w-md"><ModelPicker models={app.models} bind:value={modelId} /></div>
      {/if}
      {#if chatFolder}{@render folderChip(chatFolder)}{/if}
    </div>
    <a href={newChatHref} onclick={onNewChat} class="header-btn wide:hidden" aria-label={newChatFolder ? `New chat in ${newChatFolder.name}` : 'New chat'}>
      <Icon name="plus" />
    </a>
  </header>

  <div bind:this={scroller} onscroll={onScroll} class="min-h-0 flex-1 overflow-y-auto scroll-thin">
    {#if notFound}
      <div class="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <p class="text-muted">This chat doesn't exist or was deleted.</p>
        <a href="/" {@attach link} class="btn-outline">Start a new chat</a>
      </div>
    {:else if folderMissing}
      <div class="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <p class="text-muted">This folder doesn't exist or was deleted.</p>
        <a href="/folders" {@attach link} class="btn-outline">All folders</a>
      </div>
    {:else if !id && folder && messages.length === 0}
      <FolderChats {folder} />
    {:else if !id && messages.length === 0}
      <div class="flex h-full flex-col items-center justify-center gap-2 p-6 text-center">
        <div class="mb-2 flex size-12 items-center justify-center rounded-2xl bg-accent-soft text-accent">
          <Icon name="sparkle" size={26} />
        </div>
        <h1 class="text-xl font-semibold">How can I help{app.user?.display_name ? `, ${app.user.display_name}` : ''}?</h1>
        {#if app.models.length === 0}
          {#if app.isAdmin}
            <p class="max-w-sm text-sm text-muted">
              No models are enabled yet. Add a provider and pick models in
              <a href="/admin/models" {@attach link} class="text-accent underline">Admin → Models</a>.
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
        {#if forkedFrom}
          <div class="flex items-center gap-3 text-xs text-muted">
            <span class="h-px flex-1 bg-line"></span>
            <a
              href={'/c/' + forkedFrom.conversation_id}
              onclick={openForkSource}
              class="flex min-w-0 items-center gap-1.5 hover:text-text"
              title="Open the original chat at this reply"
            >
              <Icon name="fork" size={13} class="shrink-0" />
              <span class="truncate">Forked from “<span class="underline">{forkedFrom.title || 'New chat'}</span>”</span>
            </a>
            <span class="h-px flex-1 bg-line"></span>
          </div>
        {/if}
        {#if loading && messages.length === 0}
          <p class="text-center text-sm text-muted">Loading…</p>
        {/if}
        {#each path as m (m.id)}
          {const sibs = $derived(siblings(messages, m))}
          {const forksHere = $derived(forks.filter((f) => f.message_id === m.id))}
          <MessageView
            message={m}
            chatTitle={conv?.title ?? ''}
            siblingIndex={sibs.findIndex((s) => s.id === m.id)}
            siblingCount={sibs.length}
            {busy}
            onSwitch={(dir) => switchSibling(m, dir)}
            onEdit={(text) => send(text, [], m.parent_id)}
            onRegenerate={() => regenerate(m)}
            onFork={() => fork(m)}
            forks={forksHere}
          />
          {#if activeSummary && m.id === activeSummary.through_message_id && m.id !== path[path.length - 1]?.id}
            <button
              class="flex items-center gap-3 text-xs text-muted hover:text-text"
              onclick={() => (summaryOpen = true)}
              title="The model gets a summary of everything above this line instead of the messages themselves"
            >
              <span class="h-px flex-1 bg-line"></span>
              <span class="flex shrink-0 items-center gap-1.5 whitespace-nowrap"
                ><Icon name="sparkle" size={13} /> Earlier messages summarized · <span class="underline">Show summary</span></span
              >
              <span class="h-px flex-1 bg-line"></span>
            </button>
          {/if}
        {/each}
      </div>
    {/if}
  </div>

  {#if !notFound && !folderMissing}
    {#if forkedFrom && !conv?.title}
      <div class="mx-auto w-full max-w-3xl px-3 pt-2">
        <a
          href={'/c/' + forkedFrom.conversation_id}
          onclick={openForkSource}
          class="inline-flex max-w-full items-center gap-1.5 rounded-full bg-accent-soft px-2.5 py-1 text-xs font-medium text-accent hover:text-text"
          title="Open the original chat at this reply"
        >
          <Icon name="fork" size={13} class="shrink-0" />
          <span class="truncate">New fork branch from “{forkedFrom.title || 'New chat'}”</span>
        </a>
      </div>
    {/if}
    <Composer
      bind:this={composer}
      {busy}
      {webAvailable}
      bind:webOn
      reasoning={model?.reasoning ?? ''}
      bind:effort
      onEffort={(e) => localStorage.setItem('reasoningEffort', e)}
      supportsVision={!!model?.supports_vision}
      context={contextEst}
      disabled={composerDisabled}
      {sttAvailable}
      sttMaxSeconds={app.config?.stt_max_seconds ?? 120}
      placeholder={folder && !id ? `New chat in ${folder.name}` : 'Message'}
      onSend={(c, a) => send(c, a)}
      onStop={stop}
    />
  {/if}
</div>

<Sheet bind:open={summaryOpen} title="What the model remembers">
  {#if activeSummary}
    <p class="mb-3 text-sm text-muted">
      This chat got too long for the model, so the messages above the line are sent as this summary instead.
    </p>
    <div class="rounded-lg bg-surface-2 p-3 text-sm"><Markdown text={activeSummary.content} streaming={false} /></div>
  {/if}
</Sheet>
