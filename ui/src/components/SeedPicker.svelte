<script lang="ts">
  // SeedPicker chooses what a launch from a recipe starts from (ADR-0089): the
  // harvests of agents spawned from it, newest first, the latest complete one
  // chosen, or a fresh directory from the recipe. It shows nothing for a
  // recipe with no harvests, whose launch starts fresh.
  import { lineage, type Harvest } from "../lib/api";

  let {
    recipe,
    seed = $bindable(""),
    id,
    plain = false,
  }: { recipe: string; seed?: string; id: string; plain?: boolean } = $props();

  let list: Harvest[] = $state([]);

  $effect(() => {
    const r = recipe;
    list = [];
    seed = "";
    if (!r) return;
    let live = true;
    lineage(r)
      .then((hs) => {
        if (!live) return;
        list = hs;
        seed = hs.find((h) => h.complete)?.id ?? "";
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  });

  function label(h: Harvest): string {
    const when = new Date(h.time).toLocaleString();
    const files = `${h.files.length} file${h.files.length === 1 ? "" : "s"}`;
    return `what ${h.agent} left, ${when}, ${files}${h.complete ? "" : " (only in part, so not offered)"}`;
  }
</script>

{#if list.length}
  {#if plain}
    <label for={id}>Starts from</label>
    <select {id} bind:value={seed}>
      {#each list as h (h.id)}<option value={h.id} disabled={!h.complete}>{label(h)}</option>{/each}
      <option value="">a fresh directory from the recipe</option>
    </select>
    <p class="muted small">A harvest becomes its working directory as that agent left it, and it is told so.</p>
  {:else}
    <label class="d-fieldset min-w-0 p-0 sm:col-span-2">
      <span class="d-fieldset-legend">Starts from</span>
      <select {id} class="d-select w-full min-w-0" bind:value={seed}>
        {#each list as h (h.id)}<option value={h.id} disabled={!h.complete}>{label(h)}</option>{/each}
        <option value="">a fresh directory from the recipe</option>
      </select>
      <span class="text-xs whitespace-normal opacity-70">A harvest becomes its working directory as that agent left it, and it is told so.</span>
    </label>
  {/if}
{/if}
