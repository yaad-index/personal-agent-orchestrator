<script lang="ts">
  import { onMount, tick } from "svelte";
  import { caveats, type Caveats, type Caveat } from "../lib/api";

  // agent is the agent the page was opened for, from its badge on the Agents
  // page: its caveats are scrolled to and marked
  let { agent = "", onLost }: { agent?: string; onLost: (err: unknown) => void } = $props();
  let list = $state<Caveats | null>(null);
  let error = $state("");

  const anchor = (name: string) => "caveats-agent-" + encodeURIComponent(name);
  const listed = $derived(!!list?.agents.some((a) => a.agent === agent));

  async function load() {
    try {
      list = await caveats();
      error = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the caveats.";
    }
  }
  onMount(async () => {
    await load();
    if (!agent) return;
    await tick();
    document.getElementById(anchor(agent))?.scrollIntoView({ block: "start" });
  });
</script>

{#snippet caveat(c: Caveat)}
  <li class="flex flex-col gap-1">
    <h3 class="font-semibold">{c.title}</h3>
    <p class="wrap-any text-sm">{c.means}</p>
    <p class="wrap-any text-sm opacity-80"><span class="font-medium">What you can do:</span> {c.remedy}</p>
  </li>
{/snippet}

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Caveats</h1>
      <p class="mt-1 max-w-2xl opacity-70">What pao does not enforce on this node, from its state now: for every agent, and for each agent it holds for. SECURITY.md has the whole account.</p>
    </div>
    <button class="d-btn d-btn-ghost d-btn-sm" onclick={load}>Refresh</button>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft wrap-any" role="alert">{error}</div>{/if}

  {#if list === null}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else}
    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-4">
        <h2 class="text-lg font-semibold">Every agent</h2>
        <ul class="flex flex-col gap-4">
          {#each list.node as c (c.key)}{@render caveat(c)}{/each}
        </ul>
      </div>
    </div>

    <div class="flex flex-col gap-3">
      <h2 class="text-lg font-semibold">By agent</h2>
      {#if agent && !listed}
        <div class="d-alert d-alert-info d-alert-soft wrap-any" role="status">{agent} has no caveat of its own now.</div>
      {/if}
      {#each list.agents as a (a.agent)}
        <div id={anchor(a.agent)} class={["d-card d-card-border scroll-mt-20 bg-base-100", a.agent === agent && "border-warning"]}>
          <div class="d-card-body gap-3 p-4">
            <h2 class="wrap-any text-base font-semibold">{a.agent}</h2>
            <ul class="flex flex-col gap-4">
              {#each a.caveats as c (c.key)}{@render caveat(c)}{/each}
            </ul>
          </div>
        </div>
      {:else}
        <p class="text-sm opacity-70">No agent has a caveat of its own now.</p>
      {/each}
    </div>
  {/if}
</section>
