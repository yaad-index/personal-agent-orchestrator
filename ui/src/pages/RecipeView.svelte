<script lang="ts">
  import { onMount } from "svelte";
  import { recipe, channels, channelDefaults, people, spawn, type RecipeDetail } from "../lib/api";
  import SeedPicker from "../components/SeedPicker.svelte";
  import { modes, modeAbout, loosens, looseWarning } from "../lib/modes";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let r: RecipeDetail | null = $state(null);
  let error = $state("");
  // the channel a spawned agent's output is bound to; asked only when the node
  // has more than one, as pao then needs it named
  let channelNames: string[] = $state([]);
  let channel = $state("local");
  let agentName = $state("");
  // the people a started agent may belong to; asked only when there are
  // several, and left alone it is the node's owner's
  let owners: string[] = $state([]);
  let owner = $state("");
  // the agent that answers on each channel now, so the form can say whether
  // the started agent takes a channel over (ADR-0079)
  let holders: Record<string, string> = $state({});
  let takeOver = $state(false);
  // the harvest the started agent's working directory is made from; empty is
  // a fresh one (ADR-0089)
  let seed = $state("");
  // remade after each spawn, so the harvests are read again
  let seedKey = $state(0);
  // the spawned agent's own permission mode; empty sets none (ADR-0094)
  let mode = $state("");
  const target = $derived(channelNames.length > 1 ? channel : (channelNames[0] ?? ""));
  const holder = $derived(target && target !== "local" ? (holders[target] ?? "") : "");
  function loadHolders() {
    channelDefaults()
      .then((d) => (holders = Object.fromEntries(d.defaults.map((x) => [x.channel, x.agent]))))
      .catch(() => {});
  }
  let busy = $state(false);
  let spawnError = $state("");
  let spawned = $state("");

  async function load() {
    try {
      r = await recipe(name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the recipe.";
    }
  }

  onMount(async () => {
    await load();
    loadHolders();
    try {
      channelNames = (await channels()).map((c) => c.name);
      if (!channelNames.includes(channel) && channelNames.length) channel = channelNames[0];
    } catch (err) {
      onLost(err);
    }
    people()
      .then((ps) => (owners = ps.map((p) => p.name)))
      .catch(() => {});
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (loosens(mode) && !confirm(looseWarning(agentName.trim() || `the ${name} agent`, mode))) return;
    busy = true;
    spawnError = "";
    spawned = "";
    try {
      const s = await spawn(name, agentName.trim(), channelNames.length > 1 ? channel : "", owners.length > 1 ? owner : "", !!holder && takeOver, seed, mode);
      spawned = s.name;
      agentName = "";
      mode = "";
      takeOver = false;
      seedKey++;
      loadHolders();
      await load();
    } catch (err) {
      onLost(err);
      spawnError = err instanceof Error ? err.message : "Could not spawn.";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <p><a href="#/recipes">← Recipes</a></p>
  <div class="heading">
    <h1>{name}</h1>
    {#if r}<span class="badge">{r.backend}</span>{/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if r}
    {#if r.description}<p>{r.description}</p>{/if}
    <p class="muted small">Its file is read-only here: change it as <code>{r.file}</code> in the recipes directory. A change applies to the next spawn.</p>

    <h2>Runs on</h2>
    <p>
      <span class="muted">Backend:</span> {r.backend}
      <br /><span class="muted">Account:</span> {#if r.account}{r.account}{:else}<span class="muted">none named</span>{/if}
      <br /><span class="muted">Transcript:</span> {r.format}, {#if r.transcript}<code>{r.transcript}</code>{:else}<span class="muted">located by the backend from the working directory</span>{/if}
    </p>
    <label for="recipe-command">Startup command</label>
    <textarea id="recipe-command" class="code" spellcheck="false" rows="3" readonly value={r.command}></textarea>
    <p class="muted small">At spawn <code>{"{name}"}</code>, <code>{"{workdir}"}</code> and <code>{"{tools}"}</code> become the agent's name, its working directory and its tool set.</p>

    <h2>What a spawn carries</h2>
    <p>
      <span class="muted">Tool set:</span>
      {#if r.tools.length}{#each r.tools as t, i (t)}{#if i > 0}{", "}{/if}<code>{t}</code>{/each}{:else}<span class="muted">none</span>{/if}
    </p>
    {#if r.tags.length === 0}
      <p class="muted">Its agents carry no tags of the recipe's.</p>
    {:else}
      <table class="trim">
        <thead>
          <tr><th>Tag</th><th>Tools</th><th>Skills</th></tr>
        </thead>
        <tbody>
          {#each r.tags as t (t.name)}
            <tr>
              <td><a href="#/tags">{t.name}</a></td>
              {#if !t.bundle}
                <td colspan="2" class="muted">no bundle configured: no tools or skills</td>
              {:else}
                <td>{#if t.tools.length}{#each t.tools as x, i (x)}{#if i > 0}{", "}{/if}<code>{x}</code>{/each}{:else}<span class="muted">none</span>{/if}</td>
                <td>{#if t.skills.length}{t.skills.join(", ")}{:else}<span class="muted">none</span>{/if}</td>
              {/if}
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <p class="muted small">A spawn may add tags its requester holds. Whatever it carries, the gate decides each action.</p>

    <h2>Working directory</h2>
    {#if r.workdir.git}
      <p>A clone of <code>{r.workdir.git.url}</code>{#if r.workdir.git.ref}{" "}at <code>{r.workdir.git.ref}</code>{/if}.</p>
    {:else}
      <p>
        Files pushed into a fresh directory:
        {#each r.workdir.files as f, i (f)}{#if i > 0}{", "}{/if}<code>{f}</code>{/each}
      </p>
    {/if}

    <h2>Agents spawned from it</h2>
    {#if r.agents.length}
      <p>{#each r.agents as a, i (a)}{#if i > 0}{", "}{/if}<a href={"#/watch/" + encodeURIComponent(a)}>{a}</a>{/each}</p>
    {:else}
      <p class="muted">None on this node now.</p>
    {/if}

    <h2>Spawn</h2>
    <p class="muted small">Start a temporary agent from this recipe, with its tags. Kill it from the Agents page, which harvests it first.</p>
    {#if spawnError}<p class="error" role="alert">{spawnError}</p>{/if}
    {#if spawned}<p class="ok" role="status">{spawned} spawned. <a href={"#/watch/" + encodeURIComponent(spawned)}>Watch it</a>.</p>{/if}
    <form class="stack" onsubmit={submit}>
      {#if channelNames.length > 1}
        <label for="rs-channel">Its channel</label>
        <select id="rs-channel" bind:value={channel}>
          {#each channelNames as c (c)}<option value={c}>{c === "local" ? "the local channel" : c}</option>{/each}
        </select>
      {/if}
      {#if target && target !== "local"}
        {#if holder}
          <label class="row">
            <input type="checkbox" bind:checked={takeOver} />
            <span>{holder} answers in {target} now. Take over until this one ends, then {holder} gets it back.</span>
          </label>
        {:else}
          <p class="muted small">It answers in {target}, as its agent.</p>
        {/if}
      {/if}
      {#if owners.length > 1}
        <label for="rs-owner">Belongs to</label>
        <select id="rs-owner" bind:value={owner}>
          <option value="">the node's owner</option>
          {#each owners as o (o)}<option value={o}>{o}</option>{/each}
        </select>
      {/if}
      {#key seedKey}<SeedPicker recipe={name} bind:seed id="rs-seed" plain />{/key}
      <label for="rs-mode">Mode</label>
      <select id="rs-mode" bind:value={mode}>
        <option value="">as its tags say (ask if none)</option>
        {#each modes as m (m)}<option value={m}>{m}: {modeAbout[m]}</option>{/each}
      </select>
      <label for="rs-name">Name (optional)</label>
      <input id="rs-name" bind:value={agentName} placeholder="made from the recipe's name" />
      <button type="submit" disabled={busy}>{busy ? "Spawning…" : "Spawn"}</button>
    </form>
  {/if}
</section>

<style>
  section {
    overflow-wrap: break-word;
  }
  .small {
    font-size: 0.9rem;
  }
  .row {
    display: flex;
    gap: 0.5rem;
    align-items: center;
  }
</style>
