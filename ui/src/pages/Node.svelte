<script lang="ts">
  import { onMount } from "svelte";
  import { node, budget, backends, restartNode, type Agent, type NodeInfo, type Budget, type Backend, type BackendAgent } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let info: NodeInfo | null = $state(null);
  let accounts: Budget[] = $state([]);
  let inUse: Backend[] = $state([]);
  let error = $state("");
  let loading = $state(false);

  async function load() {
    loading = true;
    error = "";
    try {
      [info, accounts, inUse] = await Promise.all([node(), budget(), backends()]);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the node.";
    } finally {
      loading = false;
    }
  }

  onMount(load);

  let restarting = $state(false);

  // Restarting stops pao and starts it again in the same process; its agents
  // keep running. Sign-ins are held in memory, so everyone signs in again.
  async function restart() {
    if (!confirm("Restart pao? Its agents keep running. You will sign in again.")) return;
    error = "";
    try {
      await restartNode();
      restarting = true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not restart pao.";
    }
  }

  // kind is how an agent came to be (ADR-0121 point 1): temporary only for one
  // a task launched; one the operator launched is not.
  function kind(a: Agent): string {
    if (a.one_off) return "temporary";
    return a.temporary ? "launched" : "configured";
  }

  // from says where an agent on a backend comes from: its template, its
  // recipe, or the node hosting it.
  function from(a: BackendAgent): string {
    if (a.node) return `on ${a.node}`;
    if (a.temporary) return a.recipe ? `recipe ${a.recipe}` : "temporary";
    return a.template ? `template ${a.template}` : "";
  }

  // left reads a window's share left; a window the node did not send, or a
  // value that is not a number, shows as a dash.
  function left(w?: { left: number }) {
    return w && Number.isFinite(w.left) ? `${Math.round(w.left)}% left` : "—";
  }
</script>

<section>
  <div class="heading">
    <h1>{info ? info.node : "Node"}</h1>
    <button class="link" onclick={load} disabled={loading}>{loading ? "Refreshing…" : "Refresh"}</button>
  </div>
  {#if info}<p class="muted">Build {info.build}</p>{/if}
  {#if restarting}
    <p class="ok" role="status">pao is restarting. <a href="/ui/">Sign in again</a> in a moment.</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}

  <h2>Agents</h2>
  {#if info && info.agents.length === 0}
    <p class="muted">No agents are configured on this node.</p>
  {:else if info}
    <table class="trim">
      <thead>
        <tr><th>Name</th><th>State</th><th>Tags</th><th>Backend</th><th>Kind</th></tr>
      </thead>
      <tbody>
        {#each info.agents as a (a.name)}
          <tr>
            <td>{a.name}</td>
            <td><span class="state" class:running={a.state === "running"}>{a.state}</span></td>
            <td>{a.tags.join(", ") || "—"}</td>
            <td>{a.backend}</td>
            <td>{kind(a)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}

  <h2>Backends</h2>
  {#if info && inUse.length === 0}
    <p class="muted">No backend is in use.</p>
  {/if}
  {#each inUse as b (b.name)}
    <article class="card">
      <h3>{b.name}</h3>
      <p>
        <span class="muted">Templates:</span>
        {#if b.templates.length}
          {#each b.templates as t, i (t.name)}{#if i > 0}{", "}{/if}<a href={"#/templates/" + encodeURIComponent(t.name)}>{t.name}</a>{#if t.account}{" "}<span class="muted">(account {t.account})</span>{/if}{/each}
        {:else}<span class="muted">none</span>{/if}
        {#if b.recipes.length}<br /><span class="muted">Recipes:</span> {#each b.recipes as r, i (r)}{#if i > 0}{", "}{/if}<a href={"#/recipes/" + encodeURIComponent(r)}>{r}</a>{/each}{/if}
      </p>
      {#if b.agents.length}
        <table class="trim">
          <thead>
            <tr><th>Agent</th><th>State</th><th>From</th><th>Account</th></tr>
          </thead>
          <tbody>
            {#each b.agents as a (a.name)}
              <tr>
                <td>{a.name}</td>
                <td><span class="state" class:running={a.state === "running"}>{a.state}</span></td>
                <td>{from(a) || "—"}</td>
                <td>{a.account || "—"}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {:else}
        <p class="muted">No agents on it.</p>
      {/if}
    </article>
  {/each}

  <h2>Node</h2>
  <p class="muted">A restart applies configuration pao reads at start, such as a new channel. Agents keep running.</p>
  <button class="secondary" onclick={restart} disabled={restarting}>Restart pao</button>

  <h2>Accounts</h2>
  {#if accounts.length === 0}
    <p class="muted">No accounts.</p>
  {:else}
    <table class="trim">
      <thead>
        <tr><th>Account</th><th>State</th><th>5 hours</th><th>Week</th></tr>
      </thead>
      <tbody>
        {#each accounts as b (b.account)}
          <tr>
            <td>{b.account}</td>
            <td>{b.state}{#if b.fault}: {b.fault}{/if}{#if b.unknown}: {b.unknown}{/if}{#if b.override}<br /><span class="muted">budget override until {new Date(b.override.until).toLocaleString()}</span>{/if}</td>
            <td>{left(b.five_hour)}</td>
            <td>{left(b.week)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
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
    margin: 0 0 0.35rem;
    font-size: 1.05rem;
  }
  .card p {
    margin: 0 0 0.5rem;
  }
</style>
