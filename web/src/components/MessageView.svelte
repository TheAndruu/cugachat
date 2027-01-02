<script lang="ts">
  import { onDestroy } from 'svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import PrintView from './PrintView.svelte';
  import type { ForkLink, Message } from '../lib/types';
  import { app } from '../lib/app.svelte';
  import { router } from '../lib/router.svelte';
  import { speaker } from '../lib/speaker.svelte';
  import { speakable } from '../lib/speech';
  import { splitThink } from '../lib/tree';
  import { copyText, formatBytes, siteName } from '../lib/util';

  let {
    message,
    chatTitle,
    siblingIndex,
    siblingCount,
    busy,
    onSwitch,
    onEdit,
    onRegenerate,
    onFork,
    forks = [],
  }: {
    message: Message;
    chatTitle: string;
    siblingIndex: number;
    siblingCount: number;
    busy: boolean;
    onSwitch: (dir: -1 | 1) => void;
    onEdit: (text: string) => void;
    onRegenerate: () => void;
    onFork: () => void;
    forks?: ForkLink[];
  } = $props();

  let editing = $state(false);
  let draft = $state('');
  let copied = $state(false);
  let showReasoning = $state(false);
  let printing = $state(false);
  const modelLabel = (name: string) => app.models.find((m) => m.name === name)?.label ?? name.split('/').pop();

  const streaming = $derived(message.status === 'streaming');
  const parts = $derived.by(() => {
    const inline = splitThink(message.content);
    return { reasoning: (message.reasoning || '') + inline.reasoning, content: inline.content };
  });

  function startEdit() {
    draft = message.content;
    editing = true;
  }
  function saveEdit() {
    if (!draft.trim()) return;
    editing = false;
    onEdit(draft);
  }
  async function copy() {
    if (await copyText(parts.content)) {
      copied = true;
      setTimeout(() => (copied = false), 1500);
    }
  }
  // Regenerate takes two taps, so one by accident does nothing. The first arms
  // it for 2 seconds.
  let armed = $state(false);
  let armTimer: ReturnType<typeof setTimeout> | undefined;
  function disarm() {
    clearTimeout(armTimer);
    armed = false;
  }
  function tapRegenerate() {
    if (!armed) {
      armed = true;
      armTimer = setTimeout(disarm, 2000);
    } else {
      disarm();
      onRegenerate();
    }
  }
  let forkArmed = $state(false);
  let forkTimer: ReturnType<typeof setTimeout> | undefined;
  function disarmFork() {
    clearTimeout(forkTimer);
    forkArmed = false;
  }
  function tapFork() {
    if (!forkArmed) {
      forkArmed = true;
      forkTimer = setTimeout(disarmFork, 2000);
    } else {
      disarmFork();
      onFork();
    }
  }
  function openFork(e: MouseEvent, f: ForkLink) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    // Only an untitled fork is waiting for its first prompt; older forks are
    // just being opened to read.
    if (!f.title) router.focusComposer = f.conversation_id;
    router.go('/c/' + f.conversation_id);
  }
  const reading = $derived(speaker.activeId === message.id);
  // Some replies have nothing to say, e.g. only an image or emoji. Not worked
  // out while streaming, when the text changes constantly.
  const canRead = $derived(!!app.config?.tts_enabled && !streaming && speakable(parts.content).length > 0);
  function toggleReading() {
    if (reading) speaker.stop();
    else speaker.read(message.id, parts.content).catch((e) => app.error(e));
  }
  // Leaving the chat, or switching to another version of the reply.
  onDestroy(() => {
    clearTimeout(armTimer);
    clearTimeout(forkTimer);
    if (reading) speaker.stop();
  });
</script>

{#snippet switcher()}
  {#if siblingCount > 1}
    <div class="flex items-center text-xs text-muted">
      <button class="icon-btn size-8" disabled={siblingIndex === 0 || busy} onclick={() => onSwitch(-1)} aria-label="Previous version">
        <Icon name="left" size={20} />
      </button>
      <span class="tabular-nums">{siblingIndex + 1}/{siblingCount}</span>
      <button class="icon-btn size-8" disabled={siblingIndex === siblingCount - 1 || busy} onclick={() => onSwitch(1)} aria-label="Next version">
        <Icon name="right" size={20} />
      </button>
    </div>
  {/if}
{/snippet}

{#if message.role === 'user'}
  <div class="group flex flex-col items-end" id={'m-' + message.id}>
    {#if message.attachments.length}
      <div class="mb-1.5 flex max-w-[85%] flex-wrap justify-end gap-2">
        {#each message.attachments as a (a.id)}
          {#if a.kind === 'image'}
            <a href={'/api/attachments/' + a.id} target="_blank" rel="noopener">
              <img src={'/api/attachments/' + a.id} alt={a.filename} class="max-h-48 max-w-[14rem] rounded-xl border border-line object-cover" loading="lazy" />
            </a>
          {:else}
            <a href={'/api/attachments/' + a.id} class="flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-2 text-sm">
              <Icon name="file" size={18} class="text-muted" />
              <span class="max-w-[12rem] truncate">{a.filename}</span>
              <span class="text-xs text-muted">{formatBytes(a.size)}</span>
            </a>
          {/if}
        {/each}
      </div>
    {/if}
    {#if editing}
      <div class="w-full max-w-[85%]">
        <textarea class="input min-h-24 resize-y" bind:value={draft}></textarea>
        <div class="mt-2 flex justify-end gap-2">
          <button class="btn-ghost" onclick={() => (editing = false)}>Cancel</button>
          <button class="btn-primary" onclick={saveEdit} disabled={busy}>Send</button>
        </div>
      </div>
    {:else if message.content}
      <div class="max-w-[85%] whitespace-pre-wrap rounded-2xl rounded-br-md bg-user px-4 py-2.5 leading-relaxed [overflow-wrap:anywhere]">
        {message.content}
      </div>
    {/if}
    {#if !editing}
      <div class="mt-1 flex items-center gap-0.5 opacity-100 transition-opacity sm:opacity-0 sm:group-hover:opacity-100 sm:focus-within:opacity-100">
        {@render switcher()}
        <button class="icon-btn size-8" onclick={startEdit} disabled={busy} aria-label="Edit message"><Icon name="edit" size={20} /></button>
        <button class="icon-btn size-8" onclick={() => copyText(message.content)} aria-label="Copy message"><Icon name="copy" size={20} /></button>
      </div>
    {/if}
  </div>
{:else}
  <div class="group" id={'m-' + message.id}>
    {#if message.tool_steps.length}
      <div class="mb-2 flex flex-col gap-1.5">
        {#each message.tool_steps as step, i (i)}
          {#if step.tool === 'summarize'}
            <div class="flex items-center gap-2 rounded-lg border border-line bg-surface px-3 py-2 text-sm {step.error ? 'text-danger' : 'text-muted'}">
              <Icon name={step.error ? 'alert' : 'sparkle'} size={15} class="shrink-0" />
              <span class="min-w-0 flex-1"
                >{step.error ||
                  (step.input && step.input !== message.model_name
                    ? `Summarized earlier messages with ${modelLabel(step.input)} to fit this model's memory`
                    : "Summarized earlier messages to fit this model's memory")}</span
              >
            </div>
          {:else if step.tool === 'skip_links'}
            <div class="flex items-center gap-2 rounded-lg border border-line bg-surface px-3 py-2 text-sm text-muted">
              <Icon name="alert" size={15} class="shrink-0" />
              <span class="min-w-0 flex-1">Too many links to read at once: {step.input} skipped</span>
            </div>
          {:else}
          <details class="rounded-lg border border-line bg-surface text-sm">
            <summary class="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-muted">
              <Icon name={step.tool === 'web_search' ? 'search' : 'link'} size={15} />
              <span class="min-w-0 flex-1 truncate">
                {#if step.tool === 'web_search'}Searched “{step.input}”{:else}Read {siteName(step.input) || step.input}{/if}
              </span>
              {#if step.error}
                <span class="text-danger">failed</span>
              {:else if step.sources?.length}
                <span class="text-xs">{step.sources.length} {step.sources.length === 1 ? 'source' : 'sources'}</span>
              {/if}
            </summary>
            <div class="border-t border-line px-3 py-2">
              {#if step.error}
                <p class="text-danger">{step.error}</p>
              {/if}
              {#each step.sources ?? [] as s}
                <a href={s.url} target="_blank" rel="noopener noreferrer" class="block truncate py-0.5 text-accent hover:underline">
                  {s.title || s.url} <span class="text-muted">· {siteName(s.url) || s.url}</span>
                </a>
              {/each}
            </div>
          </details>
          {/if}
        {/each}
      </div>
    {/if}

    {#if parts.reasoning}
      <div class="mb-2">
        <button class="flex items-center gap-1.5 text-sm text-muted hover:text-text" onclick={() => (showReasoning = !showReasoning)}>
          <Icon name="brain" size={15} />
          {streaming && !parts.content ? 'Thinking…' : 'Thoughts'}
          <Icon name={showReasoning ? 'chevron-down' : 'chevron'} size={14} />
        </button>
        {#if showReasoning}
          <div class="mt-1.5 whitespace-pre-wrap border-l-2 border-line pl-3 text-sm leading-relaxed text-muted">{parts.reasoning}</div>
        {/if}
      </div>
    {/if}

    {#if parts.content}
      <Markdown text={parts.content} {streaming} />
    {:else if streaming && !parts.reasoning}
      <div class="flex h-7 items-center gap-1" aria-label="Waiting for reply">
        <span class="size-2 animate-pulse rounded-full bg-muted"></span>
        <span class="size-2 animate-pulse rounded-full bg-muted [animation-delay:150ms]"></span>
        <span class="size-2 animate-pulse rounded-full bg-muted [animation-delay:300ms]"></span>
      </div>
    {/if}

    {#if message.status === 'error'}
      <div class="mt-2 flex items-start gap-2 rounded-lg bg-danger-soft px-3 py-2 text-sm text-danger">
        <Icon name="alert" size={16} class="mt-0.5 shrink-0" />
        <span>{message.error || 'Something went wrong.'}</span>
      </div>
    {:else if message.status === 'interrupted'}
      <p class="mt-2 text-sm text-muted">⚠ {message.error || 'This reply was interrupted.'}</p>
    {:else if message.status === 'stopped'}
      <p class="mt-2 text-sm text-muted">Stopped.</p>
    {/if}

    {#if !streaming}
      <!-- relative: keeps the sr-only text below from stretching the app's scroll height. -->
      <div class="relative mt-1 flex items-center gap-0.5 text-muted">
        <!-- Kept away from Read aloud, so it isn't tapped by accident. -->
        <button
          class="icon-btn relative size-8 {armed ? 'text-accent!' : ''}"
          onclick={tapRegenerate}
          disabled={busy}
          aria-label={armed ? 'Tap again to regenerate' : 'Regenerate reply'}
          title={armed ? 'Tap again to regenerate' : 'Regenerate reply'}
        >
          <Icon name="refresh" size={20} />
          <!-- Taps left -->
          <span class="absolute right-0 bottom-0 flex size-3.5 items-center justify-center rounded-full bg-bg text-[10px] leading-none font-semibold" aria-hidden="true">
            {armed ? 1 : 2}
          </span>
        </button>
        <span class="sr-only" role="status">{armed ? 'Tap again to regenerate' : ''}</span>
        {@render switcher()}
        <button
          class="icon-btn relative size-8 {forkArmed ? 'text-accent!' : ''}"
          onclick={tapFork}
          aria-label={forkArmed ? 'Tap again to fork this chat' : 'Fork this chat from here'}
          title={forkArmed ? 'Tap again to fork this chat' : 'Fork this chat from here'}
        >
          <Icon name="fork" size={20} />
          <!-- Taps left -->
          <span class="absolute right-0 bottom-0 flex size-3.5 items-center justify-center rounded-full bg-bg text-[10px] leading-none font-semibold" aria-hidden="true">
            {forkArmed ? 1 : 2}
          </span>
        </button>
        <span class="sr-only" role="status">{forkArmed ? 'Tap again to fork this chat' : ''}</span>
        {#if parts.content}
          <button class="icon-btn size-8" onclick={() => (printing = true)} aria-label="Print or save reply" title="Print or save">
            <Icon name="printer" size={20} />
          </button>
        {/if}
        <button class="icon-btn size-8" onclick={copy} aria-label="Copy reply"><Icon name={copied ? 'check' : 'copy'} size={20} /></button>
        {#if reading || canRead}
          <button
            class="icon-btn size-8 {reading ? 'text-accent' : ''}"
            onclick={toggleReading}
            aria-label={reading ? 'Stop reading' : 'Read aloud'}
            title={reading ? 'Stop reading' : 'Read aloud'}
          >
            <Icon name={reading ? 'stop' : 'speaker'} size={20} class={reading && speaker.loading ? 'animate-pulse' : ''} />
          </button>
        {/if}
        {#if message.model_name}
          <span class="ml-1 truncate text-xs opacity-0 transition-opacity group-hover:opacity-100">{message.model_name.split('/').pop()}</span>
        {/if}
      </div>
    {/if}
    {#if forks.length}
      <div class="mt-1 flex flex-wrap items-center gap-1.5 text-xs text-muted">
        <Icon name="fork" size={13} class="shrink-0" />
        {#each forks as f (f.conversation_id)}
          <a
            href={'/c/' + f.conversation_id}
            onclick={(e) => openFork(e, f)}
            class="rounded-full bg-surface-2 px-2 py-0.5 hover:text-text"
            title="Open this forked chat"
          >Forked to “{f.title || 'New chat'}”</a>
        {/each}
      </div>
    {/if}
  </div>
  {#if printing}
    <PrintView text={parts.content} title={chatTitle} onClose={() => (printing = false)} />
  {/if}
{/if}
