<script lang="ts">
  import ContextMeter from './ContextMeter.svelte';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { app } from '../lib/app.svelte';
  import type { Attachment, ContextEstimate, ReasoningEffort, ReasoningMode } from '../lib/types';
  import { isTouch, prepareImage } from '../lib/util';
  import { filenameFor, formatSeconds, isInstalledApp, micBlockedMessage, micLevel, pickMimeType } from '../lib/recorder';
  import { speaker } from '../lib/speaker.svelte';
  import { onDestroy } from 'svelte';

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
    sttAvailable = false,
    sttMaxSeconds = 120,
    placeholder = 'Message',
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
    sttAvailable?: boolean;
    sttMaxSeconds?: number;
    placeholder?: string;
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

  const effortChoices = $derived<ReasoningEffort[]>(reasoning === 'toggle' ? ['none', 'low', 'medium', 'high'] : ['low', 'medium', 'high']);
  let effortOpen = $state(false);
  let effortMenu: HTMLDivElement | undefined = $state();
  let effortButton: HTMLButtonElement | undefined = $state();

  // Focus goes back to the pill, not the textarea: on a phone that would
  // raise the keyboard just for changing the setting.
  function closeEffort() {
    effortOpen = false;
    effortButton?.focus();
  }

  function pickEffort(e: ReasoningEffort) {
    effort = e;
    onEffort?.(e);
    closeEffort();
  }

  // A model switch (possibly from another device) closes the menu, so it
  // never reappears already open or keeps a stale set of choices.
  $effect(() => {
    void reasoning;
    effortOpen = false;
  });

  // While the effort menu is open, a tap elsewhere or Escape closes it.
  $effect(() => {
    if (!effortOpen) return;
    const outside = (e: PointerEvent) => {
      if (effortMenu && !effortMenu.contains(e.target as Node)) effortOpen = false;
    };
    const esc = (e: KeyboardEvent) => e.key === 'Escape' && closeEffort();
    window.addEventListener('pointerdown', outside);
    window.addEventListener('keydown', esc);
    return () => {
      window.removeEventListener('pointerdown', outside);
      window.removeEventListener('keydown', esc);
    };
  });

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

  // --- voice input: record, send to the server for transcription, insert the text ---

  let recState = $state<'idle' | 'recording' | 'transcribing'>('idle');
  let elapsed = $state(0);
  // Below these a recording holds no speech; the server refuses under 1 KB too.
  const MIN_RECORDING_MS = 500;
  const MIN_RECORDING_BYTES = 1024;
  let recorder: MediaRecorder | null = null;
  let stream: MediaStream | null = null;
  let chunks: Blob[] = [];
  let timer: ReturnType<typeof setInterval> | undefined;
  let cancelled = false;

  // Waveform: the mic's recent loudness, drawn as bars that scroll left in
  // the recording pill, so it's clear the mic is hearing you. Local only.
  const WAVE_BARS = 14;
  const WAVE_STEP_MS = 70;
  let audioCtx: AudioContext | null = null;
  let waveCanvas = $state<HTMLCanvasElement | undefined>();
  let waveFrame = 0;

  // Made during the tap: iOS keeps an AudioContext created later suspended.
  function newAudioContext(): AudioContext | null {
    const Ctx = window.AudioContext ?? (window as Window & { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    try {
      return Ctx ? new Ctx() : null;
    } catch {
      return null;
    }
  }

  function startWaveform(ctx: AudioContext, s: MediaStream) {
    const analyser = ctx.createAnalyser();
    analyser.fftSize = 1024;
    ctx.createMediaStreamSource(s).connect(analyser);
    void ctx.resume().catch(() => {});
    const samples = new Uint8Array(analyser.fftSize);
    const levels: number[] = new Array(WAVE_BARS).fill(0);
    let last = 0;
    const step = (now: number) => {
      waveFrame = requestAnimationFrame(step);
      if (now - last < WAVE_STEP_MS) return;
      last = now;
      analyser.getByteTimeDomainData(samples);
      levels.shift();
      levels.push(micLevel(samples));
      if (waveCanvas) drawWave(waveCanvas, levels);
    };
    waveFrame = requestAnimationFrame(step);
  }

  function drawWave(canvas: HTMLCanvasElement, levels: number[]) {
    const dpr = window.devicePixelRatio || 1;
    const w = Math.round(canvas.clientWidth * dpr);
    const h = Math.round(canvas.clientHeight * dpr);
    if (!w || !h) return;
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    const g = canvas.getContext('2d');
    if (!g) return;
    g.clearRect(0, 0, w, h);
    g.fillStyle = getComputedStyle(canvas).color;
    const slot = w / levels.length;
    const bar = Math.max(1, slot * 0.55);
    const min = 2 * dpr;
    levels.forEach((lv, i) => {
      const bh = Math.max(min, lv * h);
      const x = i * slot + (slot - bar) / 2;
      const y = (h - bh) / 2;
      g.beginPath();
      if (g.roundRect) g.roundRect(x, y, bar, bh, bar / 2);
      else g.rect(x, y, bar, bh);
      g.fill();
    });
  }

  function stopWaveform() {
    cancelAnimationFrame(waveFrame);
    void audioCtx?.close().catch(() => {});
    audioCtx = null;
  }

  function releaseMic() {
    clearInterval(timer);
    stopWaveform();
    window.removeEventListener('keydown', onRecKey);
    stream?.getTracks().forEach((t) => t.stop());
    stream = null;
    recorder = null;
  }

  function onRecKey(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      cancelRecording();
    }
  }

  async function startRecording() {
    if (recState !== 'idle') return;
    speaker.stop(); // or the microphone would hear it
    audioCtx = newAudioContext();
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    } catch (e) {
      stopWaveform();
      const denied = e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'SecurityError');
      app.toast(denied ? micBlockedMessage(isInstalledApp()) : 'No microphone found.', 'error');
      return;
    }
    const mimeType = pickMimeType((t) => MediaRecorder.isTypeSupported(t));
    recorder = new MediaRecorder(stream, mimeType ? { mimeType } : undefined);
    chunks = [];
    cancelled = false;
    recorder.ondataavailable = (e) => e.data.size && chunks.push(e.data);
    recorder.onstop = () => {
      const type = recorder?.mimeType || mimeType || 'audio/webm';
      releaseMic();
      const blob = new Blob(chunks, { type });
      if (cancelled || !blob.size) {
        recState = 'idle';
        return;
      }
      // A tap stopped at once still yields a few header bytes (iOS sends 5),
      // which speech servers reject with an unhelpful error.
      if (blob.size < MIN_RECORDING_BYTES || Date.now() - started < MIN_RECORDING_MS) {
        recState = 'idle';
        app.toast('Too short. Hold on a moment longer after tapping the mic.');
        return;
      }
      transcribe(blob);
    };
    const started = Date.now();
    recorder.start(1000);
    recState = 'recording';
    elapsed = 0;
    if (audioCtx) {
      try {
        startWaveform(audioCtx, stream);
      } catch {
        stopWaveform(); // the pill still shows the pulsing dot and timer
      }
    }
    timer = setInterval(() => {
      elapsed = (Date.now() - started) / 1000;
      if (elapsed >= sttMaxSeconds) stopRecording();
    }, 250);
    window.addEventListener('keydown', onRecKey);
  }

  function stopRecording() {
    if (recorder?.state === 'recording') recorder.stop();
  }

  function cancelRecording() {
    cancelled = true;
    stopRecording();
  }

  async function transcribe(blob: Blob) {
    recState = 'transcribing';
    try {
      const form = new FormData();
      form.append('audio', blob, filenameFor(blob.type));
      const { text: heard } = await api.upload<{ text: string }>('/api/stt/transcribe', form);
      if (heard) insertText(heard);
      else app.toast("Didn't catch anything. Try again closer to the mic.");
    } catch (e) {
      app.error(e);
    } finally {
      recState = 'idle';
    }
  }

  // Inserts at the cursor (or appends), with spaces so words don't run together.
  function insertText(t: string) {
    const start = textarea?.selectionStart ?? text.length;
    const end = textarea?.selectionEnd ?? text.length;
    const before = text.slice(0, start);
    const after = text.slice(end);
    const pre = before && !/\s$/.test(before) ? ' ' : '';
    const post = after && !/^\s/.test(after) ? ' ' : '';
    text = before + pre + t + post + after;
    const caret = (before + pre + t).length;
    requestAnimationFrame(() => {
      autosize();
      textarea?.focus();
      textarea?.setSelectionRange(caret, caret);
    });
  }

  onDestroy(() => {
    cancelled = true;
    if (recorder?.state === 'recording') recorder.stop();
    releaseMic();
  });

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
      placeholder={disabled ? 'No models available yet' : placeholder}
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
        <!-- A button menu, not a <select>: iOS Safari counts a select as a
             second form field and shows its prev/next bar over the keyboard. -->
        <div class="relative shrink-0" bind:this={effortMenu}>
          <button
            bind:this={effortButton}
            class="flex h-9 items-center gap-1.5 whitespace-nowrap rounded-full px-3 text-sm transition-colors {shownEffort !== lowest
              ? 'bg-accent-soft text-accent'
              : 'text-muted hover:bg-surface-2'}"
            title="How much the model thinks before answering"
            aria-label="Reasoning effort: {effortLabels[shownEffort]}"
            aria-expanded={effortOpen}
            onclick={() => (effortOpen = !effortOpen)}
            {disabled}
          >
            <Icon name="brain" size={17} />
            <span>{effortLabels[shownEffort]}</span>
          </button>
          {#if effortOpen}
            <div
              class="absolute bottom-full left-0 z-20 mb-2 min-w-32 rounded-xl border border-line bg-surface p-1 shadow-lg"
              role="group"
              aria-label="Reasoning effort"
            >
              {#each effortChoices as e (e)}
                <button
                  class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-sm {e === shownEffort ? 'text-accent' : 'hover:bg-surface-2'}"
                  aria-current={e === shownEffort}
                  onclick={() => pickEffort(e)}
                >
                  <span class="flex-1">{effortLabels[e]}</span>
                  {#if e === shownEffort}<Icon name="check" size={15} />{/if}
                </button>
              {/each}
            </div>
          {/if}
        </div>
      {/if}
      <div class="flex-1"></div>
      <!-- Too wide for a phone's composer row; tablets and desktops show it. -->
      <div class="hidden wide:block"><ContextMeter estimate={context} input={inputTokens} /></div>
      {#if sttAvailable}
        {#if recState === 'recording'}
          <button
            class="flex h-9 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full bg-danger-soft px-3 text-sm text-danger"
            onclick={stopRecording}
            aria-label="Stop recording and transcribe"
            title="Stop and transcribe (Esc to cancel)"
          >
            <span class="size-2 animate-pulse rounded-full bg-danger"></span>
            <canvas bind:this={waveCanvas} class="h-5 w-12" aria-hidden="true"></canvas>
            <span class="tabular-nums">{formatSeconds(elapsed)}</span>
            <Icon name="stop" size={14} />
          </button>
        {:else}
          <button
            class="icon-btn"
            onclick={startRecording}
            aria-label={recState === 'transcribing' ? 'Transcribing' : 'Dictate'}
            title={recState === 'transcribing' ? 'Transcribing…' : 'Dictate'}
            disabled={disabled || recState === 'transcribing'}
          >
            <Icon name="mic" class={recState === 'transcribing' ? 'animate-pulse' : ''} />
          </button>
        {/if}
      {/if}
      {#if busy}
        <button class="flex size-9 shrink-0 items-center justify-center rounded-full bg-text text-bg" onclick={onStop} aria-label="Stop">
          <Icon name="stop" size={16} />
        </button>
      {:else}
        <button
          class="flex size-9 shrink-0 items-center justify-center rounded-full bg-accent text-accent-fg transition-opacity disabled:opacity-30"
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
