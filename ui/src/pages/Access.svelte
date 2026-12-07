<script lang="ts">
  import { onMount } from "svelte";
  import TagPicker from "../components/TagPicker.svelte";
  import FenceLine from "../components/FenceLine.svelte";
  import { toolOf, denyText } from "../lib/capabilities";
  import {
    node,
    tags as loadTags,
    bundles,
    channelConfig,
    people,
    addPerson,
    removePerson,
    setOperator,
    setPermission,
    changePersonTags,
    setPersonSkills,
    senderBindings,
    bindSender,
    revokeSender,
    invitations,
    invite,
    revokeInvitation,
    grants,
    addGrant,
    revokeGrant,
    fences,
    type Fence,
    type Agent,
    type ChannelConfigEntry,
    type Grant,
    type Invitation,
    type Person,
    type SenderBinding,
  } from "../lib/api";
  import { tagDiff } from "../lib/tags";

  let { onLost }: { onLost: (err: unknown) => void } = $props();

  let persons: Person[] = $state([]);
  let senders: SenderBinding[] = $state([]);
  let invites: Invitation[] = $state([]);
  let grantList: Grant[] = $state([]);
  let agents: Agent[] = $state([]);
  let chans: ChannelConfigEntry[] = $state([]);
  let providers: string[] = $state([]);
  let tagNames: string[] = $state([]);
  let toolNames: string[] = $state([]);
  let rules: Fence[] = $state.raw([]);
  // each exec tag's refused commands, with the hosts it names
  let execDenies: { tag: string; hosts: string[]; deny: string[] }[] = $state.raw([]);
  let loaded = $state(false);
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  // shown once, right after an invitation is issued
  let issued: Invitation | null = $state(null);

  // the person being edited, and the edits not yet saved
  let editing = $state("");
  let draftTags: string[] = $state([]);
  let draftPermission = $state("");
  let draftSkills = $state("");

  // the new person, sender, invitation and grant
  let newName = $state("");
  let sProvider = $state("");
  let sSender = $state("");
  let sPerson = $state("");
  let iPerson = $state("");
  let iHours = $state("");
  let gSubject = $state("operator");
  let gKind = $state("agent");
  let gBy = $state("tag");
  let gValue = $state("");

  const current = $derived(persons.find((p) => p.name === editing));
  // A permission channel is one of the person's own channels, as pao runs them.
  const ownChannels = $derived(chans.filter((c) => c.owner === editing && c.applied).map((c) => c.name));

  async function load() {
    try {
      const [ps, ss, is, gs, info, ts] = await Promise.all([people(), senderBindings(), invitations(), grants(), node(), loadTags()]);
      persons = ps;
      senders = ss;
      invites = is;
      grantList = gs.grants;
      agents = info.agents;
      tagNames = ts.map((t) => t.name);
      loaded = true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load access.";
      return;
    }
    // What the forms offer comes from views that may be missing; a form still
    // takes a typed value without them.
    try {
      const cc = await channelConfig();
      chans = cc.channels;
      providers = cc.providers.map((p) => p.name);
    } catch (err) {
      onLost(err);
    }
    try {
      const bs = await bundles();
      toolNames = [...new Set(bs.flatMap((b) => b.tools))].sort();
      execDenies = bs.filter((b) => b.exec && b.exec.deny.length).map((b) => ({ tag: b.name, hosts: b.exec!.hosts, deny: b.exec!.deny.map(denyText) }));
    } catch (err) {
      onLost(err);
    }
    try {
      rules = await fences();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the rules.";
    }
    if (!sProvider && providers.length) sProvider = providers[0];
    if (!sPerson && persons.length) sPerson = persons[0].name;
    if (!iPerson && persons.length) iPerson = persons[0].name;
  }

  onMount(load);

  async function run(what: () => Promise<string>) {
    busy = true;
    error = "";
    notice = "";
    try {
      notice = await what();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "That did not work.";
    } finally {
      busy = false;
      await load();
    }
  }

  function edit(p: Person) {
    if (editing === p.name) {
      editing = "";
      return;
    }
    editing = p.name;
    draftTags = [...(p.tags ?? [])];
    draftPermission = p.permission ?? "";
    draftSkills = p.skills ?? "";
  }

  function add(e: SubmitEvent) {
    e.preventDefault();
    const name = newName.trim();
    run(async () => {
      await addPerson(name);
      newName = "";
      return `${name} is added. Add a chat account for them, or invite them, so pao knows their messages.`;
    });
  }

  function remove(p: Person) {
    if (!confirm(`Remove ${p.name}? Their chat accounts go with them.`)) return;
    run(async () => {
      await removePerson(p.name);
      if (editing === p.name) editing = "";
      return `${p.name} is removed.`;
    });
  }

  function toggleOperator(p: Person) {
    const on = !p.operator;
    const ask = on
      ? `Let ${p.name} act as the operator? Their messages will be able to do anything the operator can.`
      : `Stop ${p.name} acting as the operator?`;
    if (!confirm(ask)) return;
    run(async () => {
      await setOperator(p.name, on);
      return on ? `${p.name} now acts as the operator.` : `${p.name} no longer acts as the operator.`;
    });
  }

  function savePermission(p: Person) {
    run(async () => {
      await setPermission(p.name, draftPermission);
      return draftPermission ? `pao asks ${p.name}'s questions in ${draftPermission}.` : `pao asks ${p.name}'s questions in their private conversation.`;
    });
  }

  function saveTags(p: Person) {
    const { add, remove } = tagDiff(p.tags ?? [], draftTags);
    if (!add.length && !remove.length) {
      notice = "No change to save.";
      return;
    }
    run(async () => {
      const out = await changePersonTags(p.name, add, remove);
      draftTags = [...out.tags];
      return out.tags.length ? `${p.name} can now give ${out.tags.join(", ")}.` : `${p.name} can give no tags now.`;
    });
  }

  function saveSkills(p: Person) {
    const dir = draftSkills.trim();
    run(async () => {
      await setPersonSkills(p.name, dir);
      return dir ? `${p.name}'s own skills come from ${dir}.` : `${p.name} has no skills source of their own.`;
    });
  }

  function bind(e: SubmitEvent) {
    e.preventDefault();
    const b = { channel: sProvider.trim(), sender: sSender.trim(), subject: sPerson };
    run(async () => {
      await bindSender(b);
      sSender = "";
      return `${b.sender} on ${b.channel} is now ${b.subject}'s.`;
    });
  }

  function unbindSender(b: SenderBinding) {
    if (!confirm(`Stop treating ${b.sender} on ${b.channel} as ${b.subject}?`)) return;
    run(async () => {
      await revokeSender(b);
      return `${b.sender} on ${b.channel} is no longer ${b.subject}'s.`;
    });
  }

  function issue(e: SubmitEvent) {
    e.preventDefault();
    const hours = Number(iHours.trim() || "0");
    if (!Number.isFinite(hours) || hours < 0) {
      error = "Valid for: a number of hours, or empty for the node's default.";
      return;
    }
    const who = iPerson;
    run(async () => {
      issued = await invite(who, Math.round(hours * 3600));
      iHours = "";
      return `${who} is invited.`;
    });
  }

  function uninvite(i: Invitation) {
    if (!confirm(`Revoke the invitation for ${i.subject}?`)) return;
    run(async () => {
      await revokeInvitation(i.id);
      if (issued?.id === i.id) issued = null;
      return `The invitation for ${i.subject} is revoked.`;
    });
  }

  function grant(e: SubmitEvent) {
    e.preventDefault();
    const v = gValue.trim();
    const g: Grant = gBy === "tag" ? { subject: gSubject, kind: gKind, tag: v } : { subject: gSubject, kind: gKind, name: v };
    run(async () => {
      const c = await addGrant(g);
      gValue = "";
      return c.changed ? `${whoText(g.subject)} can now ${lower(reachText(g))}.` : `${whoText(g.subject)} could already ${lower(reachText(g))}.`;
    });
  }

  function ungrant(g: Grant) {
    if (!confirm(`Take this away: ${whoText(g.subject)} can ${lower(reachText(g))}?`)) return;
    run(async () => {
      const c = await revokeGrant(g);
      return c.changed ? `${whoText(g.subject)} can no longer ${lower(reachText(g))}.` : `${whoText(g.subject)} could not ${lower(reachText(g))}.`;
    });
  }

  const plural = (kind: string) => (kind === "tool" ? "tools" : "agents");

  // carriers are the agents carrying tag, by name.
  const carriers = (tag: string) => agents.filter((a) => a.tags.includes(tag)).map((a) => a.name);

  // reachText is what a grant lets its subject do, as a sentence.
  function reachText(g: Grant): string {
    if (g.kind === "agent") {
      if (!g.tag) return `Talk to and manage the agent ${g.name}`;
      const who = carriers(g.tag);
      return `Talk to and manage agents tagged ${g.tag}` + (who.length ? `: ${who.join(", ")}` : ", none here yet");
    }
    return g.tag ? `Use tools tagged ${g.tag}` : `Use the tool ${g.name}`;
  }

  const whoText = (subject: string) => (subject === "operator" ? "You" : subject.replace(/^agent:/, ""));
  const lower = (t: string) => t.charAt(0).toLowerCase() + t.slice(1);
  const of = (subject: string) => grantList.filter((g) => g.subject === subject);
  const agentSubjects = $derived([...new Set(grantList.map((g) => g.subject).filter((s) => s.startsWith("agent:")))].sort());
  const sendersOf = (name: string) => senders.filter((b) => b.subject === name);
  const invitesOf = (name: string) => invites.filter((i) => i.subject === name);
  const ownedBy = (name: string) => chans.filter((c) => c.owner === name).map((c) => c.name);
  const operators = $derived(persons.filter((p) => p.operator).map((p) => p.name));
  const key = (g: Grant) => g.subject + g.kind + (g.name ?? "") + "#" + (g.tag ?? "");
  const when = (iso: string) => new Date(iso).toLocaleString();
  const copy = (text: string) => navigator.clipboard?.writeText(text);
</script>

<section class="flex flex-col gap-6">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">People</h1>
    <p class="mt-1 max-w-2xl opacity-70">Who the people are, and who can reach what. Nothing is reached without being given here; and every rule at the foot of the page holds for everyone, you included.</p>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}
  {#if issued?.secret}
    <div class="d-alert d-alert-info d-alert-soft flex flex-wrap items-center justify-between gap-2" role="status">
      <span>
        Invitation code for {issued.subject}, valid until {when(issued.expires)}. It is shown only now: they send <code>/register</code> and this code to the bot.
        <code class="wrap-any block font-semibold">{issued.secret}</code>
      </span>
      <span class="flex gap-1">
        <button class="d-btn d-btn-sm" onclick={() => copy(issued?.secret ?? "")}>Copy</button>
        <button class="d-btn d-btn-sm d-btn-ghost" onclick={() => (issued = null)}>Hide</button>
      </span>
    </div>
  {/if}

  {#if !loaded}
    <div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
  {:else}
    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-lg">You, the operator</h2>
        <p class="text-sm opacity-70">
          At this page and the command line{operators.length ? `, and ${operators.join(" and ")} from their own messages` : ""}. The operator can give any tag, and
          answers every question; what it can reach is below.
        </p>
        {#if of("operator").length === 0}
          <p class="text-sm opacity-70">Nothing given yet.</p>
        {:else}
          <ul class="flex flex-col gap-2">
            {#each of("operator") as g (key(g))}
              <li class="rounded-box flex flex-wrap items-center justify-between gap-2 border border-base-300 px-3 py-2">
                <span class="wrap-any">{reachText(g)}</span>
                <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={busy} onclick={() => ungrant(g)}>Take away</button>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>

    <div class="flex flex-col gap-3">
      <div class="flex flex-wrap items-end justify-between gap-2">
        <h2 class="text-lg font-semibold">People</h2>
        <form class="flex gap-2" onsubmit={add}>
          <input class="d-input d-input-sm" aria-label="New person's name" bind:value={newName} placeholder="name" required />
          <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy || !newName.trim()}>Add a person</button>
        </form>
      </div>
      {#if persons.length === 0}
        <div class="d-card d-card-border bg-base-100"><div class="d-card-body text-sm opacity-70">No people yet. A conversation acts only for a person pao knows.</div></div>
      {:else}
        <ul class="grid gap-4 lg:grid-cols-2">
          {#each persons as p (p.name)}
            {@const own = ownedBy(p.name)}
            <li class="d-card d-card-border bg-base-100 shadow-xs">
              <div class="d-card-body gap-3 p-5">
                <div class="flex flex-wrap items-start justify-between gap-2">
                  <div>
                    <h3 class="d-card-title wrap-any text-lg">{p.name}</h3>
                    {#if p.operator}<span class="d-badge d-badge-warning d-badge-sm mt-1">Acts as the operator</span>{/if}
                  </div>
                  <div class="flex gap-1">
                    <button class="d-btn d-btn-sm d-btn-ghost" disabled={busy} aria-expanded={editing === p.name} onclick={() => edit(p)}>{editing === p.name ? "Close" : "Change"}</button>
                    <button class="d-btn d-btn-sm d-btn-ghost text-error" disabled={busy} onclick={() => remove(p)}>Remove</button>
                  </div>
                </div>
                <ul class="flex flex-col gap-1.5 text-sm">
                  <li>
                    {#if sendersOf(p.name).length}
                      Writes from
                      {#each sendersOf(p.name) as b, i (b.channel + "\u0000" + b.sender)}
                        {i ? ", " : ""}<span class="wrap-any font-medium">{b.sender}</span> on {b.channel}
                        <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={busy} onclick={() => unbindSender(b)} aria-label={`Stop treating ${b.sender} on ${b.channel} as ${p.name}`}>✕</button>
                      {/each}
                    {:else}
                      <span class="opacity-70">No chat account is theirs yet, so pao acts on no message from them.</span>
                    {/if}
                  </li>
                  {#each invitesOf(p.name) as i (i.id)}
                    <li class="opacity-80">
                      Invited, until {when(i.expires)}
                      <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={busy} onclick={() => uninvite(i)}>Revoke</button>
                    </li>
                  {/each}
                  <li>Their questions go to {p.permission ? p.permission : "their private chat"}.</li>
                  <li>
                    {#if (p.tags ?? []).length}
                      Can give agents and tasks: <span class="font-medium">{(p.tags ?? []).join(", ")}</span>
                    {:else}
                      <span class="opacity-70">Can give no tags to agents or tasks.</span>
                    {/if}
                  </li>
                  {#if own.length}<li>Owns the conversation{own.length === 1 ? "" : "s"} {own.join(", ")}.</li>{/if}
                  {#if p.skills}<li>Has their own skills, from <code class="wrap-any">{p.skills}</code>.</li>{/if}
                </ul>
                <div class="flex flex-wrap gap-2">
                  <button class="d-btn d-btn-xs d-btn-outline" disabled={busy} onclick={() => { iPerson = p.name; document.getElementById("i-hours")?.focus(); }}>Invite them</button>
                  <button class="d-btn d-btn-xs d-btn-outline" disabled={busy} onclick={() => { sPerson = p.name; document.getElementById("s-sender")?.focus(); }}>Add a chat account</button>
                </div>

                {#if current && current.name === p.name}
                  <div class="rounded-box flex flex-col gap-4 bg-base-200 p-4 text-sm">
                    <div class="flex flex-col gap-1">
                      <span class="font-medium">Act as the operator</span>
                      <span class="opacity-70">They can then do anything the operator can, from their own messages.</span>
                      <div><button class="d-btn d-btn-sm" disabled={busy} onclick={() => toggleOperator(current)}>{current.operator ? "Stop it" : "Let them"}</button></div>
                    </div>
                    <label class="flex flex-col gap-1">
                      <span class="font-medium">Questions about their agents go to</span>
                      <span class="flex flex-wrap gap-2">
                        <select class="d-select d-select-sm" bind:value={draftPermission}>
                          <option value="">their private chat</option>
                          {#each ownChannels as c (c)}<option value={c}>{c}</option>{/each}
                          {#if draftPermission && !ownChannels.includes(draftPermission)}<option value={draftPermission}>{draftPermission}</option>{/if}
                        </select>
                        <button class="d-btn d-btn-sm" disabled={busy || draftPermission === (current.permission ?? "")} onclick={() => savePermission(current)}>Save</button>
                      </span>
                    </label>
                    <div class="flex flex-col gap-1">
                      <TagPicker bind:value={draftTags} mode="known" legend="Tags they can give: the most they can put on a task, trigger or agent" {onLost} />
                      <div><button class="d-btn d-btn-sm" disabled={busy} onclick={() => saveTags(current)}>Save tags</button></div>
                    </div>
                    <label class="flex flex-col gap-1">
                      <span class="font-medium">Their own skills: a directory on this node</span>
                      <span class="flex flex-wrap gap-2">
                        <input class="d-input d-input-sm min-w-0 flex-1" bind:value={draftSkills} placeholder="none" />
                        <button class="d-btn d-btn-sm" disabled={busy || draftSkills.trim() === (current.skills ?? "")} onclick={() => saveSkills(current)}>Save</button>
                      </span>
                    </label>
                  </div>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </div>

    {#if persons.length}
      <form class="d-card d-card-border bg-base-100" onsubmit={bind}>
        <div class="d-card-body gap-3 p-5">
          <h2 class="d-card-title text-base">Add a chat account</h2>
          <p class="text-sm opacity-70">A sender id on a connection that belongs to a person. pao acts on a message only from an account that is someone's. Or invite them, and they add their own.</p>
          <div class="grid gap-3 sm:grid-cols-3">
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Connection</span>
              {#if providers.length}
                <select class="d-select w-full" bind:value={sProvider}>{#each providers as pr (pr)}<option value={pr}>{pr}</option>{/each}</select>
              {:else}
                <input class="d-input w-full" bind:value={sProvider} placeholder="connection name" required />
              {/if}
            </label>
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Sender id, as the connection gives it</span>
              <input id="s-sender" class="d-input w-full" bind:value={sSender} required />
            </label>
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Is</span>
              <select class="d-select w-full" bind:value={sPerson}>{#each persons as pp (pp.name)}<option value={pp.name}>{pp.name}</option>{/each}</select>
            </label>
          </div>
          <div><button class="d-btn d-btn-primary d-btn-sm" type="submit" disabled={busy || !sSender.trim() || !sProvider.trim()}>Add</button></div>
        </div>
      </form>
    {/if}

    {#if persons.length}
      <form class="d-card d-card-border bg-base-100" onsubmit={issue}>
        <div class="d-card-body gap-3 p-5">
          <h2 class="d-card-title text-base">Invite someone</h2>
          <p class="text-sm opacity-70">An invitation lets a person add their own chat account: they send <code>/register</code> and the code to the bot. Each code works once.</p>
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Who</span>
              <select class="d-select w-full" bind:value={iPerson}>{#each persons as pp (pp.name)}<option value={pp.name}>{pp.name}</option>{/each}</select>
            </label>
            <label class="d-fieldset p-0">
              <span class="d-fieldset-legend">Valid for, in hours (optional)</span>
              <input id="i-hours" class="d-input w-full" bind:value={iHours} inputmode="decimal" placeholder="the node's default" />
            </label>
          </div>
          <div><button class="d-btn d-btn-primary d-btn-sm" type="submit" disabled={busy || !iPerson}>Invite</button></div>
        </div>
      </form>
    {/if}

    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-lg">What agents can reach</h2>
        <p class="text-sm opacity-70">
          Which other agents each agent can talk to and manage. The tools an agent can use come from the tags it carries, shown on <a class="d-link" href="#/agents">Agents</a>.
        </p>
        {#if agentSubjects.length === 0}
          <p class="text-sm opacity-70">No agent has been given anything here.</p>
        {:else}
          <ul class="flex flex-col gap-3">
            {#each agentSubjects as subj (subj)}
              <li>
                <span class="font-medium">{subj.slice("agent:".length)}</span> can
                <ul class="mt-1 flex flex-col gap-1.5">
                  {#each of(subj) as g (key(g))}
                    <li class="rounded-box flex flex-wrap items-center justify-between gap-2 border border-base-300 px-3 py-2 text-sm">
                      <span class="wrap-any">{reachText(g)}</span>
                      <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={busy} onclick={() => ungrant(g)}>Take away</button>
                    </li>
                  {/each}
                </ul>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>

    <form class="d-card d-card-border bg-base-100" onsubmit={grant}>
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-base">Let someone reach more</h2>
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Who</span>
            <select class="d-select w-full" bind:value={gSubject}>
              <option value="operator">you, the operator</option>
              {#each agents as a (a.name)}<option value={`agent:${a.name}`}>the agent {a.name}</option>{/each}
            </select>
          </label>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Can reach</span>
            <select class="d-select w-full" bind:value={gKind}>
              <option value="agent">agents</option>
              <option value="tool">tools</option>
            </select>
          </label>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">Which</span>
            <select class="d-select w-full" bind:value={gBy}>
              <option value="tag">every one with a tag</option>
              <option value="name">one, by name</option>
            </select>
          </label>
          <label class="d-fieldset p-0">
            <span class="d-fieldset-legend">{gBy === "tag" ? "Tag" : gKind === "tool" ? "Tool" : "Agent"}</span>
            <input class="d-input w-full" bind:value={gValue} list={gBy === "tag" ? "g-tags" : gKind === "tool" ? "g-tools" : "g-agents"} required />
          </label>
        </div>
        <datalist id="g-tags">{#each tagNames as t (t)}<option value={t}></option>{/each}</datalist>
        <datalist id="g-tools">{#each toolNames as t (t)}<option value={t}></option>{/each}</datalist>
        <datalist id="g-agents">{#each agents as a (a.name)}<option value={a.name}></option>{/each}</datalist>
        {#if gSubject !== "operator" && gKind === "tool"}
          <p class="text-sm opacity-70">An agent gets a tool from a tag it carries, not from here; pao refuses most of these and says what to do instead.</p>
        {/if}
        <div><button class="d-btn d-btn-primary d-btn-sm" type="submit" disabled={busy || !gValue.trim()}>Give</button></div>
      </div>
    </form>

    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-2 p-5">
        <h2 class="d-card-title text-lg">Rules everyone is held to</h2>
        <p class="text-sm opacity-70">
          Whatever is given above, these still hold, for the operator too: a call they match is refused, or asked about first. They come from this node's policy and from tags.
        </p>
        {#if rules.length === 0 && execDenies.length === 0}
          <p class="text-sm opacity-70">No rules.</p>
        {:else}
          <ul class="flex flex-col gap-2">
            {#each rules as f, i (i)}
              <li class="rounded-box border border-base-300 p-3"><span class="wrap-any font-medium">{toolOf(f)}</span><FenceLine fence={f} /></li>
            {/each}
          </ul>
        {/if}
        {#each execDenies as e (e.tag)}
          <div class="rounded-box border border-base-300 p-3">
            <span class="wrap-any font-medium">Running commands on {e.hosts.join(", ")}</span>
            {#each e.deny as t (t)}
              <div class="mt-2 flex items-start gap-2 rounded-field border-l-4 border-error bg-error/10 px-2 py-1.5 text-sm">
                <span class="font-bold text-error" aria-hidden="true">✕</span>
                <div class="min-w-0">Never runs <code class="wrap-any">{t}</code> <span class="text-xs opacity-80">(rule on the {e.tag} tag)</span></div>
              </div>
            {/each}
          </div>
        {/each}
      </div>
    </div>

    <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
      <summary class="d-collapse-title font-medium">Every grant, as stored ({grantList.length})</summary>
      <div class="d-collapse-content overflow-x-auto text-sm">
        <table class="d-table d-table-sm">
          <thead><tr><th>Who</th><th>Reaches</th></tr></thead>
          <tbody>
            {#each grantList as g (key(g))}<tr><td class="wrap-any">{g.subject}</td><td class="wrap-any">{g.tag ? `${plural(g.kind)} tagged ${g.tag}` : `${g.kind} ${g.name}`}</td></tr>{/each}
          </tbody>
        </table>
      </div>
    </details>
  {/if}
</section>
