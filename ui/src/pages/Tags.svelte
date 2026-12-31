<script lang="ts">
  import TagList from "../components/TagList.svelte";
  import { onMount } from "svelte";
  import { bundles, type Bundle } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list = $state<Bundle[] | null>(null);
  let error = $state("");
  // filter is kept here, so it outlives a reload of the list.
  let filter = $state("");

  onMount(async () => {
    try {
      list = await bundles();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the tags.";
    }
  });
</script>

<section>
  <h1>Tags</h1>
  <p class="muted">
    A tag is a bundle: the tools it carries, the danger groups that level them, the skills that go with them and the folders it mounts. An agent carrying a
    tag has its tools, skills and folders; a task carrying one needs an agent that carries it. Tags are defined under <code>tags:</code> in the configuration, and each secret lists the tags that grant it. The operator holds every tag.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list}<TagList {list} bind:filter />{/if}
</section>
