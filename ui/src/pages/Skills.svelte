<script lang="ts">
  import { onMount } from "svelte";
  import { skillsView, type Skills, type SkillSource, type AgentSkills } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let v: Skills | null = $state(null);
  let error = $state("");
  let busy = $state(false);
  let readAt = $state("");

  async function load() {
    busy = true;
    try {
      v = await skillsView();
      readAt = new Date().toLocaleTimeString();
      error = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the skills.";
    } finally {
      busy = false;
    }
  }

  onMount(load);

  // stale says the last delivery to a running agent differs from what it
  // resolves to now: pao brings it up to date within a minute.
  function stale(a: AgentSkills): boolean {
    if (!a.running || a.delivered === null || a.error) return false;
    const now = a.skills.map((s) => s.name).sort();
    return now.length !== a.delivered.length || now.some((n, i) => n !== a.delivered![i]);
  }
</script>

{#snippet source(s: SkillSource, title: string)}
  <article class="card">
    <div class="heading">
      <h3>{title}</h3>
    </div>
    {#if !s.dir}
      <p class="muted">No skills source. The node's is set with <code>skills:</code> in the configuration.</p>
    {:else}
      <p class="muted small"><code>{s.dir}</code></p>
      {#if s.error}
        <p class="error" role="alert">{s.error}</p>
      {:else if s.skills.length === 0}
        <p class="muted">Its index lists no skills.</p>
      {:else}
        <ul class="list">
          {#each s.skills as k (k.name)}
            <li>
              <code>{k.name}</code> <span class="muted">{k.description}</span>
              <br /><span class="muted small">{k.file} · carried by {#if k.tags.length}{#each k.tags as t, i (t)}{#if i > 0}, {/if}<a href="#/tags">{t}</a>{/each}{:else}no tag{/if}</span>
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </article>
{/snippet}

<section>
  <div class="heading">
    <h1>Skills</h1>
    <button onclick={load} disabled={busy}>{busy ? "Reading…" : "Read again"}</button>
  </div>
  <p class="muted">
    A skill is an instruction file a tag carries (ADR-0070). Each agent gets the skills its tags carry, each from its user's own source if it is
    there and else the node's, copied into <code>.pao/skills/</code> in its working directory and listed in its instructions file. pao delivers
    them as an agent starts and again every minute while it runs.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if v}
    <h2>Agents</h2>
    {#if v.agents.length === 0}
      <p class="muted">No agents on this node.</p>
    {/if}
    {#each v.agents as a (a.agent)}
      <article class="card">
        <div class="heading">
          <h3>{a.agent}</h3>
          <span class="badge">{a.running ? "running" : "stopped"}</span>
        </div>
        <p class="muted small">
          {#if a.user}user {a.user}{" · "}{/if}{#if a.instructions}listed in <code>{a.instructions}</code>{:else}its template names no instructions file{/if}
        </p>
        {#if a.error}
          <p class="error" role="alert">{a.error}</p>
        {:else if a.skills.length === 0 && a.missing.length === 0}
          <p class="muted">Its tags carry no skills.</p>
        {:else}
          <ul class="list">
            {#each a.skills as k (k.name)}
              <li>
                <code>{k.name}</code>
                <span class="badge" title={k.from === "user" ? "From its user's own source" : "From the node's source"}>{k.from === "user" ? `${a.user}'s` : "node's"}</span>
                <span class="muted">{k.description}</span>
              </li>
            {/each}
            {#each a.missing as n (n)}
              <li><code>{n}</code> <span class="badge warn">in no source it looks in</span></li>
            {/each}
          </ul>
        {/if}
        {#if a.running}
          <p class="small">
            <span class="muted">Last delivered:</span>
            {#if a.delivered === null}
              <span class="muted">nothing yet since pao started</span>
            {:else if a.delivered.length === 0}
              <span class="muted">no skills</span>
            {:else}
              {a.delivered.join(", ")}
            {/if}
            {#if stale(a)}<span class="badge" title="pao brings a running agent up to date within a minute">update pending</span>{/if}
          </p>
        {/if}
        {#each a.problems as p, i (i)}
          <p class="error small" role="alert">{p}</p>
        {/each}
      </article>
    {/each}

    <h2>Sources</h2>
    {@render source(v.node, "The node's")}
    {#each v.users as u (u.owner)}
      {@render source(u, `${u.owner}'s own`)}
    {/each}
    <p class="muted small">Read at {readAt}. A source is a directory edited outside pao; this page reads it when it loads.</p>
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
  .card h3 {
    margin: 0;
    font-size: 1.05rem;
  }
  .card p {
    margin: 0.35rem 0;
  }
  .list {
    margin: 0.35rem 0;
    padding-left: 1.1rem;
  }
  .list li + li {
    margin-top: 0.2rem;
  }
  .small {
    font-size: 0.9rem;
  }
</style>
