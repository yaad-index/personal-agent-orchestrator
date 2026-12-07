<script lang="ts">
  import { onMount } from "svelte";
  import {
    channelConfig,
    putChannel,
    identifyChannel,
    deleteChannel,
    restartNode,
    node,
    channelDefaults,
    setDefault,
    clearDefault,
    rejected as loadRejected,
    people as loadPeople,
    type Agent,
    type ChannelConfig,
    type ChannelConfigList,
    type ChannelConfigEntry,
    type Rejected,
  } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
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
  // where the channel is when the form opens; moving it, or a new one, needs a code
  let was = $state("");
  // where pao sent the code to, when it did, and until when it can be entered
  let sentFor = $state("");
  let expires = $state("");
  let code = $state("");

  // who answers each conversation, by channel name; the agents that could;
  // and the messages each turned away
  let answers: Record<string, string> = $state({});
  let agents: Agent[] = $state([]);
  let turnedAway: Rejected[] = $state([]);
  // the people pao knows: a conversation whose owner is not one acts on nothing
  let known: string[] | null = $state(null);

  async function load() {
    try {
      const [l, ds, info, rj, ps] = await Promise.all([channelConfig(), channelDefaults(), node(), loadRejected(), loadPeople()]);
      known = ps.map((p) => p.name);
      list = l;
      answers = Object.fromEntries(ds.defaults.map((d) => [d.channel ?? "", d.agent]));
      agents = info.agents;
      turnedAway = rj;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the conversations.";
    }
  }

  const awayFrom = (name: string) => turnedAway.filter((r) => r.channel === name);
  const awayElsewhere = $derived(turnedAway.filter((r) => !list?.channels.some((c) => c.name === r.channel)));

  // answer sets the agent that answers a conversation, or clears it.
  async function answer(c: ChannelConfigEntry, agent: string) {
    busy = true;
    error = "";
    notice = "";
    try {
      if (agent) {
        const r = await setDefault(c.name, agent);
        notice = `${agent} now answers ${c.name}${r.previous ? ` instead of ${r.previous}` : ""}${r.left ? `, and no longer answers ${r.left}` : ""}.`;
      } else {
        await clearDefault(c.name);
        notice = `No agent answers ${c.name} now; a message there must name its agent.`;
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
    was = sentFor = expires = code = "";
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
    sentFor = expires = code = "";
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

  // a new channel, or one put elsewhere, is saved with the code pao sends there
  const needsCode = $derived(editing !== "" && whereOf(current()) !== was);
  // a code sent for where the form no longer says is no use
  const codeFits = $derived(sentFor !== "" && sentFor === whereOf(current()));

  async function sendCode() {
    const c = current();
    busy = true;
    error = "";
    notice = "";
    try {
      const r = await identifyChannel(c);
      sentFor = whereOf(c);
      expires = new Date(r.expires).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
      code = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not send the code.";
    } finally {
      busy = false;
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (needsCode && !codeFits) return;
    const c = current();
    if (needsCode) c.code = code.trim();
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

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Conversations</h1>
      <p class="mt-1 max-w-2xl opacity-70">
        Each conversation belongs to one person, and is one chat: private, or a group. pao acts only on what its owner writes there; anyone else is
        turned away and noted below. This page and the command line reach every agent, always.
      </p>
    </div>
    {#if list?.managed_file && !editing}<button class="d-btn d-btn-primary d-btn-sm" onclick={openNew}>Add a conversation</button>{/if}
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}
  {#if restarting}
    <div class="d-alert d-alert-info d-alert-soft" role="status">pao is restarting. <a class="d-link" href="/ui/">Sign in again</a> in a moment.</div>
  {:else if list?.restart_needed}
    <div class="d-alert d-alert-warning d-alert-soft flex flex-wrap justify-between gap-2">
      <span>Some changes here apply when pao next starts.</span>
      <button class="d-btn d-btn-sm" onclick={restart}>Restart pao now</button>
    </div>
  {/if}

  {#if !list}
    <div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
  {:else}
    {#if !list.managed_file}
      <p class="text-sm opacity-70">
        Conversations are set in <code>pao.yaml</code> on this node. To add them here, add <code>managed: managed.yaml</code> to <code>pao.yaml</code> and
        start pao's service again.
      </p>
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
              <input class="d-input w-full" bind:value={owner} required placeholder="the person it belongs to" autocomplete="off" />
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

          {#if needsCode}
            <div class="rounded-box flex flex-col gap-2 bg-base-200 p-3 text-sm">
              <p>
                Before it is saved, pao sends a one-time code to {convLabel(current())}. Entering it here shows the chat is theirs. For a private chat, the
                person must have registered with the bot first.
              </p>
              {#if codeFits}
                <p class="text-success" role="status">Code sent. It works once, until {expires}.</p>
                <div class="flex flex-wrap gap-2">
                  <input class="d-input d-input-sm" aria-label="Code" bind:value={code} required autocomplete="one-time-code" placeholder="XXXX-XXXX" />
                  <button type="button" class="d-btn d-btn-sm d-btn-ghost" disabled={busy} onclick={sendCode}>Send another</button>
                </div>
              {:else}
                <div>
                  <button type="button" class="d-btn d-btn-sm" disabled={busy || !name.trim() || !provider || !owner.trim()} onclick={sendCode}>
                    {busy ? "Sending…" : sentFor ? "Send a code for these settings" : "Send a code"}
                  </button>
                </div>
              {/if}
            </div>
          {/if}

          <div class="flex gap-2">
            <button class="d-btn d-btn-primary" type="submit" disabled={busy || (needsCode && (!codeFits || !code.trim()))}>{busy ? "Saving…" : "Save"}</button>
            <button class="d-btn d-btn-ghost" type="button" onclick={() => (editing = "")}>Cancel</button>
          </div>
          <p class="text-xs opacity-60">Saved in <code>{list.managed_file}</code>. It applies when pao next starts.</p>
        </div>
      </form>
    {/if}
    {#if list.channels.length === 0}
      <div class="d-card d-card-border bg-base-100"><div class="d-card-body opacity-70">No conversations yet.</div></div>
    {:else}
      <ul class="grid gap-4 lg:grid-cols-2">
        {#each list.channels as c (c.name)}
          {@const away = awayFrom(c.name)}
          <li class="d-card d-card-border bg-base-100 shadow-xs">
            <div class="d-card-body gap-3 p-5">
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0">
                  <h2 class="d-card-title wrap-any text-lg">{c.name}</h2>
                  {#if !c.applied}<span class="d-badge d-badge-sm d-badge-warning mt-1">Starts when pao next starts</span>{/if}
                </div>
                {#if c.managed}
                  <div class="flex gap-1">
                    <button class="d-btn d-btn-sm d-btn-ghost" disabled={busy} onclick={() => openEdit(c)}>Change</button>
                    <button class="d-btn d-btn-sm d-btn-ghost text-error" disabled={busy} onclick={() => remove(c)}>Remove</button>
                  </div>
                {/if}
              </div>
              <dl class="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2 text-sm">
                <dt class="opacity-60">Belongs to</dt>
                <dd class="wrap-any">
                  <span class="font-medium">{c.owner}</span>
                  {#if known && !known.includes(c.owner)}
                    <div class="mt-1 rounded-field border-l-4 border-warning bg-warning/15 px-2 py-1 text-xs">
                      pao does not know {c.owner} yet, so it acts on nothing here until they are added in <a class="d-link" href="#/access">People and access</a>.
                    </div>
                  {/if}
                </dd>
                <dt class="opacity-60">Where</dt>
                <dd class="wrap-any">{whereText(c)}</dd>
                <dt class="self-center opacity-60">Answered by</dt>
                <dd>
                  <select
                    class="d-select d-select-sm w-full max-w-xs"
                    aria-label={`Agent that answers ${c.name}`}
                    value={answers[c.name] ?? ""}
                    disabled={busy}
                    onchange={(e) => answer(c, (e.currentTarget as HTMLSelectElement).value)}
                  >
                    <option value="">No agent</option>
                    {#each agents as a (a.name)}<option value={a.name}>{a.name}</option>{/each}
                    {#if answers[c.name] && !agents.some((a) => a.name === answers[c.name])}<option value={answers[c.name]}>{answers[c.name]}</option>{/if}
                  </select>
                  <p class="mt-1 text-xs opacity-60">
                    {answers[c.name] ? "A message here goes to this agent, unless it names another." : "A message here must name the agent it is for."}
                  </p>
                </dd>
              </dl>
              {#if !c.managed}<p class="text-xs opacity-60">Set in <code>pao.yaml</code>; changed there.</p>{/if}
              {#if away.length}
                <details class="rounded-box bg-base-200 px-3 py-2 text-sm">
                  <summary class="cursor-pointer">
                    Turned away: {away.reduce((n, r) => n + r.count, 0)} message{away.reduce((n, r) => n + r.count, 0) === 1 ? "" : "s"} from {away.length}
                    sender{away.length === 1 ? "" : "s"}
                  </summary>
                  <ul class="mt-2 flex flex-col gap-2">
                    {#each away as r, i (i)}
                      <li>
                        <span class="wrap-any font-medium">{r.name || r.sender}</span>
                        {#if r.name}<span class="wrap-any opacity-60"> ({r.sender})</span>{/if}
                        <div class="opacity-70">{r.reason} · {r.count}× · last {when(r.last)}</div>
                      </li>
                    {/each}
                  </ul>
                  <a class="d-link mt-2 inline-block text-xs" href="#/rejected">See what they wrote</a>
                </details>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {/if}

    {#if awayElsewhere.length}
      <div class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-2 p-5 text-sm">
          <h2 class="d-card-title text-base">Turned away elsewhere</h2>
          <p class="opacity-70">Messages that came in where no conversation listed here is.</p>
          <ul class="flex flex-col gap-2">
            {#each awayElsewhere as r, i (i)}
              <li><span class="wrap-any font-medium">{r.name || r.sender}</span> on {r.channel}<div class="opacity-70">{r.reason} · {r.count}× · last {when(r.last)}</div></li>
            {/each}
          </ul>
          <a class="d-link text-xs" href="#/rejected">See what they wrote</a>
        </div>
      </div>
    {/if}


    <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
      <summary class="d-collapse-title font-medium">Connections ({list.providers.length})</summary>
      <div class="d-collapse-content text-sm">
        <p class="opacity-70">
          A connection is a chat platform pao reaches, set in <code>pao.yaml</code> only. Its credential is never shown or taken here; this says only
          whether pao can read it.
        </p>
        {#if list.providers.length === 0}
          <p class="mt-2 opacity-70">None yet. Add one in <code>pao.yaml</code> to add a conversation.</p>
        {:else}
          <ul class="mt-2 flex flex-col gap-2">
            {#each list.providers as p (p.name)}
              <li class="flex flex-wrap items-center gap-2">
                <span class="font-medium">{p.name}</span>
                <span class="opacity-60">{p.kind}</span>
                <span class="d-badge d-badge-sm" class:d-badge-success={p.credential.resolves} class:d-badge-warning={!p.credential.resolves}>
                  {p.credential.resolves ? "Credential readable" : "Credential missing"}
                </span>
                {#if p.credential.problem}<span class="wrap-any text-xs opacity-70">{p.credential.problem}</span>{/if}
                <span class="w-full text-xs opacity-60">{p.channels?.length ? "Carries " + p.channels.join(", ") : "Carries no conversation yet"}</span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </details>
  {/if}
</section>
