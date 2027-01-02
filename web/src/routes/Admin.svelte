<script lang="ts">
  import PageLayout from './PageLayout.svelte';
  import Users from './admin/Users.svelte';
  import Models from './admin/Models.svelte';
  import WebSearch from './admin/WebSearch.svelte';
  import LiveWire from './admin/LiveWire.svelte';
  import Speech from './admin/Speech.svelte';
  import Usage from './admin/Usage.svelte';
  import System from './admin/System.svelte';
  import { link } from '../lib/router.svelte';

  let { tab }: { tab: string } = $props();
  const tabs = [
    ['users', 'Users'],
    ['models', 'Models'],
    ['search', 'Web search'],
    ['live', 'Live Wire'],
    ['speech', 'Speech'],
    ['usage', 'Usage'],
    ['system', 'System'],
  ];
</script>

<PageLayout title="Admin">
  <nav class="-mx-4 mb-4 flex gap-1 overflow-x-auto border-b border-line px-4 scroll-thin">
    {#each tabs as [k, label]}
      <a
        href={'/admin/' + k}
        {@attach link}
        class="shrink-0 border-b-2 px-3 py-2 text-sm {tab === k ? 'border-accent font-medium text-text' : 'border-transparent text-muted hover:text-text'}"
        >{label}</a
      >
    {/each}
  </nav>
  {#if tab === 'users'}<Users />
  {:else if tab === 'models'}<Models />
  {:else if tab === 'search'}<WebSearch />
  {:else if tab === 'live'}<LiveWire />
  {:else if tab === 'speech'}<Speech />
  {:else if tab === 'usage'}<Usage />
  {:else if tab === 'system'}<System />
  {/if}
</PageLayout>
