<script lang="ts">
  import { link, router } from '../router.svelte';

  let { clicks }: { clicks: string[] } = $props();
</script>

<a
  href="/settings"
  {@attach link}
  onclick={(e) => clicks.push(`${router.route.name}:${e.defaultPrevented}`)}>Settings</a
>
