<script lang="ts">
  import Icon from './Icon.svelte';

  // A text input with a filtered suggestion list drawn by the page, not the
  // browser: a native <datalist> popup can't be positioned or sized with CSS
  // (Chromium draws long lists detached and full height). Free text is
  // allowed; options matching `suggested` are listed first under their own
  // heading.
  let {
    id,
    value = $bindable(),
    options,
    suggested,
    suggestedLabel = 'Suggested',
    listLabel = 'models',
    placeholder = '',
    class: cls = '',
  }: {
    id: string;
    value: string;
    options: string[];
    suggested?: (o: string) => boolean;
    suggestedLabel?: string;
    listLabel?: string;
    placeholder?: string;
    class?: string;
  } = $props();

  let open = $state(false);
  let filter = $state(''); // what was typed since opening; empty lists everything
  let active = $state(0);
  let input: HTMLInputElement;
  let list = $state<HTMLUListElement>();

  const groups = $derived.by(() => {
    const f = filter.trim().toLowerCase();
    const shown = f ? options.filter((o) => o.toLowerCase().includes(f)) : options;
    const top = suggested ? shown.filter(suggested) : [];
    const rest = suggested ? shown.filter((o) => !suggested(o)) : shown;
    return { top, rest, all: [...top, ...rest] };
  });

  function show() {
    if (!options.length) return;
    filter = '';
    open = true;
    const i = groups.all.indexOf(value);
    active = i < 0 ? 0 : i;
    scrollActive();
  }

  function pick(o: string) {
    value = o;
    open = false;
    input.focus();
  }

  function scrollActive() {
    queueMicrotask(() => list?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: 'nearest' }));
  }

  function onkeydown(e: KeyboardEvent) {
    const n = groups.all.length;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) return show();
      if (!n) return;
      active = (active + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
      scrollActive();
    } else if (e.key === 'Enter' && open && n) {
      e.preventDefault();
      pick(groups.all[active]);
    } else if (e.key === 'Escape' && open) {
      e.preventDefault();
      open = false;
    }
  }

  function oninput() {
    filter = value;
    active = 0;
    open = options.length > 0;
  }
</script>

<div
  class="relative min-w-0 flex-1 {cls}"
  onfocusout={(e) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node)) open = false;
  }}
>
  <input
    {id}
    bind:this={input}
    class="input pr-9 font-mono"
    bind:value
    {placeholder}
    autocomplete="off"
    spellcheck="false"
    role="combobox"
    aria-expanded={open}
    aria-controls="{id}-list"
    aria-autocomplete="list"
    aria-activedescendant={open && groups.all.length ? `${id}-opt-${active}` : undefined}
    {oninput}
    {onkeydown}
    onclick={() => (open ? (open = false) : show())}
  />
  {#if options.length}
    <button
      type="button"
      tabindex="-1"
      class="absolute inset-y-0 right-0 flex w-9 items-center justify-center text-muted hover:text-text"
      aria-label="Show {listLabel}"
      onmousedown={(e) => e.preventDefault()}
      onclick={() => (open ? (open = false) : (input.focus(), show()))}
    >
      <Icon name="chevron-down" size={16} />
    </button>
  {/if}
  {#if open}
    <ul
      bind:this={list}
      id="{id}-list"
      role="listbox"
      class="scroll-thin absolute inset-x-0 top-full z-30 mt-1 max-h-72 overflow-y-auto rounded-lg border border-line bg-surface p-1 shadow-lg"
    >
      {#if !groups.all.length}
        <li class="px-2.5 py-2 text-sm text-muted">No matches. The name you typed will be used as is.</li>
      {/if}
      {#each groups.all as o, i (o)}
        {#if suggested && groups.top.length && groups.rest.length && (i === 0 || i === groups.top.length)}
          <li role="presentation" class="px-2.5 pb-1 pt-2 text-xs font-medium text-muted">
            {i === 0 ? suggestedLabel : 'Other ' + listLabel}
          </li>
        {/if}
        <!-- Keyboard is handled on the input (combobox pattern with aria-activedescendant). -->
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <li
          id="{id}-opt-{i}"
          data-i={i}
          role="option"
          aria-selected={o === value}
          class="flex cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 font-mono text-sm {i === active
            ? 'bg-surface-2'
            : ''}"
          onmousedown={(e) => e.preventDefault()}
          onmouseenter={() => (active = i)}
          onclick={() => pick(o)}
        >
          <span class="min-w-0 flex-1 truncate" title={o}>{o}</span>
          {#if o === value}<Icon name="check" size={14} class="shrink-0 text-accent" />{/if}
        </li>
      {/each}
    </ul>
  {/if}
</div>
