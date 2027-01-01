<script lang="ts">
  import ProfileLabel from "../components/ProfileLabel.svelte";
  import { onMount, tick, untrack } from "svelte";
  import { node, type Agent, type WatchLine } from "../lib/api";
  import { watch } from "../lib/watch";

  let { agent: initial = "", onLost }: { agent?: string; onLost: (err: unknown) => void } = $props();

  // A long watch keeps only its latest lines on the page.
  const keep = 2000;
  const levels = [
    { n: 1, label: "What it says" },
    { n: 2, label: "…and what it does" },
    { n: 3, label: "…and what comes back, and its thinking" },
    { n: 4, label: "Everything" },
  ];

  let agents: Agent[] = $state([]);
  // the page is made anew for each agent it opens on, so the first value is the one
  let agent = $state(untrack(() => initial));
  let selectedAgent = $derived(agents.find((a) => a.name === agent));
  let level = $state(1);
  let lines: WatchLine[] = $state([]);
  let dropped = $state(0);
  let watching = $state(false);
  let error = $state("");
  let follow = $state(true);
  let pane: HTMLElement | undefined = $state();
  let abort: AbortController | null = null;

  onMount(() => {
    node()
      .then((info) => {
        agents = info.agents;
        if (!agent && agents.length) agent = agents[0].name;
        if (untrack(() => initial)) start();
      })
      .catch((err) => {
        onLost(err);
        error = err instanceof Error ? err.message : "Could not load the agents.";
      });
    return stop;
  });

  async function start() {
    stop();
    lines = [];
    dropped = 0;
    error = "";
    const ac = new AbortController();
    abort = ac;
    watching = true;
    try {
      await watch(agent, level, 0, add, ac.signal);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "The watch ended.";
    } finally {
      if (abort === ac) {
        watching = false;
        abort = null;
      }
    }
  }

  function stop() {
    abort?.abort();
    abort = null;
    watching = false;
  }

  async function add(l: WatchLine) {
    lines.push(l);
    if (lines.length > keep) {
      dropped += lines.length - keep;
      lines.splice(0, lines.length - keep);
    }
    if (follow) {
      await tick();
      pane?.scrollTo({ top: pane.scrollHeight });
    }
  }

  // Scrolling up to read stops following; scrolling back to the end resumes.
  function scrolled() {
    if (pane) follow = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 24;
  }

  const at = (t?: string) => (t ? new Date(t).toLocaleTimeString() : "");
</script>

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Live</h1>
    <p class="mt-1 max-w-2xl opacity-70">Follow an agent as it works. Watching changes nothing for the agent or anyone else.</p>
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  <div class="d-card d-card-border bg-base-100">
    <div class="d-card-body flex-row flex-wrap items-end gap-3 p-4">
      <label class="flex flex-col gap-1 text-sm">
        <span class="opacity-70">Agent</span>
        <select class="d-select d-select-sm" bind:value={agent} disabled={watching}>
          {#each agents as a (a.name)}<option value={a.name}>{a.name}{a.state === "running" ? "" : " (stopped)"}</option>{/each}
        </select>
        <ProfileLabel profile={selectedAgent?.profile} />
        {#if selectedAgent?.user}<span class="wrap-any min-w-0 text-sm opacity-70">Belongs to {selectedAgent.user}</span>{/if}
      </label>
      <label class="flex flex-col gap-1 text-sm">
        <span class="opacity-70">Show</span>
        <select class="d-select d-select-sm" bind:value={level} disabled={watching}>
          {#each levels as l (l.n)}<option value={l.n}>{l.label}</option>{/each}
        </select>
      </label>
      {#if watching}
        <button class="d-btn d-btn-sm d-btn-outline" onclick={stop}>Stop</button>
        <span class="flex items-center gap-2 text-sm opacity-70"><span class="d-status d-status-success animate-pulse"></span>following</span>
      {:else}
        <button class="d-btn d-btn-sm d-btn-primary" onclick={start} disabled={!agent}>Watch</button>
      {/if}
    </div>
  </div>

  {#if watching || lines.length}
    <div
      class="h-[60vh] overflow-y-auto rounded-box border border-base-300 bg-base-100 p-3 font-mono text-sm"
      bind:this={pane}
      onscroll={scrolled}
      role="log"
      aria-live="polite"
    >
      {#if dropped}<div class="text-xs opacity-60">{dropped} earlier lines are no longer shown.</div>{/if}
      {#each lines as l, i (i + dropped)}
        <div class={["py-0.5", l.history && "opacity-70"]}><span class="text-xs opacity-60">{at(l.time)}</span> <span class="wrap-any whitespace-pre-wrap">{l.text}</span></div>
      {/each}
      {#if watching && lines.length === 0}<div class="opacity-60">Waiting for it to say something…</div>{/if}
    </div>
    {#if !follow}<button class="d-btn d-btn-sm d-btn-ghost self-start" onclick={() => { follow = true; pane?.scrollTo({ top: pane.scrollHeight }); }}>Jump to the latest</button>{/if}
  {/if}
  <p class="text-xs opacity-60">An agent's settings can sort its own output into these steps differently.</p>
</section>
