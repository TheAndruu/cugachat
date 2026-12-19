<script lang="ts">
  import Toggle from '../../components/Toggle.svelte';
  import type { AdminModel, ModelDetail, ModelPatch, ReasoningMode } from '../../lib/types';
  import { pricePerM } from '../../lib/util';

  // What a model on the admin's own server can do. Some servers say; the
  // admin can fill in the rest, or overrule them. Each change is saved right
  // away.
  let { model, onpatch }: { model: AdminModel; onpatch: (body: ModelPatch) => Promise<void> } = $props();

  const uid = $props.id();

  type NumberField = 'context_length' | 'input_cents_per_mtok' | 'cached_input_cents_per_mtok' | 'output_cents_per_mtok';
  const prices: [NumberField, string][] = [
    ['input_cents_per_mtok', 'Input'],
    ['cached_input_cents_per_mtok', 'Cached input'],
    ['output_cents_per_mtok', 'Output'],
  ];
  const priceFields = prices.map(([f]) => f);
  const reasoningNames: Record<ReasoningMode, string> = {
    '': 'None (the model decides)',
    effort: 'Low, Medium, High',
    toggle: 'Off, Low, Medium, High',
  };

  // Prices are typed in dollars and kept in cents. Emptying a field goes back
  // to what the server said, or to "not set".
  async function saveNumber(el: HTMLInputElement, field: NumberField) {
    const n = Number(el.value);
    if (el.value.trim() === '') await onpatch({ reset: [field] });
    else if (Number.isFinite(n)) await onpatch({ [field]: field === 'context_length' ? Math.round(n) : n * 100 });
    el.value = shown(field); // what was saved, or the old value if it was refused
  }
  function shown(field: NumberField): string {
    const v = model[field];
    if (field === 'context_length') return v ? String(v) : '';
    // A price of 0 is only "not set" if nobody said so.
    if (!v && !model.edited.includes(field) && model.detected[field] === undefined) return '';
    return String(Number((v / 100).toPrecision(10)));
  }

  const yesNo = (v: unknown) => (v ? 'yes' : 'no');
  const tokens = (n: number) => n.toLocaleString() + ' tokens';
  const pricesDetected = $derived(priceFields.some((f) => model.detected[f] !== undefined));
  const pricesEdited = $derived(priceFields.filter((f) => model.edited.includes(f)));
  const max = $derived(model.detected.max_context_length ?? 0);
</script>

<!-- Where a value comes from, and the way back to what the server said. -->
{#snippet source(field: ModelDetail, format: (v: unknown) => string)}
  {#if model.detected[field] !== undefined}
    <span class="block text-xs text-muted">
      {#if model.edited.includes(field)}
        Set by you. The server says: {format(model.detected[field])}.
        <button type="button" class="text-accent underline" onclick={() => onpatch({ reset: [field] })}>Use that</button>
      {:else}
        Detected from the server.
      {/if}
    </span>
  {/if}
{/snippet}

<div class="flex flex-col gap-3">
  <div>
    <label class="label text-xs" for="{uid}-ctx">Context window (tokens)</label>
    <input
      id="{uid}-ctx"
      class="input"
      type="number"
      min="1000"
      step="1"
      placeholder="Not set: 32000 is assumed"
      value={shown('context_length')}
      onchange={(e) => saveNumber(e.currentTarget, 'context_length')}
    />
    {@render source('context_length', (v) => tokens(Number(v)))}
    {#if model.detected.context_length === undefined}
      <p class="mt-1 text-xs text-muted">
        {#if max}
          This model supports up to {tokens(max)}, but the server often runs it with less. Enter the size it uses, or leave this empty:
          some servers say once the model is loaded, and CugaChat checks after each reply.
        {:else}
          Use the size the server actually runs the model with, which is often smaller than the model's maximum.
        {/if}
        If this is too high, the server may silently forget the start of long chats.
      </p>
    {/if}
  </div>
  <div class="flex items-center justify-between gap-4 text-sm">
    <div>
      Web search tools
      <span class="block text-xs text-muted">The model can call tools. Without this, CugaChat searches once for it.</span>
      {@render source('supports_tools', yesNo)}
    </div>
    <Toggle bind:checked={() => model.supports_tools, (v) => onpatch({ supports_tools: v })} label="Web search tools" />
  </div>
  <div class="flex items-center justify-between gap-4 text-sm">
    <div>
      Vision
      <span class="block text-xs text-muted">The model can see attached images.</span>
      {@render source('supports_vision', yesNo)}
    </div>
    <Toggle bind:checked={() => model.supports_vision, (v) => onpatch({ supports_vision: v })} label="Vision" />
  </div>
  <div>
    <label class="label text-xs" for="{uid}-reason">Reasoning choices in chats</label>
    <select
      id="{uid}-reason"
      class="input"
      value={model.reasoning}
      onchange={(e) => onpatch({ reasoning: e.currentTarget.value as ReasoningMode })}
    >
      {#each Object.entries(reasoningNames) as [id, name] (id)}<option value={id}>{name}</option>{/each}
    </select>
    {@render source('reasoning', (v) => reasoningNames[v as ReasoningMode])}
  </div>
  <fieldset>
    <legend class="label text-xs">Price per 1M tokens, in dollars</legend>
    <div class="grid grid-cols-3 gap-2">
      {#each prices as [field, label] (field)}
        <label class="text-xs text-muted">
          {label}
          <input class="input mt-1" type="number" min="0" step="any" placeholder="0" value={shown(field)} onchange={(e) => saveNumber(e.currentTarget, field)} />
        </label>
      {/each}
    </div>
    <p class="mt-1 text-xs text-muted">
      {#if pricesDetected && pricesEdited.length}
        Set by you. The server says: {pricePerM(model.detected.input_cents_per_mtok ?? 0)} in, {pricePerM(model.detected.output_cents_per_mtok ?? 0)} out.
        <button type="button" class="text-accent underline" onclick={() => onpatch({ reset: pricesEdited })}>Use that</button>
      {:else if pricesDetected}
        Detected from the server.
      {:else}
        Optional. Used for the costs under Usage. Leave empty for a local server.
      {/if}
    </p>
  </fieldset>
</div>
