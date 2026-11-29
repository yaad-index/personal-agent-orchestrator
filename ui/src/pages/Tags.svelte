<script lang="ts">
  import { onMount } from "svelte";
  import { bundles, type Bundle } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: Bundle[] | null = $state(null);
  let error = $state("");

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
    A tag is a bundle: the tools it carries and the rules on them. An agent carrying a tag has its tools; a task carrying one needs an agent that
    carries it. Tags are defined under <code>tags:</code> in the configuration, and a tag defined nowhere carries nothing.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list && list.length === 0}
    <p class="muted">No tags yet.</p>
  {:else if list}
    {#each list as b (b.name)}
      <article class="card">
        <div class="heading">
          <h2>{b.name}</h2>
          {#if !b.declared}<span class="badge">empty</span>{/if}
        </div>
        {#if b.tools.length}
          <p><span class="muted">Tools:</span> {b.tools.join(", ")}</p>
        {:else}
          <p class="muted">Carries no tools.</p>
        {/if}
        {#if b.rules.length}
          <ul class="rules">
            {#each b.rules as r, i (i)}
              <li><span class="badge" class:warn={r.effect === "deny"}>{r.effect}</span> {r.tool}{#if r.match}{" "}<span class="muted">where</span>{" "}<code>{r.match}</code>{/if}</li>
            {/each}
          </ul>
        {/if}
        <p>
          <span class="muted">Agents:</span>
          {#if b.agents.length}{b.agents.join(", ")}{:else}<span class="muted">none</span>{/if}
          {#if b.recipes.length}<br /><span class="muted">Recipes:</span> {b.recipes.join(", ")}{/if}
        </p>
        {#if b.tasks.length}
          <p>
            <span class="muted">Open tasks:</span>
            {#each b.tasks as t, i (t.id)}{#if i > 0}, {/if}<a href={"#/tasks/" + encodeURIComponent(t.id)}>{t.title}</a>{/each}
          </p>
        {/if}
      </article>
    {/each}
  {/if}
</section>

<style>
  .card {
    border: 1px solid var(--line, #ddd);
    border-radius: 8px;
    padding: 0.75rem 1rem;
    margin: 0 0 0.75rem;
    overflow-wrap: anywhere;
  }
  .card h2 {
    margin: 0;
    font-size: 1.05rem;
  }
  .rules {
    margin: 0.25rem 0;
    padding-left: 1.1rem;
  }
</style>
