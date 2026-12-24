<script lang="ts">
  import Icon from './Icon.svelte';
  import type { LiveEntry } from '../lib/types';
  import { siteName, timeAgo } from '../lib/util';

  let { entry, onAsk, onExclude }: { entry: LiveEntry; onAsk: () => void; onExclude: () => void } = $props();

  const FEW = 3;
  let imageFailed = $state(false);
  let allLinks = $state(false);
  // Its topics go from specific to broad; the broadest labels the story.
  const label = $derived(entry.topics[entry.topics.length - 1]);
  const paragraphs = $derived(entry.summary.split('\n').filter((p) => p.trim()));
  const links = $derived(allLinks || entry.links.length <= FEW + 1 ? entry.links : entry.links.slice(0, FEW));
</script>

<article class="overflow-hidden rounded-xl border border-line bg-surface">
  {#if entry.has_image && !imageFailed}
    <img
      src="/api/live/entries/{entry.id}/image"
      alt=""
      loading="lazy"
      class="aspect-[16/9] w-full bg-surface-2 object-cover"
      onerror={() => (imageFailed = true)}
    />
  {/if}
  <div class="p-4 sm:p-5">
    <p class="flex items-baseline gap-2 text-xs text-muted">
      {#if label}<span class="min-w-0 truncate font-semibold uppercase tracking-wider text-accent">{label}</span><span aria-hidden="true">·</span>{/if}
      <span class="shrink-0" title={new Date(entry.published_at).toLocaleString()}>{timeAgo(entry.published_at)}</span>
    </p>
    <h2 class="mt-1.5 text-balance font-serif text-[1.45rem] font-bold leading-tight">
      <a href={entry.links[0]?.url} target="_blank" rel="noopener noreferrer" class="hover:text-accent">{entry.title}</a>
    </h2>
    <div class="mt-3 flex flex-col gap-3 text-[15px] leading-relaxed">
      {#each paragraphs as p, i}
        <!-- The opening stands out if there's more after it. -->
        <p class={i === 0 && paragraphs.length > 1 ? 'text-[17px] font-medium leading-normal' : ''}>{p}</p>
      {/each}
    </div>

    <ul class="mt-4 flex flex-col gap-0.5 border-t border-line pt-3" aria-label="Sources">
      {#each links as l (l.url)}
        <li>
          <a href={l.url} target="_blank" rel="noopener noreferrer" class="group flex items-baseline gap-2 py-1 text-sm" title={l.title}>
            <Icon name="external" size={13} class="shrink-0 translate-y-0.5 text-accent" />
            {#if entry.links.length > 1}
              <span class="min-w-0 truncate group-hover:underline"><span class="text-accent">{l.source}</span> <span class="text-muted">{l.title}</span></span>
            {:else}
              <span class="min-w-0 truncate text-accent group-hover:underline">{l.source}</span>
              {#if siteName(l.url) !== l.source}<span class="shrink-0 text-xs text-muted">{siteName(l.url)}</span>{/if}
            {/if}
          </a>
        </li>
      {/each}
      {#if links.length < entry.links.length}
        <li><button class="py-1 text-sm text-muted hover:text-text" onclick={() => (allLinks = true)}>{entry.links.length - links.length} more sources</button></li>
      {/if}
    </ul>

    <div class="-mx-2 -mb-2 mt-2 flex flex-wrap gap-1">
      <button class="btn px-2 text-muted hover:bg-surface-2 hover:text-text" onclick={onAsk}><Icon name="sparkle" size={16} /> Ask about this</button>
      <button class="btn px-2 text-muted hover:bg-surface-2 hover:text-text" onclick={onExclude}><Icon name="x" size={16} /> Exclude a topic</button>
    </div>
  </div>
</article>
