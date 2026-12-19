<script lang="ts">
  import Toggle from '../../components/Toggle.svelte';
  import type { AdminModel, ReasoningMode } from '../../lib/types';

  // What a model on the admin's own server can do: the server doesn't say, so
  // the admin fills it in. Each change is saved right away.
  let { model, onpatch }: { model: AdminModel; onpatch: (body: Partial<AdminModel>) => Promise<void> } = $props();

  const uid = $props.id();

  type NumberField = 'context_length' | 'input_cents_per_mtok' | 'cached_input_cents_per_mtok' | 'output_cents_per_mtok';

  // Empty means 0 ("not set"). Prices are typed in dollars and kept in cents.
  async function saveNumber(el: HTMLInputElement, field: NumberField) {
    const scale = field === 'context_length' ? 1 : 100;
    const n = Number(el.value || 0);
    if (Number.isFinite(n)) await onpatch({ [field]: field === 'context_length' ? Math.round(n) : n * scale });
    el.value = shown(field); // what was saved, or the old value if it was refused
  }
  function shown(field: NumberField): string {
    const v = model[field];
    if (!v) return '';
    return String(field === 'context_length' ? v : Number((v / 100).toPrecision(10)));
  }
  const prices: [NumberField, string][] = [
    ['input_cents_per_mtok', 'Input'],
    ['cached_input_cents_per_mtok', 'Cached input'],
    ['output_cents_per_mtok', 'Output'],
  ];
</script>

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
    <p class="mt-1 text-xs text-muted">
      Use the size the server actually runs the model with, which is often smaller than the model's maximum. If this is too high, the
      server may silently forget the start of long chats.
    </p>
  </div>
  <div class="flex items-center justify-between gap-4 text-sm">
    <span>Web search tools<span class="block text-xs text-muted">The model can call tools. Without this, CugaChat searches once for it.</span></span>
    <Toggle bind:checked={() => model.supports_tools, (v) => onpatch({ supports_tools: v })} label="Web search tools" />
  </div>
  <div class="flex items-center justify-between gap-4 text-sm">
    <span>Vision<span class="block text-xs text-muted">The model can see attached images.</span></span>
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
      <option value="">None (the model decides)</option>
      <option value="effort">Low, Medium, High</option>
      <option value="toggle">Off, Low, Medium, High</option>
    </select>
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
    <p class="mt-1 text-xs text-muted">Optional. Used for the costs under Usage. Leave empty for a local server.</p>
  </fieldset>
</div>
