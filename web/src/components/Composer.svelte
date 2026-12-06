<script lang="ts">
  import ContextMeter from './ContextMeter.svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import type { Attachment, ContextEstimate, ReasoningEffort, ReasoningMode } from '../lib/types';
  import { isTouch, prepareImage } from '../lib/util';

  let {
    busy,
    webAvailable,
    webOn = $bindable(false),
    reasoning = '',
    effort = $bindable(''),
    onEffort,
    supportsVision,
    context = null,
    disabled = false,
    onSend,
    onStop,
  }: {
    busy: boolean;
    webAvailable: boolean;
    webOn: boolean;
    reasoning?: ReasoningMode;
    effort?: ReasoningEffort;
    onEffort?: (e: ReasoningEffort) => void;
    supportsVision: boolean;
    context?: ContextEstimate | null;
    disabled?: boolean;
    onSend: (content: string, attachments: Attachment[]) => Promise<boolean>;
    onStop: () => void;
  } = $props();

  interface Pending {
    key: number;
    name: string;
    preview?: string;
    att?: Attachment;
    uploading: boolean;
  }

  let text = $state('');
  let pending = $state<Pending[]>([]);
  let textarea: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let keySeq = 0;

  const uploading = $derived(pending.some((p) => p.uploading));
  const canSend = $derived(!busy && !disabled && !uploading && (text.trim() !== '' || pending.some((p) => p.att)));
  const hasImage = $derived(pending.some((p) => p.att?.kind === 'image'));
  // Rough size of what's being typed, same rule as the server (≈4 chars/token).
  // Images count before they finish uploading; files once their text is known.
  const inputTokens = $derived(
    (text.trim() ? Math.ceil(text.length / 4) : 0) + pending.reduce((n, p) => n + (p.att?.tokens ?? (p.preview ? 1000 : 0)), 0),
  );
  // Unset, or "Off" on a model that can't stop reasoning, means the model's
  // lowest setting; the server applies the same rule.
  const lowest = $derived<ReasoningEffort>(reasoning === 'toggle' ? 'none' : 'low');
  const shownEffort = $derived<ReasoningEffort>(effort === '' || (effort === 'none' && reasoning !== 'toggle') ? lowest : effort);
  const effortLabels: Record<ReasoningEffort, string> = { '': '', none: 'Off', low: 'Low', medium: 'Medium', high: 'High' };

  function autosize() {
    if (!textarea) return;
    textarea.style.height = 'auto';
    textarea.style.height = Math.min(textarea.scrollHeight, window.innerHeight * 0.4) + 'px';
  }

  export async function addFiles(files: FileList | File[]) {
    for (const original of Array.from(files).slice(0, 10)) {
      const key = ++keySeq;
      const isImage = original.type.startsWith('image/');
      pending.push({ key, name: original.name, preview: isImage ? URL.createObjectURL(original) : undefined, uploading: true });
      try {
        const file = isImage ? await prepareImage(original) : original;
        const form = new FormData();
        form.append('file', file, file.name);
        const att = await api.upload<Attachment>('/api/attachments', form);
        const p = pending.find((x) => x.key === key);
        if (p) {
          p.att = att;
          p.uploading = false;
        }
      } catch (e) {
        app.error(e);
        remove(key, false);
      }
    }
  }

  function remove(key: number, deleteOnServer = true) {
    const p = pending.find((x) => x.key === key);
    if (!p) return;
    if (p.preview) URL.revokeObjectURL(p.preview);
    if (deleteOnServer && p.att) api.del(`/api/attachments/${p.att.id}`).catch(() => {});
    pending = pending.filter((x) => x.key !== key);
  }

  async function send() {
    if (!canSend) return;
    const content = text;
    const atts = pending.filter((p) => p.att).map((p) => p.att!);
    const ok = await onSend(content, atts);
    if (ok) {
      text = '';
      pending.forEach((p) => p.preview && URL.revokeObjectURL(p.preview));
      pending = [];
      requestAnimationFrame(autosize);
    }
  }

  function onKeydown(e: KeyboardEvent) {
    // Enter sends on desktop; on phones Enter is a newline and the button sends.
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && !isTouch()) {
      e.preventDefault();
      send();
    }
  }

  function onPaste(e: ClipboardEvent) {
    // Pasted screenshots and copied images or files become attachments.
    let files = Array.from(e.clipboardData?.files ?? []);
    if (!files.length) {
      files = Array.from(e.clipboardData?.items ?? [])
        .filter((i) => i.kind === 'file')
        .map((i) => i.getAsFile())
        .filter((f): f is File => !!f);
    }
    if (files.length) {
      e.preventDefault();
      addFiles(files);
    }
  }

  export function focus() {
    textarea?.focus();
  }
  export function setText(t: string) {
    text = t;
    requestAnimationFrame(autosize);
  }
</script>

<div class="safe-bottom mx-auto w-full max-w-3xl px-3 pt-2">
  <div class="rounded-2xl border border-line bg-surface shadow-sm focus-within:border-accent/60">
    {#if pending.length}
      <div class="flex gap-2 overflow-x-auto px-3 pt-3 scroll-thin">
        {#each pending as p (p.key)}
          <div class="relative shrink-0">
            {#if p.preview}
              <img src={p.preview} alt={p.name} class="size-16 rounded-lg border border-line object-cover" class:opacity-50={p.uploading} />
            {:else}
              <div class="flex h-16 w-36 items-center gap-2 rounded-lg border border-line bg-surface-2 px-2 text-xs" class:opacity-50={p.uploading}>
                <Icon name="file" size={18} class="shrink-0 text-muted" />
                <span class="line-clamp-2 break-all">{p.name}</span>
              </div>
            {/if}
            <button
              class="absolute -right-1.5 -top-1.5 flex size-6 items-center justify-center rounded-full border border-line bg-surface text-muted shadow hover:text-text"
              onclick={() => remove(p.key)}
              aria-label="Remove attachment"
            >
              <Icon name="x" size={13} />
            </button>
          </div>
        {/each}
      </div>
      {#if hasImage && !supportsVision}
        <p class="px-3 pt-1.5 text-xs text-danger">This model can't see images. Pick a vision model to include them.</p>
      {/if}
    {/if}
    <textarea
      bind:this={textarea}
      bind:value={text}
      oninput={autosize}
      onkeydown={onKeydown}
      onpaste={onPaste}
      rows="1"
      placeholder={disabled ? 'No models available yet' : 'Message'}
      {disabled}
      class="block max-h-[40vh] w-full resize-none bg-transparent px-4 pb-1 pt-3 text-base leading-relaxed outline-none placeholder:text-muted"
    ></textarea>
    <div class="flex items-center gap-1 px-2 pb-2">
      <input
        bind:this={fileInput}
        type="file"
        multiple
        class="hidden"
        accept="image/*,.pdf,.txt,.md,.markdown,.csv,.tsv,.json,.yaml,.yml,.toml,.xml,.html,.css,.js,.ts,.go,.py,.rb,.rs,.java,.kt,.swift,.c,.h,.cpp,.cs,.php,.sh,.sql,.log,.ini,.conf"
        onchange={(e) => {
          const t = e.currentTarget as HTMLInputElement;
          if (t.files) addFiles(t.files);
          t.value = '';
        }}
      />
      <button class="icon-btn" onclick={() => fileInput?.click()} aria-label="Attach files" {disabled}>
        <Icon name="paperclip" />
      </button>
      {#if webAvailable}
        <button
          class="flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-sm transition-colors {webOn
            ? 'bg-accent-soft text-accent'
            : 'text-muted hover:bg-surface-2'}"
          onclick={() => (webOn = !webOn)}
          aria-pressed={webOn}
          aria-label="Web search"
        >
          <Icon name="globe" size={17} />
          <span>Search</span>
        </button>
      {/if}
      {#if reasoning}
        <label
          class="relative flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-sm transition-colors {shownEffort !== lowest
            ? 'bg-accent-soft text-accent'
            : 'text-muted hover:bg-surface-2'}"
          title="How much the model thinks before answering"
        >
          <Icon name="brain" size={17} />
          <span>{effortLabels[shownEffort]}</span>
          <select
            class="absolute inset-0 cursor-pointer opacity-0"
            aria-label="Reasoning effort"
            value={shownEffort}
            onchange={(e) => {
              effort = e.currentTarget.value as ReasoningEffort;
              onEffort?.(effort);
            }}
            {disabled}
          >
            {#if reasoning === 'toggle'}<option value="none">Off</option>{/if}
            <option value="low">Low</option>
            <option value="medium">Medium</option>
            <option value="high">High</option>
          </select>
        </label>
      {/if}
      <div class="flex-1"></div>
      <ContextMeter estimate={context} input={inputTokens} />
      {#if busy}
        <button class="flex size-9 items-center justify-center rounded-full bg-text text-bg" onclick={onStop} aria-label="Stop">
          <Icon name="stop" size={16} />
        </button>
      {:else}
        <button
          class="flex size-9 items-center justify-center rounded-full bg-accent text-accent-fg transition-opacity disabled:opacity-30"
          onclick={send}
          disabled={!canSend}
          aria-label="Send"
        >
          <Icon name="send" size={18} />
        </button>
      {/if}
    </div>
  </div>
</div>
