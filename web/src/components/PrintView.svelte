<script lang="ts">
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import Markdown from './Markdown.svelte';
  import { isInstalledApp } from '../lib/recorder';
  import { fileName, isIOS, saveText } from '../lib/util';

  // One reply on a plain white page, to print or save. While it is open, only
  // the page prints (see "printing a reply" in app.css), so the browser's own
  // Print command works too.
  let { text, title, onClose }: { text: string; title: string; onClose: () => void } = $props();
  // window.print() does nothing in the iOS home-screen app, with no error. It
  // works in browsers on iOS and in the installed app on a Mac. Seen on an
  // iPhone, 2026-12-19.
  const canPrint = !(isIOS() && isInstalledApp());
  let closeBtn: HTMLButtonElement | undefined = $state();

  // Render at the end of <body>, outside #app, which is hidden when printing.
  function portal(node: HTMLElement) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }

  onMount(() => {
    // Browsers suggest the page title as the PDF's file name.
    const oldTitle = document.title;
    const oldFocus = document.activeElement as HTMLElement | null;
    const shell = document.getElementById('app');
    document.title = fileName(title);
    if (shell) shell.inert = true;
    closeBtn?.focus();
    return () => {
      document.title = oldTitle;
      if (shell) shell.inert = false;
      oldFocus?.focus({ preventScroll: true });
    };
  });
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && onClose()} />

<div use:portal class="print-view fixed inset-0 z-50 flex flex-col bg-bg" role="dialog" aria-modal="true" aria-label="Print or save reply">
  <div class="print-bar safe-top shrink-0 border-b border-line">
    <div class="flex items-center gap-2 px-3 py-2">
      <button bind:this={closeBtn} class="header-btn" onclick={onClose} aria-label="Close" title="Close"><Icon name="x" size={22} /></button>
      <div class="flex-1"></div>
      <button class="btn-outline" onclick={() => saveText(text, fileName(title) + '.md', 'text/markdown')}>
        <Icon name="download" size={16} /> Markdown
      </button>
      {#if canPrint}
        <button class="btn-primary" onclick={() => window.print()}><Icon name="printer" size={16} /> Print / PDF</button>
      {/if}
    </div>
  </div>
  <div class="print-scroll safe-bottom min-h-0 flex-1 overflow-y-auto sm:p-6">
    <div class="paper mx-auto min-h-full max-w-3xl p-5 sm:min-h-0 sm:rounded-lg sm:border sm:border-line sm:p-10">
      <Markdown {text} />
    </div>
  </div>
</div>
