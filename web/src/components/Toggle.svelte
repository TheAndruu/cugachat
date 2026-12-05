<script lang="ts">
  let {
    checked = $bindable(false),
    label = '',
    disabled = false,
    onchange,
  }: { checked: boolean; label?: string; disabled?: boolean; onchange?: (v: boolean) => void } = $props();
</script>

<button
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  {disabled}
  class="relative inline-flex h-6 w-10 shrink-0 items-center rounded-full transition-colors disabled:opacity-40 {checked ? 'bg-accent' : 'bg-surface-3'}"
  onclick={() => {
    checked = !checked;
    onchange?.(checked);
  }}
>
  <span class="inline-block size-5 rounded-full bg-white shadow transition-transform {checked ? 'translate-x-[18px]' : 'translate-x-0.5'}"></span>
</button>
