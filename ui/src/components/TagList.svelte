<script lang="ts">
  // TagList is the Tags page's list (#615): a compact row per tag, filtered by
  // name as it is typed, each opened in place to show all it gives. The
  // filter and the open tags stay while tags are opened and closed.
  import TagNames from "./TagNames.svelte";
  import { SvelteSet } from "svelte/reactivity";
  import type { Bundle, TagGroup, ToolInfo, TagGrant } from "../lib/api";
  import { atText, groupMembers, injectText, levelText, matchesName, memoryText, mountText, nodeText, rowCounts, summaryText, tagWarnings } from "../lib/capabilities";

  let { list, filter = $bindable(""), opened = [] }: { list: Bundle[]; filter?: string; opened?: string[] } = $props();
  // open are the tags whose details are shown; opened seeds it.
  // svelte-ignore state_referenced_locally
  const open = new SvelteSet<string>(opened);
  const shown = $derived(list.filter((b) => matchesName(b, filter)));

  function toggle(name: string) {
    if (open.has(name)) open.delete(name);
    else open.add(name);
  }

  function source(t: ToolInfo): string {
    return t.command ? "exec (ssh)" : (t.server ?? "");
  }

  // groupsFor are the tag's danger groups naming one of its tools, shown with
  // it.
  function groupsFor(b: Bundle, tool: string): TagGroup[] {
    return b.groups.filter((g) => g.tools.includes(tool) || g.matches.some((m) => m.tool === tool));
  }

  // grantedTo groups a tag's grants by subject: "agent:scout (agents)".
  function grantedTo(gs: TagGrant[]): string[] {
    const by = new Map<string, string[]>();
    for (const g of gs) by.set(g.subject, [...(by.get(g.subject) ?? []), g.kind + "s"]);
    return [...by].map(([s, kinds]) => `${s} (${kinds.join(", ")})`);
  }
</script>

{#if list.length === 0}
  <p class="muted">No tags yet.</p>
{:else}
  <div class="filter">
    <input type="search" aria-label="Filter tags by name" placeholder="Filter by name" bind:value={filter} />
    {#if filter}<button type="button" class="secondary" onclick={() => (filter = "")}>Show all</button>{/if}
    <span class="muted" aria-live="polite">{filter ? `${shown.length} of ${list.length} tags` : `${list.length} ${list.length === 1 ? "tag" : "tags"}`}</span>
    {#if open.size}<button type="button" class="link" onclick={() => open.clear()}>Close all</button>{/if}
  </div>
  {#if shown.length === 0}
    <p class="muted">No tag's name contains “{filter.trim()}”.</p>
  {/if}
  {#each shown as b (b.name)}
    {@const isOpen = open.has(b.name)}
    <article class="card" id={"tag-" + b.name}>
      <div class="heading">
        <h2>
          <button type="button" class="toggle" aria-expanded={isOpen} aria-controls={isOpen ? "tag-details-" + b.name : undefined} onclick={() => toggle(b.name)}>
            <span class="caret" aria-hidden="true">{isOpen ? "▾" : "▸"}</span>
            <span class="name">{b.name}</span>
            <span class="summary" class:muted={!rowCounts(b).length}>{summaryText(b)}</span>
            {#each b.hooks ?? [] as hook}<span class="badge">Hook · {hook}</span>{/each}
            {#if b.admin_only}<span class="badge warn">admin-only</span>{/if}
          </button>
        </h2>
        {#if !b.declared && !b.secret_names?.length}<span class="badge">empty</span>{/if}
        {#if b.unattended}<span class="badge" title="A task carrying only such tags may run under standing authorization">unattended</span>{/if}
        {#each tagWarnings(b) as w (w)}<span class="badge warn">{w}</span>{/each}
      </div>
      {#if isOpen}
        <div class="details" id={"tag-details-" + b.name}>
          {#if b.secrets?.length}
            <h3>Secrets</h3>
            <ul class="skills">
              {#each b.secrets as s (s.name)}
                <li><code>{s.name}</code>{#if injectText(s)}<span class="muted">{injectText(s)}</span>{/if}</li>
              {/each}
            </ul>
            <TagNames env={b.env_names} />
          {:else}
            <TagNames secrets={b.secret_names} env={b.env_names} />
          {/if}
          {#if b.mode || b.sandbox || b.loopback || b.task_admin || b.node}
            <h3>Settings</h3>
            <ul class="skills">
              {#if b.mode}<li>Permission mode <code>{b.mode}</code></li>{/if}
              {#if b.sandbox}<li>Sandbox <code>{b.sandbox}</code></li>{/if}
              {#if b.loopback}<li>Local listeners <span class="muted">a confined shell may bind loopback ports, for tests</span></li>{/if}
              {#if b.task_admin}<li>Task admin <span class="muted">lists and reads the tasks the operator may see, and may cancel one</span></li>{/if}
              {#if b.node}<li><span class="badge" class:warn={b.node === "root"}>node {b.node}</span><span class="muted">{nodeText(b.node)}</span></li>{/if}
            </ul>
          {/if}
          {#if b.tool_info.length}
            <h3>Tools</h3>
            <ul class="tools">
              {#each b.tool_info as t (t.name)}
                <li>
                  <code>{t.name}</code>
                  <span class="muted">from {source(t)}</span>
                  {#if t.risk}<span class="badge" title="How the gate reads a call of it">{t.risk}</span>{:else}<span class="badge" title="No risk class: each call is asked unless an answer was remembered">unclassified</span>{/if}
                  {#each groupsFor(b, t.name) as g (g.name)}
                    <span class="badge" class:warn={g.level === "red"} title="A danger group of this tag">{g.level}: {g.name}</span>
                  {/each}
                </li>
              {/each}
            </ul>
          {:else if !rowCounts(b).length}
            <p class="muted">Gives nothing.</p>
          {/if}
          {#if b.ssh?.length}
            <h3>SSH</h3>
            <p><span class="muted">Each host with the node key used there:</span> {b.ssh.map((d) => `${d.host} (key ${d.key})`).join(", ")}</p>
          {/if}
          {#if b.requires?.length || b.required_by?.length}
            <h3>Requires</h3>
            {#if b.requires?.length}<p><span class="muted">An agent carrying it must also carry:</span> {b.requires.join(", ")}</p>{/if}
            {#if b.required_by?.length}<p><span class="muted">Required by:</span> {b.required_by.join(", ")}</p>{/if}
          {/if}
          {#if b.launch_tools?.length}
            <h3>Launch tools</h3>
            <p><span class="muted">Added at launch:</span> {b.launch_tools.join(", ")}</p>
          {/if}
          {#if b.groups.length}
            <h3>Danger groups</h3>
            <ul class="skills">
              {#each b.groups as g (g.name)}
                <li>
                  <span class="badge" class:warn={g.level === "red"}>{g.level}</span>
                  <code>{g.name}</code>
                  <span class="muted">{levelText(g.level)}</span>
                  {#if g.description}<br />{g.description}{/if}
                  <br /><span class="muted">Names:</span> {groupMembers(g).join("; ")}
                </li>
              {/each}
            </ul>
          {/if}
          {#if b.skills.length}
            <h3>Skills</h3>
            {#if b.skills_error}<p class="error" role="alert">{b.skills_error}</p>{/if}
            <ul class="skills">
              {#each b.skills as s (s.name)}
                <li>
                  <code>{s.name}</code>
                  {#if s.missing}
                    <span class="badge warn" title="The node's skills source does not list it; a user's own source may">not in the node's source</span>
                  {:else if s.description}
                    <span class="muted">{s.description}</span>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}

          {#if b.mounts?.length}
            <h3>Folders</h3>
            <ul class="skills">
              {#each b.mounts as m, i (i)}
                <li>
                  <code>{m.folder}</code>
                  <span class="badge" class:warn={m.mode === "rw"} title="Mounted inside the home of each confined agent carrying this tag">{mountText(m)}</span>
                  <span class="badge" title="Where in each agent's home it is mounted">{atText(m)}</span>
                  {#if m.memory}<span class="badge" title="Each agent carrying this tag keeps its auto-memory here">{memoryText(m)}</span>{/if}
                </li>
              {/each}
            </ul>
          {/if}

          <h3>Who has it</h3>
          <p>
            <span class="muted">Agents:</span>
            {#if b.agents.length}{b.agents.join(", ")}{:else}<span class="muted">none</span>{/if}
            {#if b.users.length}<br /><span class="muted">People:</span> {b.users.join(", ")}{/if}
            {#if b.granted.length}<br /><span class="muted">Granted to:</span> {grantedTo(b.granted).join("; ")}{/if}
          </p>
          {#if b.tasks.length}
            <p>
              <span class="muted">Open tasks:</span>
              {#each b.tasks as t, i (t.id)}{#if i > 0}{", "}{/if}<a href={"#/tasks/" + encodeURIComponent(t.id)}>{t.title}</a>{/each}
            </p>
          {/if}
        </div>
      {/if}
    </article>
  {/each}
{/if}

<style>
  .card {
    border: 1px solid var(--line, #ddd);
    border-radius: 8px;
    padding: 0.5rem 1rem;
    margin: 0 0 0.4rem;
    overflow-wrap: anywhere;
  }
  .card h2 {
    margin: 0;
    font-size: 1.05rem;
    flex: 1 1 16rem;
    min-width: 0;
  }
  .toggle {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.25rem 0.75rem;
    width: 100%;
    padding: 0.25rem 0;
    background: none;
    color: inherit;
    text-align: left;
    font-weight: inherit;
  }
  .toggle:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .caret {
    width: 1ch;
  }
  .name {
    font-weight: 700;
  }
  .summary {
    font-weight: 400;
    font-size: 0.9rem;
  }
  .details {
    padding: 0 0 0.5rem 1.6ch;
  }
  .filter {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem 0.75rem;
    margin: 0 0 0.75rem;
  }
  .filter input {
    flex: 1 1 14rem;
    max-width: 24rem;
    min-width: 0;
  }
  .card h3 {
    margin: 0.75rem 0 0.25rem;
    font-size: 0.9rem;
    color: var(--muted);
    font-weight: 600;
  }
  .heading {
    display: flex;
    gap: 0.5rem;
    align-items: center;
    flex-wrap: wrap;
  }
  .tools,
  .skills {
    margin: 0.25rem 0;
    padding-left: 1.1rem;
  }
  .tools li > * + *,
  .skills li > * + * {
    margin-left: 0.4rem;
  }
</style>
