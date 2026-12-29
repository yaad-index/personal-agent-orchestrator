<script lang="ts">
  import ProfileLabel from "../components/ProfileLabel.svelte";
  import { onMount } from "svelte";
  import TagPicker from "../components/TagPicker.svelte";
  import TagChip from "../components/TagChip.svelte";
  import SeedPicker from "../components/SeedPicker.svelte";
  import BuiltinToolsLine from "../components/BuiltinToolsLine.svelte";
  import { harvest, node, caveats, launchProfiles, channels, channelDefaults, channelConfig, bindings, people, bundles, fences, agentAction, spawn, kill, collect, leftAgents, type Left, changeAgentTags, setAgentMode, type Agent, type KillResult, type LaunchProfile, type Bundle, type Fence, type Harvest } from "../lib/api";
  import { tagDiff } from "../lib/tags";
  import { tagRules } from "../lib/tagrules";
  import { answerers, answersOn, defaultsByKey, how } from "../lib/answering";
  import { modes, modeAbout, modeNote, loosens, looseWarning, unconfinedNote } from "../lib/modes";

  // seed is a harvest to launch from, as "Launch from this" on a harvest asks
  // (ADR-0096): the form opens with it chosen
  let { profile = "", seed: launchFrom = "", onLost }: { profile?: string; seed?: string; onLost: (err: unknown) => void } = $props();
  let preset = $state.raw<Harvest | null>(null);
  let agents: Agent[] = $state([]);
  const rank = { unused: 0, idle: 1, active: 2, stopped: 3 };
  const ordered = $derived([...agents].sort((a, b) => rank[a.flag] - rank[b.flag]));
  let now = $state(Date.now());

  function ago(timestamp: string) {
    const minutes = Math.floor((now - Date.parse(timestamp)) / 60000);
    if (minutes < 1) return "just now";
    if (minutes < 60) return `${minutes} min ago`;
    if (minutes < 1440) return `${Math.floor(minutes / 60)} hr ago`;
    const days = Math.floor(minutes / 1440);
    return `${days} ${days === 1 ? "day" : "days"} ago`;
  }

  // temporary agents a restart left behind, which pao ends on the operator's word
  let left: Left[] = $state([]);
  let tagDefs: Bundle[] = $state.raw([]);
  let rules: Fence[] = $state.raw([]);
  // the titles of each agent's own caveats now; an agent with none is absent
  let caveated: Record<string, string[]> = $state({});
  let launchProfileList: LaunchProfile[] = $state([]);
  let launchProfile = $state("");
  let waitingForSeed = $state(false);
  const chosen = $derived(launchProfileList.find((r) => r.name === launchProfile));
  // the channel a started agent's output goes to; asked only when the node
  // has more than one, as pao then needs it named
  let channelNames: string[] = $state([]);
  let channel = $state("local");
  // the people a started agent may belong to; asked only when there are
  // several, and left alone it is the node's owner's
  const canSeed = $derived(!!chosen?.instructions && !chosen.share_login);
  let launchTags = $state<string[]>([]);
  let owners: string[] = $state([]);
  let owner = $state("");
  // the agent that answers on each channel now, so the form can say whether
  // the started agent takes a channel over (ADR-0079)
  let holders: Record<string, string> = $state({});
  let takeOver = $state(false);
  // the harvest the started agent's working directory is made from; empty is
  // a fresh one (ADR-0089)
  let seed = $state("");
  // remade after each start, so the harvests are read again
  let seedKey = $state(0);
  // the started agent's own permission mode; empty sets none (ADR-0094)
  let mode = $state("");
  const target = $derived(channelNames.length > 1 ? channel : (channelNames[0] ?? ""));
  const holder = $derived(target && target !== "local" ? (holders[target] ?? "") : "");
  function loadHolders() {
    channelDefaults()
      .then((d) => (holders = Object.fromEntries(d.defaults.map((x) => [x.channel, x.agent]))))
      .catch(() => {});
  }
  // the conversations each agent answers on, as its default agent or by a
  // binding of its replies; unknown (null) when they could not be read
  let answering: ReturnType<typeof answersOn> | null = $state(null);
  function loadAnswering() {
    Promise.all([channelConfig(), bindings(), channelDefaults()])
      .then(([l, bs, ds]) => (answering = answersOn(answerers(l.channels, bs.bindings, defaultsByKey(ds.defaults)))))
      .catch(() => {});
  }
  let name = $state("");
  let busy = $state("");
  let error = $state("");
  let notice = $state("");
  let loaded = $state(false);
  // the agent whose tags are being changed, and its tags as they will be
  let tagging = $state("");
  let draftTags: string[] = $state([]);

  // each tag's deny and ask marks, for its chip
  const marks = $derived(new Map(tagDefs.map((b) => [b.name, tagRules(b, rules)])));

  async function load() {
    try {
      const [info, b, f, r, cs] = await Promise.all([node(), bundles(), fences(), launchProfiles(), channels()]);
      agents = info.agents;
      left = await leftAgents().catch(() => []);
      caveats()
        .then((c) => (caveated = Object.fromEntries(c.agents.map((x) => [x.agent, x.caveats.map((v) => v.title)]))))
        .catch(() => {});
      tagDefs = b;
      rules = f;
      launchProfileList = r;
      channelNames = cs.map((c) => c.name);
      if (!channelNames.includes(channel) && channelNames.length) channel = channelNames[0];
      if (!launchProfile && profile && r.some((p) => p.name === profile)) launchProfile = profile;
      loadAnswering();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the agents.";
    } finally {
      loaded = true;
    }
  }

  onMount(() => {
    load();
    // Refresh only the agent list. Keep the launch form and tag edits intact.
    let nextRefresh = Date.now() + 30000;
    let refreshing = false;
    const timer = setInterval(async () => {
      now = Date.now();
      if (document.hidden || busy || tagging || !loaded) return;
      if (refreshing || (now < nextRefresh && !agents.some(a => a.starting || a.session_pending))) return;
      refreshing = true;
      nextRefresh = now + 30000;
      const previous = agents;
      try {
        const info = await node();
        if (agents === previous && !busy && !tagging) agents = info.agents;
      } catch (err) {
        onLost(err);
      } finally {
        refreshing = false;
      }
    }, 1000);
    if (launchFrom) {
      waitingForSeed = true;
      harvest(launchFrom)
        .then((h) => {
          if (!h.complete) throw new Error("The harvest is incomplete.");
          preset = h;
          waitingForSeed = false;
          if (!launchProfile && h.profile) launchProfile = h.profile;
        })
        .catch((err) => {
          onLost(err);
          error = `Could not load harvest ${launchFrom} to launch from: ${err instanceof Error ? err.message : err}`;
        });
    }
    loadHolders();
    people()
      .then((ps) => (owners = ps.map((p) => p.name)))
      .catch(() => {});
    return () => clearInterval(timer);
  });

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

  const act = (a: Agent, action: "start" | "stop" | "restart" | "resume") =>
    run(a.name + action, async () => {
      await agentAction(a.name, action);
      return action === "start" ? "" : `${a.name} ${action === "stop" ? "stopped" : "restarted"}.`;
    });

  // What becomes of an ended agent's work: kept as a harvest, or, ended
  // without collecting, removed with nothing kept (ADR-0092).
  const fate = (collect: boolean) =>
    collect ? "What it made is kept as a harvest first, then its working directory is removed." : "Its working directory is removed and nothing it made is kept. This can't be undone.";

  function ended(name: string, res: KillResult) {
    if (res.not_collected) return `${name} ended without collecting. Nothing it made was kept${res.workdir_retained ? "; its working directory was left in place" : res.workdir_kept ? "; its working directory could not be removed, so it was kept" : ""}.`;
    return `${name} ended. Its results are kept as harvest ${res.harvest.id}${res.harvest.complete ? "" : " (incomplete: its working directory was kept)"}.`;
  }

  function end(a: Agent, collect = true) {
    if (!confirm(`End ${a.name}${collect ? "" : " without collecting"}? ${fate(collect)}${a.answers ? ` ${a.answers} goes back to the agent it had before, if any.` : ""}`)) return;
    run(a.name + (collect ? "kill" : "drop"), async () => {
      const res = await kill(a.name, collect);
      seedKey++;
      return ended(a.name, res);
    });
  }

  // A stopped agent the operator launched is collected without ending it:
  // its home is copied as a harvest, and it stays to start again.
  const collectHome = (a: Agent) =>
    run(a.name + "collect", async () => {
      const h = await collect(a.name);
      seedKey++;
      return `${a.name} collected as harvest ${h.id}${h.complete ? "" : " (incomplete)"}. It is still here, stopped.`;
    });

  // A session left by a restart: a workdir pao made is harvested then removed
  // as for any temporary agent. Any other, a configured agent's, keeps its
  // working directory, and cannot be collected, as the directory its old
  // session worked in is not known.
  function endLeft(l: Left, collect = true) {
    const what = !l.collectable
      ? "Its working directory is kept; nothing is collected or removed."
      : fate(collect);
    if (!confirm(`End ${l.name}${collect ? "" : " without collecting"}?${l.running ? " Its session is stopped." : ""} ${what}`)) return;
    run(l.name + (collect ? "kill" : "drop"), async () => {
      const res = await kill(l.name, collect);
      seedKey++;
      if (!l.collectable) return `${l.name} ended. Nothing was collected, and its working directory was kept.`;
      return ended(l.name, res);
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
      const said = `${a.name} now carries ${out.tags.length ? out.tags.join(", ") : "no tags"}, from its next action.`;
      return out.mounts?.length ? `${said} ${out.mounts.join(" ")}` : said;
    });
  }

  // setMode sets an agent's own permission mode, from its next call
  // (ADR-0094 point 6). Auto and skip, the ones that loosen, are confirmed
  // first.
  function setMode(a: Agent, to: string, sel: HTMLSelectElement) {
    if (loosens(to) && !confirm(looseWarning(a.name, to))) {
      sel.value = a.mode_set || "ask";
      return;
    }
    run(a.name + "mode", async () => {
      const m = await setAgentMode(a.name, to);
      const note = [modeNote(m.mode, m.from), m.unconfined ? unconfinedNote : ""].filter(Boolean).join("; ");
      return `${a.name} is set to ${m.set} mode, from its next action${note ? `; ${note}` : ""}.`;
    });
  }

  function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!chosen || waitingForSeed || (preset && !canSeed)) return;
    if (loosens(mode) && !confirm(looseWarning(name.trim() || `the ${launchProfile} agent`, mode))) return;
    run("spawn", async () => {
      const continued = canSeed ? seed : "";
      const s = await spawn(launchProfile, name.trim(), channelNames.length > 1 ? channel : "", owners.length > 1 ? owner : "", !!holder && takeOver, continued, mode, launchTags);
      name = "";
      const inMode = mode ? ` It runs in ${mode} mode.` : "";
      mode = "";
      preset = null;
      launchTags = [];
      seedKey++;
      const where = target && target !== "local" ? ` It answers in ${target}.` : "";
      takeOver = false;
      loadHolders();
      const from = continued ? ` It continues harvest ${continued}.` : "";
      return `${s.name} started from ${launchProfile}.${where}${from}${inMode}`;
    });
  }

  const running = (a: Agent) => a.state === "running";
  // what a stale link means, for an agent taken back after a restart of pao
  const staleNote = "Taken back after pao restarted: its link to pao's tools was the old process's, so it may reach none of them. Restart it if it errors.";
</script>

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Agents</h1>
      <p class="mt-1 text-sm opacity-70">Click a tag to see what it gives.</p>
    </div>
    <button class="d-btn d-btn-ghost d-btn-sm" onclick={load}>Refresh</button>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft wrap-any" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  {#if !loaded}
    <div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
  {:else if agents.length === 0}
    <div class="d-card d-card-border bg-base-100"><div class="d-card-body opacity-70">No agents yet.</div></div>
  {:else}
    <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
      {#each ordered as a (a.name)}
        <li class="d-card d-card-border bg-base-100 shadow-xs">
          <div class="d-card-body gap-3 p-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex min-w-0 flex-wrap items-center gap-2">
                <h2 class="wrap-any min-w-0 text-base font-semibold">{a.name}</h2>
                <ProfileLabel profile={a.profile} />
                <span class="d-badge d-badge-sm d-badge-outline">{a.backend}</span>
              </div>
              <div class="flex max-w-full flex-wrap items-center gap-1">
                <span class={["d-badge d-badge-sm h-auto min-h-5 max-w-full py-0.5",a.flag === "active" ? "d-badge-success" : a.flag === "stopped" ? "d-badge-ghost" : "d-badge-warning"]}>
                  {a.hook_review ? "Waiting for hook approval" : a.session_pending ? "Running · waiting for readiness" : a.starting || busy === a.name + "start" ? "Starting…" : a.flag}
                </span>
                {#if a.last_activity}
                  <time class="text-xs opacity-70" datetime={a.last_activity} title={new Date(a.last_activity).toLocaleString()}>Last activity {ago(a.last_activity)}</time>
                {/if}
                {#if a.one_off}<span class="text-xs">temporary</span>{/if}
                {#if a.answers}<span class="text-xs">answers in {a.answers}</span>{/if}
                {#if a.mode && a.mode !== "ask"}<span class="text-xs">{a.mode} mode</span>{/if}
                {#if a.stale}<span class="d-badge d-badge-sm d-badge-warning">stale link</span>{/if}
                {#if caveated[a.name]?.length}
                  {@const cs = caveated[a.name]}
                  <a class="d-badge d-badge-sm d-badge-warning d-badge-soft gap-1" href={"#/caveats?agent=" + encodeURIComponent(a.name)} title={`What pao does not enforce for ${a.name}: ${cs.join("; ")}`}>
                    <span aria-hidden="true">⚠</span>{cs.length} {cs.length === 1 ? "caveat" : "caveats"}
                  </a>
                {/if}
              </div>
            </div>
            {#if a.workdir}
              <details class="d-collapse d-collapse-arrow bg-base-200">
                <summary class="d-collapse-title min-h-0 py-2 text-sm font-medium">Working directory</summary>
                <div class="d-collapse-content"><code class="wrap-any block select-all text-xs">{a.workdir}</code></div>
              </details>
            {/if}
            {#if a.start_error}
              <div role="alert" class="text-sm text-error">{a.start_error}</div>
            {/if}
            {#if a.session_pending}
              <div class="text-sm">Inspect the session with <code>pao attach {a.name}</code> if it needs input.</div>
            {/if}
            {#if a.login_issue}
              <details class="d-collapse d-collapse-arrow bg-warning/10">
                <summary class="d-collapse-title min-h-0 py-2 text-sm font-medium">Sign-in help</summary>
                <div class="d-collapse-content wrap-any text-sm">{a.login_issue}</div>
              </details>
            {/if}
            {#if a.stale}
              <div class="text-xs text-warning">{staleNote}</div>
            {/if}
            <div class="flex flex-wrap gap-1.5">
              {#each a.tags as t (t)}
                {@const m = marks.get(t)}
                <TagChip name={t} deny={m?.deny} ask={m?.ask} />
              {:else}
                <span class="text-xs opacity-60">no tags</span>
              {/each}
            </div>
            {#if a.mounts?.length || a.pending_mounts?.length}
              <div class="text-xs">
                {#if a.mounts?.length}
                  <div class="opacity-70">Mounts</div>
                  <ul class="list-none">
                    {#each a.mounts as m (m.folder)}
                      <li><code>{m.at}/</code> ← {m.folder} <span class="opacity-60">({m.mode === "rw" ? "read-write" : "read-only"}, {m.tags.join(", ")})</span></li>
                    {/each}
                  </ul>
                {/if}
                {#if a.pending_mounts?.length}
                  <div class="text-warning mt-1">Pending mount changes</div>
                  <ul class="list-none">
                    {#each a.pending_mounts as line (line)}
                      <li>{line}</li>
                    {/each}
                  </ul>
                {/if}
              </div>
            {/if}
            {#if answering}
              {@const on = answering[a.name] ?? []}
              <div class="flex flex-wrap items-center gap-1.5 text-sm">
                <span class="opacity-70">Answers on</span>
                {#each on as o (o.channel)}
                  <a class={["d-badge d-badge-sm h-auto min-h-5 max-w-full gap-1 py-0.5", o.isDefault ? "d-badge-primary d-badge-soft" : "d-badge-info d-badge-soft"]} href="#/conversations" title={`${o.channel}: ${how(o)}`}>
                    <span class="wrap-any">{o.channel}</span><span class="opacity-70">{o.isDefault && o.bound ? "default, bound" : o.isDefault ? "default" : "bound"}</span>
                  </a>
                {:else}
                  <span class="text-xs opacity-60">no conversation</span>
                {/each}
              </div>
            {/if}
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
              <label class="flex items-center gap-2">
                <span class="opacity-70">Mode</span>
                <select
                  class="d-select d-select-xs w-auto"
                  aria-label={`${a.name}'s mode`}
                  value={a.mode_set || "ask"}
                  disabled={!!busy}
                  onchange={(e) => setMode(a, e.currentTarget.value, e.currentTarget)}
                >
                  {#each modes as m (m)}<option value={m}>{m}</option>{/each}
                </select>
              </label>
              {#if a.mode_from?.length}<span class="text-xs opacity-70">{modeNote(a.mode, a.mode_from)}</span>{/if}
              {#if a.mode_unconfined}<span class="text-xs text-warning">{unconfinedNote}</span>{/if}
            </div>
            {#if a.builtin_tools}<BuiltinToolsLine tools={a.builtin_tools} own={a.temporary ? "its profile" : "its template"} />{/if}
            <div class="flex flex-wrap items-center gap-1">
              <a class="d-btn d-btn-xs d-btn-ghost" href={"#/watch/" + encodeURIComponent(a.name)}>Watch</a>
              {#if !a.one_off}
                {#if a.starting || a.session_pending || busy === a.name + "start"}
                  {#if a.session_pending}
                    <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => act(a, "stop")}>Stop</button>
                    {#if !a.starting}
                      <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => act(a, "start")}>Check readiness</button>
                    {/if}
                  {/if}
                {:else if running(a)}
                  <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => act(a, "restart")}>Restart</button>
                  {#if a.can_resume}
                    <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => act(a, "resume")}>Restart with resume</button>
                  {/if}
                  <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => act(a, "stop")}>Stop</button>
                {:else}
                  <button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy} onclick={() => act(a, "start")}>Start</button>
                  {#if a.temporary}
                    <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => collectHome(a)}>Collect</button>
                  {/if}
                {/if}
              {/if}
              {#if a.temporary}
                <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={!!busy} onclick={() => end(a)}>End</button>
                <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={!!busy} onclick={() => end(a, false)}>End without collect</button>
              {/if}
              <button class="d-btn d-btn-xs d-btn-ghost ms-auto" disabled={!!busy} aria-expanded={tagging === a.name} onclick={() => editTags(a)}>
                {tagging === a.name ? "Close" : "Edit tags"}
              </button>
            </div>
            {#if tagging === a.name}
              <div class="flex flex-col gap-3 rounded-box bg-base-200 p-3">
                <TagPicker bind:value={draftTags} mode="known" legend="Tags it carries" {onLost} />
                <div class="flex gap-2">
                  <button class="d-btn d-btn-sm d-btn-primary" disabled={!!busy} onclick={() => saveTags(a)}>{busy === a.name + "tags" ? "Saving…" : "Save"}</button>
                  <button class="d-btn d-btn-sm d-btn-ghost" disabled={!!busy} onclick={() => (tagging = "")}>Cancel</button>
                </div>
              </div>
            {/if}
            {#if a.current_task}
              <div class="mt-auto border-t border-base-300 pt-3">
                <div class="text-xs opacity-70">Current task · {a.current_task.status}</div>
                <a class="d-link wrap-anywhere font-medium" href={"#/tasks/" + encodeURIComponent(a.current_task.id)}>{a.current_task.title}</a>
              </div>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}

  {#if left.length}
    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-2 p-4">
        <h2 class="text-sm font-semibold">Left by a restart</h2>
        <p class="text-sm opacity-70">Sessions from before pao last started that pao could not take back. They take no messages, and their names can't be started again until they are ended. Ending one stops its session; a temporary agent's work can be collected first as a harvest, while a configured agent's working directory is always kept.</p>
        <ul class="flex flex-col gap-1">
          {#each left as l (l.name)}
            <li class="flex flex-wrap items-center gap-2">
              <span class="wrap-any font-medium">{l.name}</span>
              <span class={["d-badge d-badge-sm", l.running ? "d-badge-warning" : "d-badge-ghost"]}>{l.running ? "still running" : "stopped"}</span>
              {#if l.reason}<span class="d-badge d-badge-sm d-badge-outline">{l.reason === "not-verified" ? "could not be verified as the current session" : "no record"}</span>{/if}
              {#if l.collectable}
                <button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={!!busy} onclick={() => endLeft(l)}>{busy === l.name + "kill" ? "Ending…" : "End and harvest"}</button>
              {/if}
              <button class={["d-btn d-btn-xs d-btn-ghost text-error", !l.collectable && "ms-auto"]} disabled={!!busy} onclick={() => endLeft(l, false)}>{busy === l.name + "drop" ? "Ending…" : l.collectable ? "End without collect" : "End"}</button>
            </li>
          {/each}
        </ul>
      </div>
    </div>
  {/if}

  <details class="d-collapse d-collapse-arrow d-card-border bg-base-100" open={!!launchFrom || !!profile}>
    <summary class="d-collapse-title text-sm font-semibold">Start an agent</summary>
    <div class="d-collapse-content flex flex-col gap-3">
      {#if launchProfileList.length === 0}
        <p class="text-sm opacity-70">This node has no profiles to start one from.</p>
      {:else}
        <form class="grid gap-3 sm:grid-cols-2" onsubmit={submit}>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Runtime profile</span>
            <select class="d-select w-full" bind:value={launchProfile}>
              <option value="">Select a profile</option>
              {#each launchProfileList as r (r.name)}<option value={r.name}>{r.name}{r.description ? ` — ${r.description}` : ""}</option>{/each}
            </select>
          </label>
          {#if channelNames.length > 1}
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Its channel</span>
              <select class="d-select w-full" bind:value={channel}>
                {#each channelNames as ch (ch)}<option value={ch}>{ch === "local" ? "this page" : ch}</option>{/each}
              </select>
            </label>
          {/if}
          {#if target && target !== "local"}
            <div class="text-sm opacity-80 sm:col-span-2">
              {#if holder}
                <label class="flex items-center gap-2">
                  <input type="checkbox" class="d-checkbox d-checkbox-sm" bind:checked={takeOver} />
                  <span>{holder} answers in {target} now. Take over until this one ends, then {holder} gets it back.</span>
                </label>
              {:else}
                It answers in {target}, as its agent.
              {/if}
            </div>
          {/if}
          {#if owners.length > 1}
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Belongs to</span>
              <select class="d-select w-full" bind:value={owner}>
                <option value="">the node's owner</option>
                {#each owners as o (o)}<option value={o}>{o}</option>{/each}
              </select>
            </label>
          {/if}
          {#if chosen}
            <div class="sm:col-span-2 text-sm">
              <strong>{chosen.backend}</strong> · {chosen.model || "default model"} · {chosen.account || "no named account"}
              {#if chosen.share_login} · shared login{/if}
              <a class="d-link ml-2" href={"#/launch-profiles/" + encodeURIComponent(chosen.name)}>View settings</a>
              <p class="opacity-70">Choose the full set of tags for this run. A harvest supplies files only.</p>
            </div>
          {/if}
          {#if chosen?.builtin_tools}<div class="sm:col-span-2"><BuiltinToolsLine tools={chosen.builtin_tools} own="the profile" /></div>{/if}
          <TagPicker bind:value={launchTags} mode="held" legend="Launch tags" {onLost} />
          {#if canSeed && !waitingForSeed}
            {#key seedKey}<SeedPicker {launchProfile} {preset} bind:seed id="ag-seed" />{/key}
          {:else if preset || (chosen && !canSeed)}
            <p class="text-sm">{preset ? "To continue this harvest, select a profile with an instructions file and no shared login." : "This profile always starts fresh."}</p>
          {/if}
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Mode</span>
            <select class="d-select w-full" bind:value={mode}>
              <option value="">as its tags say (ask if none)</option>
              {#each modes as m (m)}<option value={m}>{m}: {modeAbout[m]}</option>{/each}
            </select>
          </label>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Name (optional)</span>
            <input class="d-input w-full" bind:value={name} placeholder="made from the kind's name" />
          </label>
          <div class="flex items-end">
            <button class="d-btn d-btn-primary" type="submit" disabled={!!busy || !chosen || waitingForSeed || (!!preset && !canSeed)}>{busy === "spawn" ? "Starting…" : "Start"}</button>
          </div>
        </form>
      {/if}
    </div>
  </details>
</section>
