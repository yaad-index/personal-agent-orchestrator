<script lang="ts">
  import { onMount } from "svelte";
  import TagPicker from "../components/TagPicker.svelte";
  import TagChip from "../components/TagChip.svelte";
  import { tagRules } from "../lib/tagrules";
  import { fenceText } from "../lib/capabilities";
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
    setDeliveryChannel,
    setChatLevel,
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
    type Bundle,
    type Agent,
    type ChannelConfigEntry,
    type Grant,
    type Invitation,
    type NoticeLevel,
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
  let bundleList: Bundle[] = $state.raw([]);
  // the tab shown
  let tab = $state<"people" | "access" | "rules">("people");
  // the person whose add-a-chat-account or invite form is open
  let adding = $state("");
  let inviting = $state("");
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
  const routes = [
    { field: "permission", purpose: "base", label: "Base channel" },
    { field: "notification_channel", purpose: "notification", label: "Notifications and task results" },
    { field: "permission_ask_channel", purpose: "permission-ask", label: "Permission asks" },
  ] as const;
  let draftChannels = $state({ permission: "", notification_channel: "", permission_ask_channel: "" });
  let draftSkills = $state("");
  let draftLevel: NoticeLevel = $state("info");
  const levels: { value: NoticeLevel; label: string }[] = [
    { value: "info", label: "Info and above: every notice" },
    { value: "warn", label: "Warnings and errors" },
    { value: "error", label: "Errors only" },
  ];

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
  // The channel pao reaches a person on is one of their own, as pao runs them.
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
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load access.";
      return;
    } finally {
      // a failed load shows its error, never a spinner that waits forever
      loaded = true;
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
      bundleList = bs;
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
    for (const { field } of routes) draftChannels[field] = p[field] ?? "";
    draftSkills = p.skills ?? "";
    draftLevel = p.chat_level ?? "info";
  }

  function add(e: SubmitEvent) {
    e.preventDefault();
    const name = newName.trim();
    run(async () => {
      await addPerson(name);
      newName = "";
      return `${name} is added.`;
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

  function saveChannel(p: Person, route: (typeof routes)[number]) {
    const channel = draftChannels[route.field];
    run(async () => {
      if (route.purpose === "base") await setPermission(p.name, channel);
      else await setDeliveryChannel(p.name, route.purpose, channel);
      return `Saved ${route.label.toLowerCase()} for ${p.name}.`;
    });
  }

  function saveLevel(p: Person) {
    const level = draftLevel;
    run(async () => {
      await setChatLevel(p.name, level);
      return `${p.name}'s chat now shows ${levels.find((l) => l.value === level)?.label.toLowerCase()}. Every notice stays in their operational folder.`;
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
      adding = "";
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
      inviting = "";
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
      return c.changed ? `Given to ${toWhom(g.subject)}: ${short(g)}.` : `${whoText(g.subject)} already had ${short(g)}.`;
    });
  }

  function ungrant(g: Grant) {
    if (!confirm(`Take this away: ${whoText(g.subject)} can ${lower(reachText(g))}?`)) return;
    run(async () => {
      const c = await revokeGrant(g);
      return c.changed ? `Taken from ${toWhom(g.subject)}: ${short(g)}.` : `${whoText(g.subject)} did not have ${short(g)}.`;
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

  const whoText = (subject: string) => (subject === "operator" ? "You" : subject.replace(/^(agent|person):/, ""));
  const lower = (t: string) => t.charAt(0).toLowerCase() + t.slice(1);
  const toWhom = (subject: string) => (subject === "operator" ? "you" : subject.replace(/^(agent|person):/, ""));
  // short is a grant in a few words: "agents tagged ops", "the tool x"
  const short = (g: Grant) => (g.tag ? `${plural(g.kind)} tagged ${g.tag}` : `the ${g.kind} ${g.name}`);
  const of = (subject: string) => grantList.filter((g) => g.subject === subject);
  const agentSubjects = $derived(
    [...new Set([...grantList.map((g) => g.subject), ...agents.map((a) => a.launched_by ?? "")].filter((s) => s.startsWith("agent:")))].sort(),
  );
  // the agents a subject launched, which it reaches while they exist
  const launchedBy = (subject: string) => agents.filter((a) => a.launched_by === subject).map((a) => a.name);
  const sendersOf = (name: string) => senders.filter((b) => b.subject === name);
  const invitesOf = (name: string) => invites.filter((i) => i.subject === name);
  const ownedBy = (name: string) => chans.filter((c) => c.owner === name).map((c) => c.name);
  const operators = $derived(persons.filter((p) => p.operator).map((p) => p.name));
  const key = (g: Grant) => g.subject + g.kind + (g.name ?? "") + "#" + (g.tag ?? "");
  const when = (iso: string) => new Date(iso).toLocaleString();
  const copy = (text: string) => navigator.clipboard?.writeText(text);
  // a chip's deny and ask marks
  const marks = $derived(new Map(bundleList.map((b) => [b.name, tagRules(b, rules)])));
  const ruleCount = $derived(rules.length + execDenies.reduce((n, e) => n + e.deny.length, 0));
  // the people who are not the operator, who reach what they are granted
  // themselves: a channel's owner steers it within that reach (ADR-0128)
  const personSubjects = $derived(
    [...new Set([...grantList.map((g) => g.subject).filter((s) => s.startsWith("person:")), ...persons.filter((p) => !p.operator).map((p) => `person:${p.name}`)])].sort(),
  );
  const reachers = $derived(["operator", ...personSubjects, ...agentSubjects]);
</script>

{#snippet grantLine(g: Grant)}
  <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 px-3 py-2 text-sm">
    <span class="opacity-70">{g.kind === "agent" ? (g.tag ? "agents" : "agent") : g.tag ? "tools" : "tool"}</span>
    {#if g.tag}
      <TagChip name={g.tag} deny={marks.get(g.tag)?.deny} ask={marks.get(g.tag)?.ask} />
      {#if g.kind === "agent"}<span class="wrap-any text-xs opacity-60">{carriers(g.tag).join(", ") || "none yet"}</span>{/if}
    {:else}
      <code class="wrap-any">{g.name}</code>
    {/if}
    <button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={busy} onclick={() => ungrant(g)} aria-label={"Take away: " + reachText(g)}>Take away</button>
  </li>
{/snippet}

<section class="flex flex-col gap-4">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">People</h1>
      <p class="mt-1 text-sm opacity-70">Click a tag to see what it gives.</p>
    </div>
    <div role="tablist" class="d-tabs d-tabs-box d-tabs-sm">
      <button role="tab" class={["d-tab", tab === "people" && "d-tab-active"]} aria-selected={tab === "people"} onclick={() => (tab = "people")}>People <span class="ms-1 opacity-60">{persons.length}</span></button>
      <button role="tab" class={["d-tab", tab === "access" && "d-tab-active"]} aria-selected={tab === "access"} onclick={() => (tab = "access")}>Access <span class="ms-1 opacity-60">{grantList.length}</span></button>
      <button role="tab" class={["d-tab", tab === "rules" && "d-tab-active"]} aria-selected={tab === "rules"} onclick={() => (tab = "rules")}>Rules <span class="ms-1 opacity-60">{ruleCount}</span></button>
    </div>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}
  {#if issued?.secret}
    <div class="d-alert d-alert-info d-alert-soft flex flex-wrap items-center justify-between gap-2" role="status">
      <span>
        Code for {issued.subject}, shown once, until {when(issued.expires)}. They send <code>/register</code> and the code to the bot.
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
  {:else if tab === "people"}
    <form class="flex flex-wrap gap-2" onsubmit={add}>
      <input class="d-input d-input-sm min-w-0 flex-1 sm:max-w-xs" aria-label="New person's name" bind:value={newName} placeholder="new person's name" required />
      <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy || !newName.trim()}>Add</button>
    </form>
    {#if persons.length === 0}
      <p class="text-sm opacity-70">No people yet.</p>
    {:else}
      <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
        {#each persons as p (p.name)}
          {@const own = ownedBy(p.name)}
          {@const accounts = sendersOf(p.name)}
          {@const invited = invitesOf(p.name)}
          <li class="d-card d-card-border bg-base-100 shadow-xs">
            <div class="d-card-body gap-2.5 p-4">
              <div class="flex items-center justify-between gap-2">
                <h2 class="wrap-any min-w-0 text-base font-semibold">{p.name}</h2>
                <div class="flex shrink-0 items-center gap-1">
                  {#if p.operator}<span class="d-badge d-badge-sm d-badge-warning">operator</span>{/if}
                  {#if accounts.length === 0 && invited.length === 0}<span class="d-badge d-badge-sm d-badge-ghost" title="No chat account is theirs: pao acts on no message from them">no account</span>{/if}
                  {#if invited.length}<span class="d-badge d-badge-sm d-badge-info d-badge-soft">invited</span>{/if}
                </div>
              </div>
              <div class="flex flex-wrap gap-1.5">
                {#each p.tags ?? [] as t (t)}<TagChip name={t} deny={marks.get(t)?.deny} ask={marks.get(t)?.ask} />{:else}<span class="text-xs opacity-60">gives no tags</span>{/each}
              </div>
              <details class="d-collapse d-collapse-arrow border border-base-300" open={editing === p.name}>
                <summary class="d-collapse-title min-h-0 py-2 text-xs opacity-80">
                  {accounts.length} {accounts.length === 1 ? "account" : "accounts"}{own.length ? ` · ${own.length} ${own.length === 1 ? "conversation" : "conversations"}` : ""}
                </summary>
                <div class="d-collapse-content flex flex-col gap-3 text-sm">
                  <div>
                    <div class="text-xs font-semibold opacity-70">Chat accounts</div>
                    {#each accounts as b (b.channel + "\u0000" + b.sender)}
                      <div class="flex items-center gap-2"><span class="wrap-any">{b.sender}</span><span class="text-xs opacity-60">{b.channel}</span><button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={busy} onclick={() => unbindSender(b)} aria-label={`Stop treating ${b.sender} on ${b.channel} as ${p.name}`}>✕</button></div>
                    {:else}
                      <div class="opacity-60">none</div>
                    {/each}
                    {#each invited as i (i.id)}
                      <div class="flex items-center gap-2 opacity-80">invited until {when(i.expires)}<button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={busy} onclick={() => uninvite(i)}>Revoke</button></div>
                    {/each}
                    <div class="mt-1 flex gap-1">
                      <button class="d-btn d-btn-xs d-btn-outline" disabled={busy} onclick={() => { adding = adding === p.name ? "" : p.name; inviting = ""; sPerson = p.name; }}>Add account</button>
                      <button class="d-btn d-btn-xs d-btn-outline" disabled={busy} onclick={() => { inviting = inviting === p.name ? "" : p.name; adding = ""; iPerson = p.name; }}>Invite</button>
                    </div>
                    {#if adding === p.name}
                      <form class="mt-2 flex flex-wrap gap-2" onsubmit={bind}>
                        {#if providers.length}
                          <select class="d-select d-select-sm w-auto" aria-label="Connection" bind:value={sProvider}>{#each providers as pr (pr)}<option value={pr}>{pr}</option>{/each}</select>
                        {:else}
                          <input class="d-input d-input-sm w-32" aria-label="Connection" bind:value={sProvider} placeholder="connection" required />
                        {/if}
                        <input id="s-sender" class="d-input d-input-sm min-w-0 flex-1" aria-label="Sender id" bind:value={sSender} placeholder="sender id" required />
                        <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy || !sSender.trim() || !sProvider.trim()}>Add</button>
                      </form>
                    {/if}
                    {#if inviting === p.name}
                      <form class="mt-2 flex flex-wrap gap-2" onsubmit={issue}>
                        <input id="i-hours" class="d-input d-input-sm min-w-0 flex-1" aria-label="Valid for, in hours" bind:value={iHours} inputmode="decimal" placeholder="hours valid (default)" />
                        <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy}>Invite</button>
                      </form>
                    {/if}
                  </div>
                  <div class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
                    <span class="opacity-70">Base channel</span><span class="wrap-any">{p.permission || (p.reaches ? `${p.reaches}, privately` : "nowhere yet")}</span>
                    <span class="opacity-70">Notifications</span><span class="wrap-any">{p.notification_channel || "Base channel"}</span>
                    <span class="opacity-70">Permission asks</span><span class="wrap-any">{p.permission_ask_channel || "Base channel"}</span>
                    <span class="opacity-70">Chat level</span><span class="wrap-any">{p.chat_level ?? "info"}</span>
                    {#if p.operational_dir}<span class="opacity-70">Operational folder</span><code class="wrap-any">{p.operational_dir}</code>{/if}
                    {#if own.length}<span class="opacity-70">Owns</span><span class="wrap-any">{own.join(", ")}</span>{/if}
                    {#if p.skills}<span class="opacity-70">Skills</span><code class="wrap-any">{p.skills}</code>{/if}
                  </div>
                </div>
              </details>
              <div class="flex items-center gap-1">
                <button class="d-btn d-btn-xs d-btn-ghost" disabled={busy} aria-expanded={editing === p.name} onclick={() => edit(p)}>{editing === p.name ? "Close" : "Edit"}</button>
                <button class="d-btn d-btn-xs d-btn-ghost ms-auto text-error" disabled={busy} onclick={() => remove(p)}>Remove</button>
              </div>
              {#if current && current.name === p.name}
                <div class="flex flex-col gap-3 rounded-box bg-base-200 p-3 text-sm">
                  <div class="flex items-center justify-between gap-2">
                    <span>Acts as the operator</span>
                    <button class="d-btn d-btn-xs" disabled={busy} onclick={() => toggleOperator(current)}>{current.operator ? "Stop" : "Allow"}</button>
                  </div>
                  {#each routes as route (route.field)}
                    <div class="flex flex-col gap-1">
                      <label for={route.field}>{route.label}</label>
                      <div class="flex gap-2">
                        <select id={route.field} class="d-select d-select-sm min-w-0 flex-1" bind:value={draftChannels[route.field]}>
                          <option value="">{route.purpose === "base" ? "First of theirs, privately" : "Use base channel"}</option>
                          {#each ownChannels as c (c)}<option value={c}>{c}</option>{/each}
                          {#if draftChannels[route.field] && !ownChannels.includes(draftChannels[route.field])}
                            <option value={draftChannels[route.field]}>{draftChannels[route.field]} (unavailable)</option>
                          {/if}
                        </select>
                        <button class="d-btn d-btn-sm" aria-label={`Save ${route.label.toLowerCase()}`} disabled={busy || draftChannels[route.field] === (current[route.field] ?? "")} onclick={() => saveChannel(current, route)}>Save</button>
                      </div>
                    </div>
                  {/each}
                  <div class="flex flex-col gap-1">
                    <label for="chat-level">Notices shown in chat</label>
                    <div class="flex gap-2">
                      <select id="chat-level" class="d-select d-select-sm min-w-0 flex-1" bind:value={draftLevel}>
                        {#each levels as l (l.value)}<option value={l.value}>{l.label}</option>{/each}
                      </select>
                      <button class="d-btn d-btn-sm" aria-label="Save notices shown in chat" disabled={busy || draftLevel === (current.chat_level ?? "info")} onclick={() => saveLevel(current)}>Save</button>
                    </div>
                    <span class="text-xs opacity-70">Every notice, at every level, is kept in {current.operational_dir ?? "their operational folder"}. Permission asks always show in chat.</span>
                  </div>
                  <div class="flex flex-col gap-1">
                    <TagPicker bind:value={draftTags} mode="known" legend="Tags they can give" {onLost} />
                    <div><button class="d-btn d-btn-sm" disabled={busy} onclick={() => saveTags(current)}>Save tags</button></div>
                  </div>
                  <label class="flex flex-col gap-1">
                    <span>Own skills directory</span>
                    <span class="flex gap-2">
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
  {:else if tab === "access"}
    {#each reachers as subj (subj)}
      <div class="flex flex-col gap-2">
        <h2 class="text-sm font-semibold">
          {whoText(subj)}
          <span class="font-normal opacity-60">{subj === "operator" ? (operators.length ? `· also ${operators.join(", ")}` : "") : subj.startsWith("person:") ? "· person" : "· agent"}</span>
        </h2>
        {#if of(subj).length === 0 && launchedBy(subj).length === 0}
          <p class="text-sm opacity-60">reaches nothing yet</p>
        {:else}
          <ul class="flex flex-col gap-1.5">
            {#each of(subj) as g (key(g))}{@render grantLine(g)}{/each}
            {#each launchedBy(subj) as a (a)}
              <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 px-3 py-2 text-sm">
                <span class="opacity-70">agent</span><span class="wrap-any font-medium">{a}</span>
                <span class="text-xs opacity-60">launched it, so reaches it while it runs</span>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    {/each}
    <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
      <summary class="d-collapse-title text-sm font-semibold">Give access</summary>
      <form class="d-collapse-content flex flex-col gap-3" onsubmit={grant}>
        <div class="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <select class="d-select d-select-sm w-full" aria-label="Who" bind:value={gSubject}>
            <option value="operator">you</option>
            {#each persons.filter((p) => !p.operator) as p (p.name)}<option value={`person:${p.name}`}>person {p.name}</option>{/each}
            {#each agents as a (a.name)}<option value={`agent:${a.name}`}>agent {a.name}</option>{/each}
          </select>
          <select class="d-select d-select-sm w-full" aria-label="Reaches" bind:value={gKind}>
            <option value="agent">agents</option>
            <option value="tool">tools</option>
          </select>
          <select class="d-select d-select-sm w-full" aria-label="Which" bind:value={gBy}>
            <option value="tag">with a tag</option>
            <option value="name">one, by name</option>
          </select>
          <input class="d-input d-input-sm w-full" aria-label={gBy === "tag" ? "Tag" : gKind === "tool" ? "Tool" : "Agent"} bind:value={gValue} list={gBy === "tag" ? "g-tags" : gKind === "tool" ? "g-tools" : "g-agents"} placeholder={gBy === "tag" ? "tag" : gKind === "tool" ? "tool" : "agent"} required />
        </div>
        <datalist id="g-tags">{#each tagNames as t (t)}<option value={t}></option>{/each}</datalist>
        <datalist id="g-tools">{#each toolNames as t (t)}<option value={t}></option>{/each}</datalist>
        <datalist id="g-agents">{#each agents as a (a.name)}<option value={a.name}></option>{/each}</datalist>
        {#if gSubject.startsWith("agent:") && gKind === "tool"}<p class="text-xs opacity-70">An agent gets tools from its tags; pao refuses most of these.</p>{/if}
        <div><button class="d-btn d-btn-primary d-btn-sm" type="submit" disabled={busy || !gValue.trim()}>Give</button></div>
      </form>
    </details>
    <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
      <summary class="d-collapse-title text-sm font-semibold">As stored <span class="font-normal opacity-60">· {grantList.length}</span></summary>
      <div class="d-collapse-content overflow-x-auto text-sm">
        <table class="d-table d-table-sm">
          <thead><tr><th>Who</th><th>Reaches</th></tr></thead>
          <tbody>
            {#each grantList as g (key(g))}<tr><td class="wrap-any">{g.subject}</td><td class="wrap-any">{g.tag ? `${plural(g.kind)} tagged ${g.tag}` : `${g.kind} ${g.name}`}</td></tr>{/each}
          </tbody>
        </table>
      </div>
    </details>
  {:else}
    <p class="text-sm opacity-70">These hold for everyone, you included.</p>
    {#if ruleCount === 0}
      <p class="text-sm opacity-60">No rules.</p>
    {:else}
      <ul class="flex flex-col gap-1.5">
        {#each rules as f, i (i)}
          <li>
            <details class="d-collapse d-collapse-arrow rounded-box border border-base-300 bg-base-100">
              <summary class="d-collapse-title flex min-h-0 flex-wrap items-center gap-2 py-2.5 pe-10 text-sm">
                <span class={["d-badge d-badge-sm", f.effect === "deny" ? "d-badge-error" : "d-badge-warning"]}>{f.effect === "deny" ? "deny" : "ask"}</span>
                <span class="wrap-any font-medium">{toolOf(f)}</span>
                <span class="text-xs opacity-60">policy</span>
              </summary>
              <div class="d-collapse-content text-sm">
                <div>{fenceText(f)}</div>
                {#if f.input}<code class="wrap-any block">{f.input}</code>{:else if f.match}<code class="wrap-any block">{f.match}</code>{/if}
                <div class="text-xs opacity-60">rule in this node's policy</div>
              </div>
            </details>
          </li>
        {/each}
        {#each execDenies as e (e.tag)}
          <li>
            <details class="d-collapse d-collapse-arrow rounded-box border border-base-300 bg-base-100">
              <summary class="d-collapse-title flex min-h-0 flex-wrap items-center gap-2 py-2.5 pe-10 text-sm">
                <span class="d-badge d-badge-sm d-badge-error">deny</span>
                <span class="font-medium">Commands on hosts</span>
                <TagChip name={e.tag} deny={marks.get(e.tag)?.deny} ask={marks.get(e.tag)?.ask} />
                <span class="text-xs opacity-60">{e.deny.length}</span>
              </summary>
              <div class="d-collapse-content text-sm">
                <div class="text-xs opacity-70">On {e.hosts.join(", ")}, never runs:</div>
                <ul class="ml-4 list-disc">{#each e.deny as t, k (k)}<li class="wrap-any"><code>{t}</code></li>{/each}</ul>
              </div>
            </details>
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</section>
