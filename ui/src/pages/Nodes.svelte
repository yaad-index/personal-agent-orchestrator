<script lang="ts">
  import { onMount } from "svelte";
  import { mesh, APIError, type Mesh } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let m: Mesh | null = $state(null);
  // alone: the node answered that it is in no mesh.
  let alone = $state(false);
  let error = $state("");
  let busy = $state(false);
  let readAt = $state("");

  async function load() {
    busy = true;
    try {
      m = await mesh();
      alone = false;
      error = "";
    } catch (err) {
      onLost(err);
      if (err instanceof APIError && err.status === 404) {
        alone = true;
        m = null;
        error = "";
      } else {
        error = err instanceof Error ? err.message : "Could not load the mesh.";
      }
    } finally {
      readAt = new Date().toLocaleTimeString();
      busy = false;
    }
  }

  // heard says when a peer's last heartbeat came; the zero time is never.
  function heard(at: string): string {
    const t = Date.parse(at);
    if (!t || t <= 0) return "never heard from";
    const s = Math.max(0, Math.round((Date.now() - t) / 1000));
    if (s < 60) return `heard ${s}s ago`;
    if (s < 3600) return `heard ${Math.round(s / 60)} min ago`;
    return `heard at ${new Date(t).toLocaleString()}`;
  }

  onMount(load);
</script>

<section>
  <div class="heading">
    <h1>Nodes</h1>
    <button onclick={load} disabled={busy}>{busy ? "Reading…" : "Read again"}</button>
  </div>
  <p class="muted">
    Nodes running pao together form a mesh (ADR-0013, ADR-0017). Each one in the mesh document has an id, the address the others dial, and the
    fingerprint of its key: whoever holds that key is that node. One node is master. It keeps the directory of every node's agents and routes
    to them. A peer is up while its heartbeats arrive.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if alone}
    <p>This node is not part of a mesh: it runs on its own. A node joins one with <code>mesh_file</code>, <code>mesh_listen</code> and <code>mesh_key</code> in its configuration.</p>
  {:else if m}
    <h2>This node</h2>
    <article class="card">
      <div class="heading">
        <h3>{m.node}</h3>
        <span class="badge">{m.role}</span>
      </div>
      <p>
        <span class="muted">Address:</span> <code>{m.addr}</code>
        <br /><span class="muted">Key:</span> <code>{m.fingerprint}</code>
        <br /><span class="muted">Master:</span> {m.master || "none yet"} <span class="muted">(epoch {m.epoch})</span>
      </p>
    </article>

    <h2>Peers</h2>
    {#if m.peers.length === 0}
      <p class="muted">The mesh document lists no other node.</p>
    {/if}
    {#each m.peers as p (p.id)}
      <article class="card">
        <div class="heading">
          <h3>{p.id}</h3>
          <span class="badge" class:warn={!p.up}>{p.up ? "up" : "down"}</span>
        </div>
        <p>
          <span class="muted">{heard(p.last_beat)}</span>
          {#if p.role !== "unknown"}{" · "}{p.role}{/if}
          {#if p.master && p.master !== m.master}
            <br /><span class="error">It follows {p.master} as master (epoch {p.epoch}), not {m.master || "none"}.</span>
          {/if}
          <br /><span class="muted">Address:</span> <code>{p.addr}</code>
          <br /><span class="muted">Key:</span> <code>{p.fingerprint}</code>
          {#if m.role === "master"}
            <br /><span class="muted">Agents in the directory:</span> {p.agents}
          {/if}
        </p>
      </article>
    {/each}
    {#if m.role !== "master" && m.peers.length}
      <p class="muted small">Only the master keeps the directory of agents, so this node does not count each peer's.</p>
    {/if}

    {#if m.conflicts.length}
      <h2>Names held twice</h2>
      <p class="muted">An agent whose name another agent already holds is left out of the directory: that name reaches the agent holding it.</p>
      <ul>
        {#each m.conflicts as c (c.node + "/" + c.name)}
          <li><code>{c.name}</code> on {c.node}, held by {c.held_by || "the master itself"}</li>
        {/each}
      </ul>
    {/if}
    <p class="muted small">Read at {readAt}.</p>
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
  .small {
    font-size: 0.9rem;
  }
</style>
