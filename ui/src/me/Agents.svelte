<script lang="ts">
  import { onMount } from "svelte";
  import { tagColour } from "../lib/tagcolor";
  import WatchAgent from "./WatchAgent.svelte";
  import { agents as loadAgents, agentAction, launch, launchOptions, APIError, type AgentAction, type LaunchOptions, type MyAgent } from "../lib/userApi";

  let { onLost }: { onLost: (err: unknown) => void } = $props();

  let list: MyAgent[] = $state([]);
  let loaded = $state(false);
  let error = $state("");
  let notice = $state("");
  let busy = $state("");
  // the agent whose watch is open
  let watching = $state("");

  let options: LaunchOptions | null = $state(null);
  let launching = $state(false);
  let profile = $state("");
  let channel = $state("");
  let name = $state("");
  let chosen: string[] = $state([]);

  const reason = (err: unknown) => (err instanceof APIError ? err.message : "The node did not answer.");

  async function refresh() {
    try {
      list = await loadAgents();
      loaded = true;
    } catch (err) {
      onLost(err);
      error = reason(err);
    }
  }

  onMount(() => {
    refresh();
    const every = setInterval(() => {
      if (!document.hidden && !busy) refresh();
    }, 30_000);
    return () => clearInterval(every);
  });

  async function act(agent: string, action: AgentAction) {
    busy = agent;
    error = notice = "";
    try {
      await agentAction(agent, action);
      notice = `${agent}: ${action === "stop" ? "stopped" : action === "start" ? "started" : "restarted"}.`;
      await refresh();
    } catch (err) {
      onLost(err);
      error = `${agent}: ${reason(err)}`;
    } finally {
      busy = "";
    }
  }

  async function openLaunch() {
    error = notice = "";
    try {
      options = await launchOptions();
      profile = options.profiles[0]?.name ?? "";
      channel = options.channels[0] ?? "";
      name = "";
      chosen = [];
      launching = true;
    } catch (err) {
      onLost(err);
      error = reason(err);
    }
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = "launch";
    error = notice = "";
    try {
      const got = await launch(profile, channel, name.trim(), chosen);
      notice = `${got.name} is starting.`;
      launching = false;
      await refresh();
    } catch (err) {
      onLost(err);
      error = reason(err);
    } finally {
      busy = "";
    }
  }

  function toggle(tag: string) {
    chosen = chosen.includes(tag) ? chosen.filter((t) => t !== tag) : [...chosen, tag];
  }
</script>

<section class="flex flex-col gap-4">
  <div class="flex flex-wrap items-end justify-between gap-2">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Your agents</h1>
      <p class="mt-1 max-w-2xl opacity-70">The agents that belong to you and carry a tag you hold.</p>
    </div>
    {#if !launching}<button class="d-btn d-btn-sm d-btn-primary" onclick={openLaunch}>Launch an agent</button>{/if}
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  {#if launching && options}
    <form class="d-card d-card-border bg-base-100" onsubmit={submit}>
      <div class="d-card-body gap-3 p-4">
        <h2 class="font-semibold">Launch an agent</h2>
        {#if options.profiles.length === 0}
          <p class="text-sm opacity-70">No profile is open to you yet. The admin gives you the tags a profile needs.</p>
        {:else if options.channels.length === 0}
          <p class="text-sm opacity-70">An agent answers on a channel of yours, and you have none. Add one in chat with <code>/pao channels</code>.</p>
        {:else}
          <label class="flex flex-col gap-1 text-sm">
            <span class="opacity-70">Profile</span>
            <select class="d-select d-select-sm" bind:value={profile}>
              {#each options.profiles as p (p.name)}<option value={p.name}>{p.name}{p.description ? ` — ${p.description}` : ""}</option>{/each}
            </select>
          </label>
          <label class="flex flex-col gap-1 text-sm">
            <span class="opacity-70">Answers on</span>
            <select class="d-select d-select-sm" bind:value={channel}>
              {#each options.channels as c (c)}<option value={c}>{c}</option>{/each}
            </select>
          </label>
          <label class="flex flex-col gap-1 text-sm">
            <span class="opacity-70">Name (optional)</span>
            <input class="d-input d-input-sm" type="text" bind:value={name} placeholder="one is made from the profile" />
          </label>
          {#if options.tags.length}
            <fieldset class="flex flex-col gap-1 text-sm">
              <legend class="opacity-70">Tags, from those you hold</legend>
              <div class="flex flex-wrap gap-2">
                {#each options.tags as t (t.name)}
                  <label class="flex items-center gap-1"><input type="checkbox" class="d-checkbox d-checkbox-sm" checked={chosen.includes(t.name)} onchange={() => toggle(t.name)} />{t.name}</label>
                {/each}
              </div>
            </fieldset>
          {/if}
        {/if}
        <div class="flex gap-2">
          <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy === "launch" || !profile || !channel}>{busy === "launch" ? "Launching…" : "Launch"}</button>
          <button class="d-btn d-btn-sm d-btn-ghost" type="button" onclick={() => (launching = false)}>Cancel</button>
        </div>
      </div>
    </form>
  {/if}

  {#if loaded && list.length === 0}
    <p class="opacity-70">You have no agents on this node.</p>
  {/if}
  <ul class="flex flex-col gap-3">
    {#each list as a (a.name)}
      <li class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-2 p-4">
          <div class="flex flex-wrap items-center gap-2">
            <span class="font-semibold">{a.name}</span>
            <span class="d-badge d-badge-sm">{a.state}</span>
            {#if a.mode}<span class="d-badge d-badge-sm d-badge-warning">{a.mode}</span>{/if}
            {#each a.tags as t (t)}<span class={["rounded-full px-2.5 py-0.5 text-xs font-semibold text-white", tagColour(t)]}>{t}</span>{/each}
          </div>
          <div class="flex flex-wrap gap-2">
            {#if a.state === "stopped"}
              <button class="d-btn d-btn-xs" disabled={busy === a.name} onclick={() => act(a.name, "start")}>Start</button>
            {:else}
              <button class="d-btn d-btn-xs" disabled={busy === a.name} onclick={() => act(a.name, "stop")}>Stop</button>
            {/if}
            <button class="d-btn d-btn-xs" disabled={busy === a.name} onclick={() => act(a.name, "restart")}>Restart</button>
            <button class="d-btn d-btn-xs d-btn-ghost" onclick={() => (watching = watching === a.name ? "" : a.name)}>{watching === a.name ? "Close watch" : "Watch live"}</button>
          </div>
          {#if watching === a.name}<WatchAgent agent={a.name} {onLost} />{/if}
        </div>
      </li>
    {/each}
  </ul>
</section>
