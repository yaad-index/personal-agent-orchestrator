<script lang="ts">
  import { onMount } from "svelte";
  import {
    node,
    channels,
    bindings,
    bind,
    unbind,
    channelDefaults,
    setDefault,
    clearDefault,
    people,
    type Agent,
    type Binding,
    type Channel,
  } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let agents: Agent[] = $state([]);
  let chans: Channel[] = $state([]);
  let list: Binding[] = $state([]);
  let defaults: Record<string, string> = $state({});
  let names: string[] = $state([]);
  let loaded = $state(false);
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  let tab: "output" | "defaults" = $state("output");
  let adding = $state(false);

  // the new binding
  let agent = $state("");
  let stream = $state("stdout");
  let dest = $state("channel:local");
  let privateTo = $state("");
  let level = $state("");
  let prefix = $state("");

  // A destination is the local channel, an admitted group or named topic, or a
  // private conversation with a person.
  const groupDests = $derived(chans.flatMap((c) => c.groups.map((g) => ({ to: `group:${g}`, label: `${g} (${c.name})` }))));
  // A default is set on a configured channel that takes chat, or a group.
  const defaultKeys = $derived([
    ...chans.filter((c) => c.kind !== "local").map((c) => ({ key: c.name, name: c.name, kind: c.kind })),
    ...chans.flatMap((c) => c.groups.map((g) => ({ key: `group:${g}`, name: g, kind: `group on ${c.name}` }))),
  ]);
  const key = (b: Binding) => `${b.agent}\x00${b.stream || "stdout"}\x00${b.to}`;

  // where a binding sends, in words
  function where(to: string): string {
    const [kind, rest] = [to.slice(0, to.indexOf(":")), to.slice(to.indexOf(":") + 1)];
    if (to === "channel:local") return "the local channel";
    if (kind === "group") return `group ${rest}`;
    if (kind === "channel") return `channel ${rest}`;
    if (kind === "private") {
      const [who, on] = rest.split("@");
      return on ? `${who}, privately on ${on}` : `${who}, privately`;
    }
    return to;
  }

  async function load() {
    try {
      const [info, cs, bs, ds] = await Promise.all([node(), channels(), bindings(), channelDefaults()]);
      agents = info.agents;
      chans = cs;
      list = bs.bindings;
      defaults = Object.fromEntries(ds.defaults.map((d) => [d.channel ?? "", d.agent]));
      if (!agent && agents.length) agent = agents[0].name;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the bindings.";
    } finally {
      loaded = true;
    }
  }

  onMount(() => {
    load();
    // the names only fill the private picker's suggestions
    people()
      .then((ps) => (names = ps.map((p) => p.name)))
      .catch(() => {});
  });

  async function run(what: () => Promise<string>) {
    busy = true;
    error = "";
    notice = "";
    try {
      notice = await what();
      return true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "That did not work.";
      return false;
    } finally {
      busy = false;
      await load();
    }
  }

  async function add(e: SubmitEvent) {
    e.preventDefault();
    const to = dest === "private" ? `private:${privateTo.trim()}` : dest;
    const ok = await run(async () => {
      const b = await bind({ agent, stream, to, level: stream === "stdout" ? level.trim() || undefined : undefined, prefix: stream === "stdout" ? prefix.trim() || undefined : undefined });
      return `${b.agent}'s ${b.stream === "stderr" ? "errors" : "replies"} now go to ${where(b.to)}.`;
    });
    if (ok) {
      adding = false;
      prefix = "";
      level = "";
      privateTo = "";
    }
  }

  function remove(b: Binding) {
    const what = b.stream === "stderr" ? "errors" : "replies";
    if (!confirm(`Stop sending ${b.agent}'s ${what} to ${where(b.to)}?`)) return;
    run(async () => {
      await unbind(b);
      return `${b.agent}'s ${what} no longer go to ${where(b.to)}.`;
    });
  }

  const pick = (key: string, value: string) =>
    run(async () => {
      if (!value) {
        const c = await clearDefault(key);
        return c.previous ? `${key} has no default agent now (was ${c.previous}).` : `${key} has no default agent.`;
      }
      const c = await setDefault(key, value);
      return `${key}'s default agent is ${value}${c.previous ? `, was ${c.previous}` : ""}${c.left ? `; ${value} is no longer the default of ${c.left}` : ""}.`;
    });
</script>

<section class="flex flex-col gap-4">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Output routing</h1>
      <p class="mt-1 text-sm opacity-70">Where each agent's output goes, and who answers a channel.</p>
    </div>
    <div role="tablist" class="d-tabs d-tabs-box d-tabs-sm">
      <button role="tab" class={["d-tab", tab === "output" && "d-tab-active"]} aria-selected={tab === "output"} onclick={() => (tab = "output")}>Output <span class="ms-1 opacity-60">{list.length}</span></button>
      <button role="tab" class={["d-tab", tab === "defaults" && "d-tab-active"]} aria-selected={tab === "defaults"} onclick={() => (tab = "defaults")}>Defaults <span class="ms-1 opacity-60">{defaultKeys.length}</span></button>
    </div>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  {#if !loaded}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else if tab === "output"}
    {#if agents.length && !adding}
      <div><button class="d-btn d-btn-primary d-btn-sm" onclick={() => (adding = true)}>Add a binding</button></div>
    {/if}

    {#if adding}
      <form class="d-card d-card-border bg-base-100" onsubmit={add}>
        <div class="d-card-body gap-3 p-5">
          <h2 class="d-card-title text-base">Add a binding</h2>
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Agent</span>
              <select class="d-select w-full" bind:value={agent}>
                {#each agents as a (a.name)}<option value={a.name}>{a.name}</option>{/each}
              </select>
            </label>
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Goes to</span>
              <select class="d-select w-full" bind:value={dest}>
                <option value="channel:local">the local channel</option>
                {#each groupDests as g (g.to)}<option value={g.to}>group {g.label}</option>{/each}
                <option value="private">a person, privately…</option>
              </select>
            </label>
            {#if dest === "private"}
              <label class="d-fieldset p-0 sm:col-span-2">
                <span class="d-fieldset-legend">With</span>
                <input class="d-input w-full" bind:value={privateTo} list="b-people" placeholder="alice, or alice@channel" required autocomplete="off" />
                <datalist id="b-people">{#each names as n, i (i)}<option value={n}></option>{/each}</datalist>
              </label>
            {/if}
          </div>
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">More options</summary>
            <div class="d-collapse-content grid gap-3 sm:grid-cols-3">
              <label class="d-fieldset p-0">
                <span class="d-fieldset-legend">Sends</span>
                <select class="d-select d-select-sm w-full" bind:value={stream}>
                  <option value="stdout">its replies</option>
                  <option value="stderr">its errors</option>
                </select>
              </label>
              {#if stream === "stdout"}
                <label class="d-fieldset p-0">
                  <span class="d-fieldset-legend">Level: a number, or log</span>
                  <input class="d-input d-input-sm w-full" bind:value={level} placeholder="the node's own" />
                </label>
                <label class="d-fieldset p-0">
                  <span class="d-fieldset-legend">Shown as</span>
                  <input class="d-input d-input-sm w-full" bind:value={prefix} placeholder="its name" />
                </label>
              {/if}
            </div>
          </details>
          <div class="flex gap-2">
            <button class="d-btn d-btn-primary d-btn-sm" type="submit" disabled={busy || !agent}>Bind</button>
            <button class="d-btn d-btn-ghost d-btn-sm" type="button" onclick={() => (adding = false)}>Cancel</button>
          </div>
        </div>
      </form>
    {/if}

    {#if list.length === 0}
      <p class="text-sm opacity-70">{agents.length ? "No agent's output is bound anywhere." : "No agents on this node."}</p>
    {:else}
      <ul class="flex flex-col gap-2">
        {#each list as b (key(b))}
          <li class="flex flex-wrap items-center justify-between gap-2 rounded-box border border-base-300 bg-base-100 px-4 py-2.5">
            <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <span class="font-semibold">{b.agent}</span>
              <span class="opacity-50" aria-hidden="true">→</span>
              <span class="wrap-any">{where(b.to)}</span>
              {#if b.stream === "stderr"}<span class="d-badge d-badge-sm d-badge-warning d-badge-soft">errors</span>{/if}
              {#if b.level}<span class="d-badge d-badge-sm d-badge-ghost">level {b.level}</span>{/if}
              {#if b.prefix}<span class="d-badge d-badge-sm d-badge-ghost">as {b.prefix}</span>{/if}
            </div>
            {#if b.from === "config"}
              <span class="d-badge d-badge-sm d-badge-outline" title="Set in the configuration file, and changed there">config</span>
            {:else}
              <button class="d-btn d-btn-ghost d-btn-xs text-error" disabled={busy} onclick={() => remove(b)}>Remove</button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  {:else}
    <p class="text-sm opacity-70">A message that names no agent goes to its channel's default.</p>
    {#if defaultKeys.length === 0}
      <p class="text-sm opacity-70">No channel here takes chat.</p>
    {:else}
      <ul class="flex flex-col gap-2">
        {#each defaultKeys as d (d.key)}
          <li class="flex flex-wrap items-center justify-between gap-2 rounded-box border border-base-300 bg-base-100 px-4 py-2">
            <div class="flex min-w-0 flex-wrap items-center gap-2">
              <span class="wrap-any font-semibold">{d.name}</span>
              <span class="d-badge d-badge-sm d-badge-ghost">{d.kind}</span>
            </div>
            <select class="d-select d-select-sm w-auto" aria-label={`Default agent of ${d.key}`} value={defaults[d.key] ?? ""} disabled={busy} onchange={(e) => pick(d.key, (e.currentTarget as HTMLSelectElement).value)}>
              <option value="">no default</option>
              {#each agents as a (a.name)}<option value={a.name}>{a.name}</option>{/each}
              {#if defaults[d.key] && !agents.some((a) => a.name === defaults[d.key])}<option value={defaults[d.key]}>{defaults[d.key]}</option>{/if}
            </select>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>
