<script lang="ts">
  import ProfileLabel from "../components/ProfileLabel.svelte";
  import TagChip from "../components/TagChip.svelte";
  import { tagRules } from "../lib/tagrules";
  import { answerers, defaultKey, defaultsByKey, how, type Answerer } from "../lib/answering";
  import { onDestroy, onMount } from "svelte";
  import {
    channelConfig,
    putChannel,
    claimChannel,
    deleteChannel,
    restartNode,
    node,
    channelDefaults,
    bindings,
    setDefault,
    clearDefault,
    rejected as loadRejected,
    people as loadPeople,
    bundles,
    fences,
    type Agent,
    type Bundle,
    type Fence,
    type ChannelConfig,
    type ChannelConfigList,
    type ChannelConfigEntry,
    type Rejected,
  } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  // the tab shown
  let tab = $state<"conversations" | "away" | "connections">("conversations");
  let list = $state<ChannelConfigList | null>(null);
  let error = $state("");
  let notice = $state("");
  let busy = $state(false);
  let restarting = $state(false);

  // The form: shown to add a channel, or to change one pao manages.
  let editing = $state<"" | "new" | string>("");
  let id = $state(0);
  let name = $state("");
  let provider = $state("");
  let owner = $state("");
  // the channel's one conversation: the owner's private one, a group, or a topic of a group
  let convWay = $state<"private" | "group">("private");
  let groupId = $state("");
  let groupName = $state("");
  let topicId = $state("");
  // where the channel is when the form opens; moving it, or a new one, needs its owner's claim
  let was = $state("");
  // the settings a claim token was given for, the token, and until when it can be posted
  let claimFor = $state("");
  let token = $state("");
  let expires = $state("");
  // the check for the claimed channel, while a token waits
  let watch: ReturnType<typeof setInterval> | undefined;

  // the default agents by where they are stored, the agents that answer each
  // conversation by channel name, the agents that could, and the messages each
  // turned away
  let mirrors: Record<string, string> = $state({});
  let defaults: Record<string, string> = $state({});
  let answering: Record<string, Answerer[]> = $state({});
  let agents: Agent[] = $state([]);
  let turnedAway: Rejected[] = $state([]);
  // the people pao knows: a conversation whose owner is not one acts on nothing
  let known: string[] | null = $state(null);

  async function load() {
    try {
      const [l, ds, bs, info, rj, ps] = await Promise.all([channelConfig(), channelDefaults(), bindings().catch(() => ({ bindings: [] })), node(), loadRejected(), loadPeople()]);
      known = ps.map((p) => p.name);
      list = l;
      defaults = defaultsByKey(ds.defaults);
      mirrors = defaultsByKey(ds.defaults.filter((d) => d.mirror));
      answering = answerers(l.channels, bs.bindings, defaults);
      agents = info.agents;
      turnedAway = rj;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the conversations.";
    }
    // the chips' deny and ask marks; the page works without them
    try {
      const [bs, fs] = await Promise.all([bundles(), fences()]);
      marks = new Map(bs.map((b) => [b.name, tagRules(b, fs)]));
    } catch (err) {
      onLost(err);
    }
  }

  const awayFrom = (name: string) => turnedAway.filter((r) => r.channel === name);
  const awayTotal = $derived(turnedAway.reduce((n, r) => n + r.count, 0));
  let marks: Map<string, { deny: boolean; ask: boolean }> = $state.raw(new Map());
  const isGroup = (c: ChannelConfig) => c.target !== "private";
  // the default agent that answers a conversation, set on its group or on the channel
  const defaultOf = (c: ChannelConfig) => defaults[defaultKey(c, defaults)] ?? "";

  // answer sets the agent that answers a conversation, or clears it, where its
  // default is kept: on its group when the group has its own, else on the channel.
  async function answer(c: ChannelConfigEntry, agent: string) {
    busy = true;
    error = "";
    notice = "";
    const key = defaultKey(c, defaults);
    try {
      if (agent) {
        const r = await setDefault(key, agent, true);
        notice = `${agent} now answers and mirrors output in ${c.name}${r.previous && r.previous !== agent ? ` instead of ${r.previous}` : ""}${r.left ? `, and no longer answers ${r.left}` : ""}.`;
      } else {
        await clearDefault(key);
        notice = `No agent answers ${c.name} now.`;
      }
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not change who answers.";
    } finally {
      busy = false;
      await load();
    }
  }

  onMount(load);

  function openNew() {
    if (!list) return;
    editing = "new";
    // pao gives a new channel an id never used before
    id = 0;
    name = "";
    provider = list.providers[0]?.name ?? "";
    owner = "";
    convWay = "private";
    groupId = groupName = topicId = "";
    stopWatch();
    was = claimFor = token = expires = "";
    error = "";
    notice = "";
  }

  function openEdit(c: ChannelConfigEntry) {
    editing = c.name;
    id = c.id;
    name = c.name;
    provider = c.provider;
    owner = c.owner ?? "";
    convWay = c.target && c.target !== "private" ? "group" : "private";
    const [gid, tid] = convWay === "group" ? c.target.split("/") : ["", ""];
    groupId = gid ?? "";
    topicId = tid ?? "";
    groupName = c.groups?.find((g) => g.id === groupId)?.name ?? "";
    was = whereOf(c);
    stopWatch();
    claimFor = token = expires = "";
    error = "";
    notice = "";
  }

  const whereOf = (c: ChannelConfig) => [c.name, c.provider, c.owner, c.target].join("\u0000");

  function current(): ChannelConfig {
    return {
      id,
      name: name.trim(),
      provider,
      owner: owner.trim(),
      target: convWay === "private" ? "private" : groupId.trim() + (topicId.trim() ? "/" + topicId.trim() : ""),
      // a group's named topics are kept by pao; the form leaves them out
      groups: convWay === "private" ? [] : [{ id: groupId.trim(), name: groupName.trim(), members: "operators" }],
    };
  }

  // a new channel, or one put elsewhere, is defined by its owner's claim, posted there
  const needsClaim = $derived(editing !== "" && whereOf(current()) !== was);
  // a new group or topic may be left open: the first person registered with the bot to claim it owns it
  const openClaim = $derived(was === "" && convWay === "group" && owner.trim() === "");
  // a token given for what the form no longer says is no use
  const claimFits = $derived(claimFor !== "" && claimFor === whereOf(current()));

  function stopWatch() {
    if (watch !== undefined) clearInterval(watch);
    watch = undefined;
  }
  onDestroy(stopWatch);

  async function getToken() {
    const c = current();
    busy = true;
    error = "";
    notice = "";
    try {
      const r = await claimChannel(c);
      claimFor = whereOf(c);
      token = r.token;
      const until = new Date(r.expires);
      // the channel as it was when the token was given: only a change from it is the claim
      const had = list?.channels.find((x) => x.name === c.name);
      const before = had ? whereOf(had) : "";
      expires = until.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
      stopWatch();
      // the channel is written when the owner posts the token; look for it until the token expires
      watch = setInterval(async () => {
        if (Date.now() > until.getTime()) {
          stopWatch();
          return;
        }
        try {
          const l = await channelConfig();
          const got = l.channels.find((x) => x.name === c.name);
          const claimed = c.owner === "" ? got?.provider === c.provider && got?.target === c.target : got !== undefined && whereOf(got) === claimFor;
          if (got && claimed && before !== claimFor) {
            stopWatch();
            list = l;
            editing = "";
            notice = `${c.name} was claimed by ${got.owner} and saved in ${l.managed_file}. It applies when pao next starts.`;
            await load();
          }
        } catch (err) {
          onLost(err);
        }
      }, 2000);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not get a claim token.";
    } finally {
      busy = false;
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (needsClaim) return;
    const c = current();
    busy = true;
    error = "";
    try {
      await putChannel(c);
      notice = `${c.name} saved in ${list?.managed_file}. It applies when pao next starts.`;
      editing = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not save the channel.";
    } finally {
      busy = false;
      await load();
    }
  }

  async function remove(c: ChannelConfigEntry) {
    if (!confirm(`Remove channel ${c.name}? It stops when pao next starts.`)) return;
    busy = true;
    error = "";
    try {
      await deleteChannel(c.name);
      notice = `${c.name} removed. It stops when pao next starts.`;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not remove the channel.";
    } finally {
      busy = false;
      await load();
    }
  }

  async function restart() {
    if (!confirm("Restart pao now? Its agents keep running. You will sign in again.")) return;
    try {
      await restartNode();
      restarting = true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not restart pao.";
    }
  }

  // placeOf is where a claim is posted, as the owner finds it
  function placeOf(c: ChannelConfig): string {
    if (!c.target || c.target === "private") return "their private chat with the bot";
    const [gid, tid] = c.target.split("/");
    const g = c.groups?.find((x) => x.id === gid)?.name || gid;
    return tid ? `topic ${tid} of the group ${g}` : `the group ${g}`;
  }

  function convLabel(c: ChannelConfig): string {
    if (!c.target || !c.owner) return "the conversation";
    if (c.target === "private") return `${c.owner}, privately`;
    const [gid, tid] = c.target.split("/");
    const g = c.groups?.find((x) => x.id === gid)?.name ?? gid;
    return tid ? `${c.owner} in ${g}, topic ${tid}` : `${c.owner} in ${g}`;
  }

  // whereText is the one conversation a channel is, as a sentence.
  function whereText(c: ChannelConfig): string {
    const on = c.provider ? ` on ${c.provider}` : "";
    if (!c.target) return "Not set";
    if (c.target === "private") return `A private chat with ${c.owner}${on}`;
    const [gid, tid] = c.target.split("/");
    const g = c.groups?.find((x) => x.id === gid)?.name ?? gid;
    return tid ? `Topic ${tid} of the group ${g}${on}` : `The group ${g}${on}`;
  }

  const when = (iso: string) => new Date(iso).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
</script>

<section class="flex flex-col gap-4">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Conversations</h1>
      <p class="mt-1 text-sm opacity-70">Each belongs to one person. Anyone else is turned away.</p>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <div role="tablist" class="d-tabs d-tabs-box d-tabs-sm">
        <button role="tab" class={["d-tab", tab === "conversations" && "d-tab-active"]} aria-selected={tab === "conversations"} onclick={() => (tab = "conversations")}>Conversations <span class="ms-1 opacity-60">{list?.channels.length ?? 0}</span></button>
        <button role="tab" class={["d-tab", tab === "away" && "d-tab-active"]} aria-selected={tab === "away"} onclick={() => (tab = "away")}>Turned away <span class="ms-1 opacity-60">{awayTotal}</span></button>
        <button role="tab" class={["d-tab", tab === "connections" && "d-tab-active"]} aria-selected={tab === "connections"} onclick={() => (tab = "connections")}>Connections <span class="ms-1 opacity-60">{list?.providers.length ?? 0}</span></button>
      </div>
    </div>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}
  {#if restarting}
    <div class="d-alert d-alert-info d-alert-soft" role="status">pao is restarting. <a class="d-link" href="/ui/">Sign in again</a> in a moment.</div>
  {:else if list?.restart_needed}
    <div class="d-alert d-alert-warning d-alert-soft flex flex-wrap items-center justify-between gap-2">
      <span>Some changes apply when pao next starts.</span>
      <button class="d-btn d-btn-sm" onclick={restart}>Restart pao now</button>
    </div>
  {/if}

  {#if !list}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else if tab === "conversations"}
    {#if !list.managed_file}
      <p class="text-sm opacity-70">Set in <code>pao.yaml</code>, which has <code>managed: none</code>. To add them here, remove that line and restart pao.</p>
    {:else if !editing}
      <div><button class="d-btn d-btn-primary d-btn-sm" onclick={openNew}>Add a conversation</button></div>
    {/if}
    {#if editing}
      <form class="d-card d-card-border bg-base-100" onsubmit={save}>
        <div class="d-card-body gap-3 p-5">
          <h2 class="d-card-title text-base">{editing === "new" ? "Add a conversation" : `Change ${editing}`}</h2>
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Name</span>
              <input class="d-input w-full" bind:value={name} required disabled={editing !== "new"} placeholder="lowercase letters, digits, - or _" />
              {#if editing !== "new"}<span class="text-xs opacity-60">Its id {id} never changes.</span>{/if}
            </label>
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Carried on</span>
              <select class="d-select w-full" bind:value={provider} required>
                {#each list.providers as p (p.name)}<option value={p.name}>{p.name} ({p.kind})</option>{/each}
              </select>
            </label>
            <label class="d-fieldset p-0 sm:col-span-2">
              <span class="d-fieldset-legend">Belongs to</span>
              <input class="d-input w-full" bind:value={owner} required={!(was === "" && convWay === "group")} placeholder={was === "" && convWay === "group" ? "the person it belongs to, or empty for whoever claims it" : "the person it belongs to"} autocomplete="off" />
            </label>
          </div>
          <fieldset class="d-fieldset rounded-box border border-base-300 p-3">
            <legend class="d-fieldset-legend px-1">Where</legend>
            <label class="flex cursor-pointer items-center gap-2"><input class="d-radio d-radio-sm" type="radio" bind:group={convWay} value="private" /> A private chat with the person</label>
            <label class="flex cursor-pointer items-center gap-2"><input class="d-radio d-radio-sm" type="radio" bind:group={convWay} value="group" /> A group, or a topic of a group</label>
            {#if convWay === "group"}
              <div class="grid gap-2 sm:grid-cols-3">
                <input class="d-input d-input-sm" aria-label="Group id" bind:value={groupId} placeholder="group id" required />
                <input class="d-input d-input-sm" aria-label="Group name" bind:value={groupName} placeholder="name" required />
                <input class="d-input d-input-sm" aria-label="Topic id" bind:value={topicId} placeholder="topic id (optional)" />
              </div>
            {/if}
          </fieldset>

          {#if needsClaim}
            <div class="rounded-box flex flex-col gap-2 bg-base-200 p-3 text-sm">
              {#if openClaim}
                <p>It is left open: the first person registered with the bot to post a one-time token in {placeOf(current())} owns it. Only someone you invited and who registered can claim it.</p>
              {:else}
                <p>{owner.trim() || "The person"} claims it by posting a one-time token in {placeOf(current())}, which shows the chat is theirs. They need to be registered with the bot first.</p>
              {/if}
              {#if claimFits}
                <p>Have {openClaim ? "the person who will own it" : owner.trim()} post this in {placeOf(current())} by {expires}:</p>
                <code class="rounded-box wrap-any select-all bg-base-100 px-3 py-2 font-mono">/claim {token}</code>
                {#if convWay === "group"}<p class="text-xs opacity-70">In a group where the bot sees only commands addressed to it, add its name: <code>/claim@yourbot {token}</code>.</p>{/if}
                <p class="flex items-center gap-2 opacity-70" role="status"><span class="d-loading d-loading-dots d-loading-xs"></span> Waiting for the claim. It works once.</p>
                <div class="flex flex-wrap gap-2">
                  <button type="button" class="d-btn d-btn-sm d-btn-ghost" disabled={busy} onclick={getToken}>Get another</button>
                  <button class="d-btn d-btn-sm d-btn-ghost" type="button" onclick={() => { stopWatch(); editing = ""; }}>Cancel</button>
                </div>
              {:else}
                <div class="flex flex-wrap gap-2">
                  <button type="button" class="d-btn d-btn-sm d-btn-primary" disabled={busy || !name.trim() || !provider || (!owner.trim() && !openClaim)} onclick={getToken}>
                    {busy ? "Getting…" : claimFor ? "Get a token for these settings" : "Get a claim token"}
                  </button>
                  <button class="d-btn d-btn-sm d-btn-ghost" type="button" onclick={() => { stopWatch(); editing = ""; }}>Cancel</button>
                </div>
              {/if}
            </div>
          {:else}
            <div class="flex gap-2">
              <button class="d-btn d-btn-primary" type="submit" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
              <button class="d-btn d-btn-ghost" type="button" onclick={() => (editing = "")}>Cancel</button>
            </div>
          {/if}
          <p class="text-xs opacity-60">Saved in <code>{list.managed_file}</code>. It applies when pao next starts.</p>
        </div>
      </form>
    {/if}
    {#if list.channels.length === 0}
      <p class="text-sm opacity-70">No conversations yet.</p>
    {:else}
      <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {#each list.channels as c (c.name)}
          {@const away = awayFrom(c.name)}
          {@const unknown = known && !known.includes(c.owner)}
          {@const answeredBy = defaultOf(c)}
          {@const answerer = agents.find((a) => a.name === answeredBy)}
          {@const bound = (answering[c.name] ?? []).filter((a) => a.bound)}
          <li class="d-card d-card-border bg-base-100 shadow-xs">
            <div class="d-card-body gap-2.5 p-4">
              <div class="flex items-center justify-between gap-2">
                <h2 class="wrap-any min-w-0 text-base font-semibold">{c.name}</h2>
                <div class="flex shrink-0 flex-wrap items-center justify-end gap-1">
                  <span class="d-badge d-badge-sm d-badge-ghost">{isGroup(c) ? "group" : "private"}</span>
                  {#if !c.applied}<span class="d-badge d-badge-sm d-badge-warning" title="It starts when pao next starts">on restart</span>{/if}
                  {#if away.length}<span class="d-badge d-badge-sm d-badge-error d-badge-soft" title="Messages turned away here">{away.reduce((n, r) => n + r.count, 0)} turned away</span>{/if}
                </div>
              </div>
              <div class="flex flex-wrap items-center gap-2 text-sm">
                <span class="opacity-60">owner</span>
                <span class="font-medium">{c.owner}</span>
                {#if unknown}<a class="d-badge d-badge-sm d-badge-warning" href="#/access" title={`pao does not know ${c.owner} yet, so it acts on nothing here until they are added under People`}>unknown — add under People</a>{/if}
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <span class="text-sm opacity-60">answered by</span>
                <select
                  class="d-select d-select-xs w-auto"
                  aria-label={`Agent that answers ${c.name}`}
                  value={answeredBy}
                  disabled={busy || !c.applied}
                  onchange={(e) => answer(c, (e.currentTarget as HTMLSelectElement).value)}
                >
                  <option value="">no agent</option>
                  {#each agents as a (a.name)}<option value={a.name}>{a.name}</option>{/each}
                  {#if answeredBy && !agents.some((a) => a.name === answeredBy)}<option value={answeredBy}>{answeredBy}</option>{/if}
                </select>
                {#if answeredBy}
                  {#if mirrors[defaultKey(c, defaults)] === answeredBy}
                    <span class="d-badge d-badge-sm d-badge-info d-badge-soft">output mirrored</span>
                  {:else}
                    <button class="d-btn d-btn-xs" disabled={busy || !c.applied} onclick={() => answer(c, answeredBy)}>Mirror output here</button>
                  {/if}
                {/if}
                <ProfileLabel profile={answerer?.profile} />
                {#each answerer?.tags ?? [] as t (t)}<TagChip name={t} deny={marks.get(t)?.deny} ask={marks.get(t)?.ask} />{/each}
              </div>
              {#if bound.length}
                <div class="flex flex-wrap items-center gap-2 text-sm">
                  <span class="opacity-60">replies bound here</span>
                  {#each bound as a (a.agent)}<a class="d-badge d-badge-sm d-badge-info d-badge-soft" href="#/bindings" title={`${a.agent}: ${how(a)}`}>{a.agent}</a>{/each}
                </div>
              {/if}
              <details class="d-collapse d-collapse-arrow border border-base-300">
                <summary class="d-collapse-title min-h-0 py-2 text-xs opacity-80">details</summary>
                <div class="d-collapse-content flex flex-col gap-2 text-sm">
                  <div class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
                    <span class="opacity-70">Where</span><span class="wrap-any">{whereText(c)}</span>
                    <span class="opacity-70">Message</span><span>{answeredBy ? `goes to ${answeredBy} unless it names another` : "must name the agent it is for"}</span>
                    {#if defaultKey(c, defaults) !== c.name}<span class="opacity-70">Default</span><span class="wrap-any">set on {defaultKey(c, defaults).slice("group:".length)}</span>{/if}
                    <span class="opacity-70">Set in</span><span class="wrap-any">{c.managed ? list.managed_file : "pao.yaml"}</span>
                  </div>
                  {#if away.length}
                    <div>
                      <div class="text-xs font-semibold opacity-70">Turned away</div>
                      {#each away as r, i (i)}<div class="wrap-any"><span class="font-medium">{r.name || r.sender}</span>{#if r.name}<span class="opacity-60"> ({r.sender})</span>{/if} <span class="text-xs opacity-60">{r.count}× · {r.reason}</span></div>{/each}
                    </div>
                  {/if}
                </div>
              </details>
              {#if c.managed}
                <div class="flex items-center gap-1">
                  <button class="d-btn d-btn-xs d-btn-ghost" disabled={busy} onclick={() => openEdit(c)}>Edit</button>
                  <button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={busy} onclick={() => remove(c)}>Remove</button>
                </div>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {/if}
  {:else if tab === "away"}
    {#if turnedAway.length === 0}
      <p class="text-sm opacity-70">Nothing turned away.</p>
    {:else}
      <ul class="flex flex-col gap-1.5">
        {#each turnedAway as r, i (i)}
          <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 bg-base-100 px-3 py-2 text-sm">
            <span class="wrap-any font-medium">{r.name || r.sender}</span>
            {#if r.name}<span class="wrap-any text-xs opacity-60">{r.sender}</span>{/if}
            <span class="d-badge d-badge-sm d-badge-ghost">{r.channel}{list.channels.some((c) => c.name === r.channel) ? "" : " · no conversation"}</span>
            <span class="text-xs opacity-60">{r.count}× · last {when(r.last)}</span>
            <span class="w-full text-xs opacity-70">{r.reason}</span>
          </li>
        {/each}
      </ul>
      <a class="d-link text-xs" href="#/rejected">See what they wrote</a>
    {/if}
  {:else}
    {#if list.providers.length === 0}
      <p class="text-sm opacity-70">None yet. Add one in <code>pao.yaml</code>.</p>
    {:else}
      <ul class="flex flex-col gap-1.5">
        {#each list.providers as p (p.name)}
          <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 bg-base-100 px-3 py-2 text-sm">
            <span class="font-medium">{p.name}</span>
            <span class="text-xs opacity-60">{p.kind}</span>
            <span class={["d-badge d-badge-sm", p.credential.resolves ? "d-badge-success" : "d-badge-warning"]}>{p.credential.resolves ? "credential ok" : "credential missing"}</span>
            <span class="wrap-any text-xs opacity-60">{p.channels?.length ? p.channels.join(", ") : "no conversation"}</span>
            {#if p.credential.problem}<span class="wrap-any w-full text-xs opacity-70">{p.credential.problem}</span>{/if}
          </li>
        {/each}
      </ul>
      <p class="text-xs opacity-60">Set in <code>pao.yaml</code>. A credential is never shown here.</p>
    {/if}
  {/if}
</section>
