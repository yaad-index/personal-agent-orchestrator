<script lang="ts">
  import { onMount } from "svelte";
  import TagPicker from "../components/TagPicker.svelte";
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
    type Agent,
    type ChannelConfigEntry,
    type Grant,
    type Invitation,
    type Person,
    type SenderBinding,
  } from "../lib/api";
  import { tagDiff } from "../lib/access";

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
      toolNames = [...new Set((await bundles()).flatMap((b) => b.tools))].sort();
    } catch (err) {
      onLost(err);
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
      return `${name} is added. Bind a sender to them, or send them an invitation, so pao knows their messages.`;
    });
  }

  function remove(p: Person) {
    if (!confirm(`Remove ${p.name}? Their sender bindings go with them.`)) return;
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
      return out.tags.length ? `${p.name} carries ${out.tags.join(", ")}.` : `${p.name} carries no tags.`;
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
      return `Sender ${b.sender} on ${b.channel} is ${b.subject}.`;
    });
  }

  function unbindSender(b: SenderBinding) {
    if (!confirm(`Stop treating sender ${b.sender} on ${b.channel} as ${b.subject}?`)) return;
    run(async () => {
      await revokeSender(b);
      return `Sender ${b.sender} on ${b.channel} is no longer ${b.subject}.`;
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
      return `An invitation for ${who} is issued.`;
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
      return c.changed ? `${g.subject} now reaches ${reach(g)}.` : `${g.subject} already reached ${reach(g)}.`;
    });
  }

  function ungrant(g: Grant) {
    if (!confirm(`Stop ${g.subject} reaching ${reach(g)}?`)) return;
    run(async () => {
      const c = await revokeGrant(g);
      return c.changed ? `${g.subject} no longer reaches ${reach(g)}.` : `${g.subject} did not reach ${reach(g)}.`;
    });
  }

  const plural = (kind: string) => (kind === "tool" ? "tools" : "agents");
  const reach = (g: Grant) => (g.tag ? `every ${g.kind} tagged ${g.tag}` : `${g.kind} ${g.name}`);
  const when = (iso: string) => new Date(iso).toLocaleString();
  const copy = (text: string) => navigator.clipboard?.writeText(text);
</script>

<section>
  <h1>Access</h1>
  <p class="muted">Who the people are, which senders are theirs, and what the operator and each agent may reach.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="ok" role="status">{notice}</p>{/if}

  {#if loaded}
    <h2>People</h2>
    {#if persons.length === 0}
      <p class="muted">No people yet.</p>
    {:else}
      <table class="people">
        <thead><tr><th>Name</th><th class="wide-only">Questions go to</th><th class="wide-only">Tags</th><th></th></tr></thead>
        <tbody>
          {#each persons as p (p.name)}
            <tr>
              <td>
                {p.name}
                {#if p.operator}<span class="badge warn" title="Acts as the operator">operator</span>{/if}
                <div class="muted small narrow-only">{(p.tags ?? []).join(", ") || "no tags"}</div>
              </td>
              <td class="wide-only">{p.permission || "private conversation"}</td>
              <td class="wide-only">{(p.tags ?? []).join(", ") || "—"}</td>
              <td class="row-actions">
                <button class="link" disabled={busy} aria-expanded={editing === p.name} onclick={() => edit(p)}>{editing === p.name ? "Close" : "Edit"}</button>
                <button class="link danger" disabled={busy} onclick={() => remove(p)}>Remove</button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}

    {#if current}
      <div class="card editor">
        <h3>{current.name}</h3>
        <p class="muted small">Added {when(current.created)}.</p>

        <div class="field">
          <span>Operator</span>
          <p class="muted small">A person acting as the operator can do anything the operator can, from their own messages.</p>
          <button disabled={busy} onclick={() => toggleOperator(current)}>{current.operator ? "Stop acting as the operator" : "Let them act as the operator"}</button>
        </div>

        <div class="field">
          <label for="a-permission">Questions about their agents go to</label>
          <div class="inline">
            <select id="a-permission" bind:value={draftPermission}>
              <option value="">their private conversation</option>
              {#each ownChannels as c (c)}<option value={c}>{c}</option>{/each}
              {#if draftPermission && !ownChannels.includes(draftPermission)}<option value={draftPermission}>{draftPermission}</option>{/if}
            </select>
            <button disabled={busy || draftPermission === (current.permission ?? "")} onclick={() => savePermission(current)}>Save</button>
          </div>
          {#if ownChannels.length === 0}<p class="muted small">They own no channel, so only their private conversation can be chosen.</p>{/if}
        </div>

        <div class="field">
          <TagPicker bind:value={draftTags} mode="known" legend="Tags they carry: the most they can give a task, trigger or agent" {onLost} />
          <button disabled={busy} onclick={() => saveTags(current)}>Save tags</button>
        </div>

        <div class="field">
          <label for="a-skills">Their own skills source: a directory on this node, empty for none</label>
          <div class="inline">
            <input id="a-skills" bind:value={draftSkills} placeholder="none" />
            <button disabled={busy || draftSkills.trim() === (current.skills ?? "")} onclick={() => saveSkills(current)}>Save</button>
          </div>
        </div>
      </div>
    {/if}

    <form class="stack" onsubmit={add}>
      <label for="a-new">Add a person</label>
      <div class="inline">
        <input id="a-new" bind:value={newName} placeholder="name" required />
        <button type="submit" disabled={busy || !newName.trim()}>Add person</button>
      </div>
    </form>

    <h2>Senders</h2>
    <p class="muted">A sender id on a provider that belongs to a person. pao acts on a message only from a sender bound to someone.</p>
    {#if senders.length === 0}
      <p class="muted">No senders are bound.</p>
    {:else}
      <table class="senders">
        <thead><tr><th>Sender</th><th class="wide-only">Provider</th><th>Person</th><th></th></tr></thead>
        <tbody>
          {#each senders as b (b.channel + "\u0000" + b.sender)}
            <tr>
              <td class="mono">{b.sender}<div class="muted small narrow-only">on {b.channel}</div></td>
              <td class="wide-only">{b.channel}</td>
              <td>{b.subject}</td>
              <td class="row-actions"><button class="link danger" disabled={busy} onclick={() => unbindSender(b)}>Revoke</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    {#if persons.length}
      <form class="stack" onsubmit={bind}>
        <label for="s-provider">Provider</label>
        {#if providers.length}
          <select id="s-provider" bind:value={sProvider}>
            {#each providers as p (p)}<option value={p}>{p}</option>{/each}
          </select>
        {:else}
          <input id="s-provider" bind:value={sProvider} placeholder="provider name" required />
        {/if}
        <label for="s-sender">Sender id, as the provider gives it</label>
        <input id="s-sender" bind:value={sSender} required />
        <label for="s-person">Is</label>
        <select id="s-person" bind:value={sPerson}>
          {#each persons as p (p.name)}<option value={p.name}>{p.name}</option>{/each}
        </select>
        <button type="submit" disabled={busy || !sSender.trim() || !sProvider.trim()}>Bind sender</button>
      </form>
    {/if}

    <h2>Invitations</h2>
    <p class="muted">An invitation lets a person bind their own sender: they send <code>/register</code> and the code to a provider's bot. Each code works once.</p>
    {#if issued?.secret}
      <div class="card notice" role="status">
        <p>Invitation code for {issued.subject}, valid until {when(issued.expires)}. It is shown only now. <code class="mono">{issued.secret}</code></p>
        <span class="row-actions">
          <button class="link" onclick={() => copy(issued?.secret ?? "")}>Copy</button>
          <button class="link" onclick={() => (issued = null)}>Hide</button>
        </span>
      </div>
    {/if}
    {#if invites.length === 0}
      <p class="muted">No outstanding invitations.</p>
    {:else}
      <table class="invites">
        <thead><tr><th>Person</th><th>Expires</th><th></th></tr></thead>
        <tbody>
          {#each invites as i (i.id)}
            <tr>
              <td>{i.subject}</td>
              <td>{when(i.expires)}</td>
              <td class="row-actions"><button class="link danger" disabled={busy} onclick={() => uninvite(i)}>Revoke</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    {#if persons.length}
      <form class="stack" onsubmit={issue}>
        <label for="i-person">Invite</label>
        <select id="i-person" bind:value={iPerson}>
          {#each persons as p (p.name)}<option value={p.name}>{p.name}</option>{/each}
        </select>
        <label for="i-hours">Valid for, in hours (optional)</label>
        <input id="i-hours" bind:value={iHours} inputmode="decimal" placeholder="the node's default" />
        <button type="submit" disabled={busy || !iPerson}>Issue invitation</button>
      </form>
    {:else}
      <p class="muted">Add a person first.</p>
    {/if}

    <h2>Grants</h2>
    <p class="muted">What the operator and each agent may reach. Nothing is reached without a grant. An agent reaches tools through the tags it carries, not a grant.</p>
    {#if grantList.length === 0}
      <p class="muted">No grants.</p>
    {:else}
      <table class="grants">
        <thead><tr><th>Who</th><th>Reaches</th><th></th></tr></thead>
        <tbody>
          {#each grantList as g (g.subject + g.kind + (g.name ?? "") + "#" + (g.tag ?? ""))}
            <tr>
              <td>{g.subject}</td>
              <td>{g.tag ? `${plural(g.kind)} tagged ${g.tag}` : `${g.kind} ${g.name}`}</td>
              <td class="row-actions"><button class="link danger" disabled={busy} onclick={() => ungrant(g)}>Revoke</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <form class="stack" onsubmit={grant}>
      <label for="g-subject">Who</label>
      <select id="g-subject" bind:value={gSubject}>
        <option value="operator">operator</option>
        {#each agents as a (a.name)}<option value={`agent:${a.name}`}>agent {a.name}</option>{/each}
      </select>
      <label for="g-kind">Reaches</label>
      <div class="inline">
        <select id="g-kind" bind:value={gKind} aria-label="Kind">
          <option value="agent">agents</option>
          <option value="tool">tools</option>
        </select>
        <select id="g-by" bind:value={gBy} aria-label="By">
          <option value="tag">carrying a tag</option>
          <option value="name">one, by name</option>
        </select>
      </div>
      <label for="g-value">{gBy === "tag" ? "Tag" : gKind === "tool" ? "Tool, by its name on pao's surface" : "Agent"}</label>
      <input id="g-value" bind:value={gValue} list={gBy === "tag" ? "g-tags" : gKind === "tool" ? "g-tools" : "g-agents"} required />
      <datalist id="g-tags">{#each tagNames as t (t)}<option value={t}></option>{/each}</datalist>
      <datalist id="g-tools">{#each toolNames as t (t)}<option value={t}></option>{/each}</datalist>
      <datalist id="g-agents">{#each agents as a (a.name)}<option value={a.name}></option>{/each}</datalist>
      {#if gSubject !== "operator" && gKind === "tool"}
        <p class="muted small">An agent reaches a tool by a tag it carries; pao refuses most tool grants to an agent and says what to do instead.</p>
      {/if}
      <button type="submit" disabled={busy || !gValue.trim()}>Grant</button>
    </form>
  {/if}
</section>

<style>
  .editor { margin: 12px 0 24px; display: flex; flex-direction: column; gap: 20px; }
  .editor h3 { margin: 0; }
  .editor .muted.small { margin: 0; }
  .field { display: flex; flex-direction: column; gap: 6px; max-width: 480px; }
  .field > button { align-self: flex-start; }
  .inline { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }
  .inline > input, .inline > select { flex: 1 1 12rem; min-width: 0; }
  form.stack { margin: 12px 0 8px; }
  .mono { font-family: ui-monospace, monospace; word-break: break-all; }
  .card.notice code { display: inline-block; margin-top: 4px; }
  .narrow-only { display: none; }
  @media (max-width: 560px) {
    .narrow-only { display: block; }
  }
</style>
