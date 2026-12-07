<script lang="ts">
  import { onMount } from "svelte";
  import TagPicker from "../components/TagPicker.svelte";
  import FenceLine from "../components/FenceLine.svelte";
  import { node, recipes, channels, bundles, fences, agentAction, spawn, kill, changeAgentTags, type Agent, type Recipe, type Bundle, type Fence } from "../lib/api";
  import { tagDiff } from "../lib/tags";
  import { capabilities, unplaced, toolOf, groups } from "../lib/capabilities";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let agents: Agent[] = $state([]);
  let tagDefs: Bundle[] = $state.raw([]);
  let rules: Fence[] = $state.raw([]);
  let recipeList: Recipe[] = $state([]);
  let recipe = $state("");
  // the channel a started agent's output goes to; asked only when the node
  // has more than one, as pao then needs it named
  let channelNames: string[] = $state([]);
  let channel = $state("local");
  let name = $state("");
  let busy = $state("");
  let error = $state("");
  let notice = $state("");
  let loaded = $state(false);
  // the agent whose tags are being changed, and its tags as they will be
  let tagging = $state("");
  let draftTags: string[] = $state([]);

  const caps = $derived(new Map(agents.map((a) => [a.name, capabilities(a.tags, tagDefs, rules)])));
  const others = $derived(unplaced(rules, [...caps.values()].flatMap((c) => c.statements)));

  async function load() {
    try {
      const [info, b, f, r, cs] = await Promise.all([node(), bundles(), fences(), recipes(), channels()]);
      agents = info.agents;
      tagDefs = b;
      rules = f;
      recipeList = r;
      channelNames = cs.map((c) => c.name);
      if (!channelNames.includes(channel) && channelNames.length) channel = channelNames[0];
      if (!recipe && r.length) recipe = r[0].name;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the agents.";
    } finally {
      loaded = true;
    }
  }

  onMount(load);

  // run does one action, shows how it went, and reloads.
  async function run(key: string, what: () => Promise<string>) {
    busy = key;
    error = "";
    notice = "";
    try {
      notice = await what();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "That did not work.";
    } finally {
      busy = "";
      await load();
    }
  }

  const act = (a: Agent, action: "start" | "stop" | "restart") =>
    run(a.name + action, async () => {
      await agentAction(a.name, action);
      return `${a.name} ${action === "stop" ? "stopped" : action === "start" ? "started" : "restarted"}.`;
    });

  function end(a: Agent) {
    if (!confirm(`End ${a.name}? What it made is kept as a harvest first, then its working directory is removed.`)) return;
    run(a.name + "kill", async () => {
      const res = await kill(a.name);
      return `${a.name} ended. Its results are kept as harvest ${res.harvest.id}${res.harvest.complete ? "" : " (incomplete: its working directory was kept)"}.`;
    });
  }

  function editTags(a: Agent) {
    if (tagging === a.name) {
      tagging = "";
      return;
    }
    tagging = a.name;
    draftTags = [...a.tags];
  }

  function saveTags(a: Agent) {
    const { add, remove } = tagDiff(a.tags, draftTags);
    if (!add.length && !remove.length) {
      notice = "Nothing changed.";
      return;
    }
    if (remove.length && !confirm(`Take ${remove.join(", ")} from ${a.name}? A task it is running that needs it is paused.`)) return;
    run(a.name + "tags", async () => {
      const out = await changeAgentTags(a.name, add, remove);
      draftTags = [...out.tags];
      tagging = "";
      return `${a.name} now carries ${out.tags.length ? out.tags.join(", ") : "no tags"}, from its next action.`;
    });
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    run("spawn", async () => {
      const s = await spawn(recipe, name.trim(), channelNames.length > 1 ? channel : "");
      name = "";
      return `${s.name} started from ${recipe}.`;
    });
  }

  const running = (a: Agent) => a.state === "running";
</script>

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Agents</h1>
      <p class="mt-1 max-w-2xl opacity-70">Who your agents are, and what each one can do.</p>
    </div>
    <button class="d-btn d-btn-ghost d-btn-sm" onclick={load}>Refresh</button>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  {#if !loaded}
    <div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
  {:else if agents.length === 0}
    <div class="d-card d-card-border bg-base-100"><div class="d-card-body opacity-70">No agents yet.</div></div>
  {:else}
    <ul class="grid gap-4 lg:grid-cols-2">
      {#each agents as a (a.name)}
        {@const c = caps.get(a.name)}
        <li class="d-card d-card-border bg-base-100 shadow-xs">
          <div class="d-card-body gap-4 p-5">
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="min-w-0">
                <h2 class="d-card-title wrap-any text-lg">{a.name}</h2>
                <div class="mt-1 flex flex-wrap items-center gap-2 text-sm">
                  <span class="d-badge d-badge-sm" class:d-badge-success={running(a)} class:d-badge-ghost={!running(a)}>
                    {running(a) ? "Running" : a.state === "stopped" ? "Stopped" : a.state}
                  </span>
                  <span class="opacity-60">{a.temporary ? "Temporary" : "Set up on this node"}</span>
                </div>
              </div>
              <div class="flex flex-wrap gap-1">
                <a class="d-btn d-btn-sm d-btn-ghost" href={"#/watch/" + encodeURIComponent(a.name)}>Watch live</a>
                {#if a.temporary}
                  <button class="d-btn d-btn-sm d-btn-ghost text-error" disabled={!!busy} onclick={() => end(a)}>End</button>
                {:else if running(a)}
                  <button class="d-btn d-btn-sm d-btn-ghost" disabled={!!busy} onclick={() => act(a, "restart")}>Restart</button>
                  <button class="d-btn d-btn-sm d-btn-ghost" disabled={!!busy} onclick={() => act(a, "stop")}>Stop</button>
                {:else}
                  <button class="d-btn d-btn-sm d-btn-primary" disabled={!!busy} onclick={() => act(a, "start")}>Start</button>
                {/if}
              </div>
            </div>

            <div>
              <h3 class="mb-2 text-sm font-semibold uppercase tracking-wide opacity-60">What it can do</h3>
              {#if !c || c.statements.length === 0}
                <p class="text-sm opacity-70">Nothing beyond its own built-in tools yet.</p>
              {:else}
                <ul class="flex flex-col gap-2">
                  {#each groups(c.statements) as g (g.via)}
                    <li>
                      <details class="d-collapse d-collapse-arrow rounded-box border border-base-300 bg-base-100">
                        <summary class="d-collapse-title flex min-h-0 flex-wrap items-center gap-x-2 gap-y-1 py-3 pe-10 text-sm">
                          <span class="font-semibold">{g.via}</span>
                          {#if g.summary.length}<span class="opacity-60">· {g.summary.join(" · ")}</span>{/if}
                          {#if g.asks}<span class="d-badge d-badge-sm d-badge-warning">{g.asks} {g.asks === 1 ? "ask" : "asks"}</span>{/if}
                          {#if g.denies}<span class="d-badge d-badge-sm d-badge-error">{g.denies} {g.denies === 1 ? "deny" : "denies"}</span>{/if}
                        </summary>
                        <div class="d-collapse-content">
                          <ul class="flex flex-col gap-2">
                            {#each g.statements as s, i (i)}
                            <li class="rounded-box border border-base-300 p-3">
                              <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                                <span class="wrap-any font-medium">{s.text}</span>
                              </div>
                              {#if s.note}<p class="mt-1 text-sm opacity-70">{s.note}</p>{/if}
                              {#if s.allow?.length}
                                <details class="mt-2 text-sm">
                                  <summary class="cursor-pointer opacity-80">Commands its rules allow ({s.allow.length})</summary>
                                  <ul class="mt-1 ml-4 list-disc">{#each s.allow as t (t)}<li class="wrap-any"><code>{t}</code></li>{/each}</ul>
                                </details>
                              {:else if s.kind === "exec" && s.allow}
                                <p class="mt-1 text-sm opacity-70">No command is allowed by rule; each one asks you first.</p>
                              {/if}
                              {#each s.deny ?? [] as t (t)}
                                <div class="mt-2 flex items-start gap-2 rounded-field border-l-4 border-error bg-error/10 px-2 py-1.5 text-sm">
                                  <span class="font-bold text-error" aria-hidden="true">✕</span>
                                  <div class="min-w-0">Never runs <code class="wrap-any">{t}</code> <span class="text-xs opacity-80">(rule on the {s.via} tag)</span></div>
                                </div>
                          {/each}
                          {#each s.fences as f, j (j)}<FenceLine fence={f} />{/each}
                        </li>
                            {/each}
                          </ul>
                        </div>
                      </details>
                    </li>
                  {/each}
                </ul>
              {/if}
              {#if c?.bare.length}
                <p class="mt-2 text-sm opacity-60">Also tagged {c.bare.join(", ")}, which {c.bare.length === 1 ? "gives nothing on its own" : "give nothing on their own"}.</p>
              {/if}
            </div>

            <div class="flex flex-wrap items-center gap-2">
              <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} aria-expanded={tagging === a.name} onclick={() => editTags(a)}>
                {tagging === a.name ? "Close" : "Change what it can do"}
              </button>
            </div>
            {#if tagging === a.name}
              <div class="rounded-box flex flex-col gap-3 bg-base-200 p-4">
                <p class="text-sm opacity-70">
                  What an agent can do comes from its tags. A change applies from its next action, without a restart.{a.temporary ? "" : " It is saved to the agent's file, so it stays after a restart."} A task it is running that needs a tag taken away is paused.
                </p>
                <TagPicker bind:value={draftTags} mode="known" legend="Tags it carries" {onLost} />
                <div class="flex gap-2">
                  <button class="d-btn d-btn-sm d-btn-primary" disabled={!!busy} onclick={() => saveTags(a)}>{busy === a.name + "tags" ? "Saving…" : "Save"}</button>
                  <button class="d-btn d-btn-sm d-btn-ghost" disabled={!!busy} onclick={() => (tagging = "")}>Cancel</button>
                </div>
              </div>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}

  {#if loaded && others.length}
    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-2 p-5">
        <h2 class="d-card-title text-base">Other rules</h2>
        <p class="text-sm opacity-70">Rules on tools none of these agents has yet, and on agents' built-in tools. They apply to every agent that uses the tool.</p>
        <ul class="flex flex-col gap-2">
          {#each others as f, i (i)}
            <li class="rounded-box border border-base-300 p-3">
              <span class="wrap-any font-medium">{toolOf(f)}</span>
              <FenceLine fence={f} />
            </li>
          {/each}
        </ul>
      </div>
    </div>
  {/if}

  <div class="d-card d-card-border bg-base-100">
    <div class="d-card-body gap-3 p-5">
      <h2 class="d-card-title text-base">Start a temporary agent</h2>
      {#if recipeList.length === 0}
        <p class="text-sm opacity-70">This node has no recipes to start one from.</p>
      {:else}
        <form class="grid gap-3 sm:grid-cols-2" onsubmit={submit}>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Kind of agent</span>
            <select class="d-select w-full" bind:value={recipe}>
              {#each recipeList as r (r.name)}<option value={r.name}>{r.name}{r.description ? ` — ${r.description}` : ""}</option>{/each}
            </select>
          </label>
          {#if channelNames.length > 1}
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Its output goes to</span>
              <select class="d-select w-full" bind:value={channel}>
                {#each channelNames as ch (ch)}<option value={ch}>{ch === "local" ? "this page" : ch}</option>{/each}
              </select>
            </label>
          {/if}
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Name (optional)</span>
            <input class="d-input w-full" bind:value={name} placeholder="made from the kind's name" />
          </label>
          <div class="flex items-end">
            <button class="d-btn d-btn-primary" type="submit" disabled={!!busy || !recipe}>{busy === "spawn" ? "Starting…" : "Start"}</button>
          </div>
        </form>
      {/if}
    </div>
  </div>
</section>
