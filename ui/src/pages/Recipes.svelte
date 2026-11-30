<script lang="ts">
  import { onMount } from "svelte";
  import { recipes, type Recipe } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: Recipe[] | null = $state(null);
  let error = $state("");

  onMount(async () => {
    try {
      list = await recipes();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the recipes.";
    }
  });
</script>

<section>
  <h1>Recipes</h1>
  <p class="muted">
    A recipe is what a temporary agent is spawned from (ADR-0006): the template it runs on, the tags it carries, its tool set and where its
    working directory comes from. Recipes are files in the recipes directory, or sets pulled into it from git; the node reads them afresh
    on every spawn. Spawn one from <a href="#/agents">Agents</a>.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list && list.length === 0}
    <p class="muted">No recipes on this node.</p>
  {:else if list}
    <table class="trim">
      <thead>
        <tr><th>Recipe</th><th>Backend</th><th>Tags</th><th>Description</th></tr>
      </thead>
      <tbody>
        {#each list as r (r.name)}
          <tr>
            <td><a href={"#/recipes/" + encodeURIComponent(r.name)}>{r.name}</a></td>
            <td>{r.backend}</td>
            <td>{#if r.tags.length}{r.tags.join(", ")}{:else}<span class="muted">none</span>{/if}</td>
            <td class="muted">{r.description}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .error {
    overflow-wrap: anywhere;
  }
</style>
