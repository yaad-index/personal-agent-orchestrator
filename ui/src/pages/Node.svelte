<script lang="ts">
  import ProfileLabel from "../components/ProfileLabel.svelte";
  import { onMount } from "svelte";
  import { APIError, node, budget, backends, restartNode, configSyncState, syncConfig, type ConfigSync, type ConfigSyncState, type Agent, type NodeInfo, type Budget, type Backend, type BackendAgent } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let info: NodeInfo | null = $state(null);
  let accounts: Budget[] = $state([]);
  let inUse: Backend[] = $state([]);
  let syncState: ConfigSyncState | null = $state(null);
  let error = $state("");
  let loading = $state(false);

  async function load() {
    loading = true;
    error = "";
    try {
      [info, accounts, inUse, syncState] = await Promise.all([node(), budget(), backends(), configSyncState()]);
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

  let syncing = $state(false);
  let synced: ConfigSync | null = $state(null);
  let syncRefused = $state("");
  let syncUnknown = $state("");

  // sync does what `pao config sync` does: fetch the branch, validate its tip,
  // fast-forward the folder and reload the node. A refusal (409) says why the
  // sync stopped; it may have pushed the folder's own commits before that. Any
  // other failure, such as a lost answer, leaves the outcome unknown: the node
  // carries on with a sync whose caller went away.
  async function sync() {
    syncing = true;
    synced = null;
    syncRefused = "";
    syncUnknown = "";
    try {
      synced = await syncConfig();
    } catch (err) {
      onLost(err);
      const reason = err instanceof Error ? err.message : String(err);
      if (err instanceof APIError && err.status === 409) syncRefused = reason;
      else syncUnknown = reason || "no answer";
    } finally {
      syncing = false;
    }
    // where the folder stands now; the outcome above stands either way
    syncState = await configSyncState().catch(() => syncState);
  }

  const short = (c: string) => c.slice(0, 12);

  // kind is how an agent came to be (ADR-0121 point 1): temporary only for one
  // a task launched; one the operator launched is not.
  function kind(a: Agent): string {
    if (a.one_off) return "temporary";
    return a.temporary ? "launched" : "configured";
  }

  // from says where an agent on a backend comes from: its template, its
  // launchProfile, or the node hosting it.
  function from(a: BackendAgent): string {
    if (a.temporary) return a.profile ? `launchProfile ${a.profile}` : "temporary";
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
            <td>{a.name} <ProfileLabel profile={a.profile} /></td>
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
        {#if b.launchProfiles.length}<br /><span class="muted">Launch profiles:</span> {#each b.launchProfiles as r, i (r)}{#if i > 0}{", "}{/if}<a href={"#/launch-profiles/" + encodeURIComponent(r)}>{r}</a>{/each}{/if}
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

  {#if syncState?.git}
    <h2>Configuration</h2>
    <p class="muted">
      The configuration folder is a git working tree{#if syncState.branch}, on branch {syncState.branch}{:else}, pinned to a commit by a rollback{/if}{#if syncState.commit}, at {short(syncState.commit)}{/if}.
      A sync fetches the branch, checks its newest commit, moves the folder to it and reloads pao, as <code>pao config sync</code> does.
    </p>
    <button class="secondary" onclick={sync} disabled={syncing || restarting}>{syncing ? "Syncing…" : "Sync configuration"}</button>
    {#if syncRefused}
      <p class="error" role="alert">The sync was refused: <span class="reason">{syncRefused}</span></p>
    {/if}
    {#if syncUnknown}
      <p class="error" role="alert">
        pao's answer to the sync was lost, so its outcome is unknown: the sync may still have pushed, moved the folder or reloaded pao.
        Check the configuration folder and its remote before syncing again. <span class="reason">{syncUnknown}</span>
      </p>
    {/if}
    {#if synced}
      <div role="status">
        {#if synced.pushed}<p>The folder's own commits were pushed to the remote first.</p>{/if}
        {#if !synced.changed}
          <p class="ok">Already up to date at {short(synced.current)}.</p>
        {:else}
          <p class="ok">Synced {synced.branch}: {short(synced.previous)} → {short(synced.current)}.</p>
          {#if synced.restart_only.length}
            <p class="error">
              It changes {synced.restart_only.join(", ")}, which only a restart takes, so pao did not reload and keeps its last configuration until it restarts.
            </p>
            <button class="secondary" onclick={restart} disabled={restarting}>Restart pao</button>
          {:else if synced.reload_error}
            <p class="error">{synced.reload_error}</p>
          {:else if synced.applied.length}
            <p>pao reloaded: {synced.applied.join(", ")} changed.</p>
          {:else}
            <p>pao reloaded; no setting changed.</p>
          {/if}
        {/if}
        {#if synced.notes.length}
          <ul class="notes">{#each synced.notes as n, i (i)}<li>{n}</li>{/each}</ul>
        {/if}
      </div>
    {/if}
  {/if}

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
            <td>{b.state}{#if b.fault}: {b.fault}{/if}{#if b.unknown}: {b.unknown}{/if}</td>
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
  .reason {
    white-space: pre-wrap;
  }
  .card p {
    margin: 0 0 0.5rem;
  }
</style>
