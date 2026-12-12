<script lang="ts">
  import { onMount } from "svelte";
  import { questions, decide, remembered, forget, fences, bundles, type Question, type Remembered, type Fence, type Scope } from "../lib/api";
  import { commandLine } from "../lib/policy";
  import { toolOf } from "../lib/capabilities";
  import { carriers, grouped, matches, gist, upstream, type Group } from "../lib/approvals";
  import { tagColour } from "../lib/tagcolor";
  import FenceLine from "../components/FenceLine.svelte";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list = $state<Question[] | null>(null);
  let reasons: Record<string, string> = $state({});
  let busy = $state("");
  let error = $state("");
  let rules = $state<Remembered[] | null>(null);
  let notice = $state("");
  // the rules that always ask or always refuse, whatever was answered here
  let fixed: Fence[] | null = $state.raw(null);
  // the tags that give each tool, named on its group and found by the filter
  let tagsOf: Map<string, string[]> = $state.raw(new Map());

  // what narrows both lists: an agent, a tag, or any text of the request
  let filter = $state("");
  const filtering = $derived(filter.trim() !== "");
  // the groups opened or closed by a click; one never clicked is open only
  // while the lists are filtered
  let opened: Record<string, boolean> = $state({});
  const isOpen = (key: string) => opened[key] ?? filtering;
  const toggle = (key: string) => (opened[key] = !isOpen(key));
  // the rows whose whole request is shown
  let shown: Record<string, boolean> = $state({});

  async function load() {
    try {
      list = await questions();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the questions.";
    }
  }

  // why a section could not load; each section loads on its own, so one
  // failing never leaves another waiting
  let rulesError = $state("");
  let fixedError = $state("");
  const why = (err: unknown, fallback: string) => (err instanceof Error ? err.message : fallback);

  async function loadRules() {
    await Promise.all([
      remembered()
        .then((r) => {
          rules = r.rules;
          rulesError = "";
        })
        .catch((err) => {
          onLost(err);
          rulesError = why(err, "Could not load the remembered approvals.");
        }),
      fences()
        .then((f) => {
          fixed = f;
          fixedError = "";
        })
        .catch((err) => {
          onLost(err);
          fixedError = why(err, "Could not load the rules.");
        }),
    ]);
  }

  onMount(() => {
    load();
    loadRules();
    bundles()
      .then((b) => (tagsOf = carriers(b)))
      .catch(onLost);
    // a question is asked while the page is open; look again every few seconds
    const timer = setInterval(load, 3000);
    return () => clearInterval(timer);
  });

  // The question's text ends with how to answer it in chat; here the buttons
  // are the answer.
  const asked = (text: string) =>
    text
      .split("\n")
      .filter((l) => !l.startsWith("answer:"))
      .join("\n");

  async function answer(q: Question, decision: "allow" | "always" | "deny", scope: Scope = "") {
    busy = q.id;
    error = "";
    try {
      await decide(q.id, decision, decision === "deny" ? (reasons[q.id] || "").trim() : "", scope);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not answer.";
    } finally {
      busy = "";
      await load();
      if (decision === "always") await loadRules();
    }
  }

  // what is the approval as it reads: the input it allows, the command, or
  // the pattern when it is not one input
  const what = (r: Remembered) => (r.command ? commandLine(r.command) : r.input ?? r.match ?? "");

  // what a scoped approval covers beyond what it shows
  const scopeNote: Record<string, string> = { any: "with any arguments" };
  const note = (r: Remembered) => (r.command ? (r.scope ? scopeNote[r.scope] : "") : r.input ? "" : "any request matching this pattern");

  // a remembered approval has no id; it is what it remembers
  const ruleKey = (r: Remembered) => JSON.stringify([r.tool, r.command ?? null, r.scope ?? "", r.input ?? null, r.match ?? null]);

  async function revoke(r: Remembered) {
    if (!confirm(`Take back the approval of ${toolOf(r)}? The next such call is asked again.`)) return;
    busy = "rule" + ruleKey(r);
    error = "";
    notice = "";
    try {
      const c = await forget(r);
      notice = c.changed ? `Taken back: the next such request to use ${toolOf(r)} asks you again.` : "It was already gone.";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not take it back.";
    } finally {
      busy = "";
      await loadRules();
    }
  }

  const waiting = $derived(
    grouped(
      (list ?? []).filter((q) => matches(filter, [q.agent, q.tool, toolOf(q), ...(tagsOf.get(q.tool) ?? []), q.text])),
      tagsOf,
    ),
  );
  const allowed = $derived(
    grouped(
      (rules ?? []).filter((r) => matches(filter, [r.tool, toolOf(r), ...(tagsOf.get(r.tool) ?? []), what(r), note(r)])),
      tagsOf,
    ),
  );
  const count = (gs: Group<unknown>[]) => gs.reduce((n, g) => n + g.items.length, 0);
</script>

{#snippet header(g: Group<{ tool: string }>, key: string, noun: string)}
  <button type="button" class="flex w-full cursor-pointer items-center gap-2 rounded-field px-2 py-1.5 text-left hover:bg-base-200" aria-expanded={isOpen(key)} onclick={() => toggle(key)}>
    <span class={["inline-block w-3 shrink-0 text-xs opacity-60 transition-transform", isOpen(key) && "rotate-90"]} aria-hidden="true">▶</span>
    <span class="wrap-any min-w-0 font-semibold" title={g.server ? "tools from " + g.label : g.items[0].tool}>{g.label}</span>
    {#if g.tags.length}
      <span class="flex min-w-0 flex-wrap gap-1" title="the tags that give these tools">
        {#each g.tags as t (t)}<span class={["rounded-full px-2 py-0.5 text-xs font-semibold text-white", tagColour(t)]}>{t}</span>{/each}
      </span>
    {/if}
    <span class="d-badge d-badge-sm d-badge-ghost ms-auto shrink-0">{g.items.length} {noun}</span>
  </button>
{/snippet}

<section class="flex flex-col gap-6">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Approvals</h1>
    <p class="mt-1 max-w-2xl opacity-70">What your agents are waiting for you to allow, and what they may do without asking.</p>
  </div>

  <label class="d-input w-full max-w-xl">
    <span class="opacity-60" aria-hidden="true">⌕</span>
    <input type="search" class="grow" aria-label="Filter by agent, tag or text" placeholder="Filter by agent, tag or text" bind:value={filter} />
  </label>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  <div class="flex flex-col gap-3">
    <h2 class="text-lg font-semibold">Waiting for you{#if list?.length}<span class="d-badge d-badge-warning d-badge-sm ms-2 align-middle">{list.length}</span>{/if}</h2>
    {#if list === null}
      {#if !error}<div class="flex justify-center py-6"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
    {:else if list.length === 0}
      <div class="d-card d-card-border bg-base-100"><div class="d-card-body p-4 opacity-70">Nothing is waiting. A question appears here as soon as an agent asks, and waits until you answer or it times out.</div></div>
    {:else if waiting.length === 0}
      <p class="text-sm opacity-70">Nothing waiting matches the filter.</p>
    {:else}
      <ul class="flex flex-col gap-2">
        {#each waiting as g (g.key)}
          {@const key = "q:" + g.key}
          <li class="d-card d-card-border border-warning bg-base-100 shadow-xs">
            <div class="p-2">
              {@render header(g, key, "waiting")}
              {#if isOpen(key)}
                <ul class="divide-y divide-base-300 px-2">
                  {#each g.items as q (q.id)}
                    <li class="flex flex-col gap-2 py-2">
                      <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                        <button type="button" class="flex min-w-0 flex-1 basis-64 cursor-pointer items-baseline gap-2 text-left" aria-expanded={!!shown[q.id]} title="Show the whole request" onclick={() => (shown[q.id] = !shown[q.id])}>
                          <span class="shrink-0 font-semibold">{q.agent}</span>
                          {#if g.server}<span class="shrink-0 text-sm opacity-70" title={q.tool}>{upstream(q.tool)?.name}</span>{/if}
                          <code class="min-w-0 truncate text-sm opacity-80">{gist(q.text)}</code>
                          <span class="ms-auto shrink-0 text-xs opacity-60">{new Date(q.asked).toLocaleTimeString()}</span>
                        </button>
                        <div class="flex flex-wrap items-center gap-1">
                          <button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy} onclick={() => answer(q, "allow")}>Allow once</button>
                          {#if q.binaries?.length}
                            <button class="d-btn d-btn-xs d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always")} title="Remember exactly this command">Always: exactly this</button>
                            <button class="d-btn d-btn-xs d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always", "any")} title="Remember these programs with any arguments">Always: {q.binaries.join(", ")}, any arguments</button>
                          {:else}
                            <button class="d-btn d-btn-xs d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always")}>Always allow</button>
                          {/if}
                          <button class="d-btn d-btn-xs d-btn-outline d-btn-error" disabled={!!busy} title={reasons[q.id]?.trim() ? "Deny, with the reason given" : "Deny; show the request to give a reason"} onclick={() => answer(q, "deny")}>Deny</button>
                        </div>
                      </div>
                      {#if shown[q.id]}
                        <pre class="wrap-any max-h-72 overflow-auto rounded-field bg-base-200 p-3 text-sm whitespace-pre-wrap">{asked(q.text)}</pre>
                        <div class="flex flex-wrap items-center gap-2">
                          <input class="d-input d-input-sm min-w-48 flex-1" aria-label="Reason to deny" placeholder="why not, if you deny (optional, the agent reads it)" bind:value={reasons[q.id]} />
                          <span class="text-xs opacity-60">{q.id}</span>
                        </div>
                      {/if}
                    </li>
                  {/each}
                </ul>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {/if}
  </div>

  <div class="d-card d-card-border bg-base-100">
    <div class="d-card-body gap-3 p-5">
      <h2 class="d-card-title text-lg">Allowed without asking</h2>
      <p class="text-sm opacity-70">Each "Always allow" answer, for every agent. Take one back and the next such request asks you again.</p>
      {#if rulesError}
        <div class="d-alert d-alert-error d-alert-soft" role="alert">{rulesError}</div>
      {:else if rules === null}
        <span class="d-loading d-loading-dots d-loading-sm opacity-60"></span>
      {:else if rules.length === 0}
        <p class="text-sm opacity-70">Nothing yet.</p>
      {:else if allowed.length === 0}
        <p class="text-sm opacity-70">No approval matches the filter.</p>
      {:else}
        {#if filtering}<p class="text-xs opacity-60">{count(allowed)} of {rules.length} shown.</p>{/if}
        <ul class="flex flex-col gap-1">
          {#each allowed as g (g.key)}
            {@const key = "r:" + g.key}
            <li class="rounded-box border border-base-300">
              {@render header(g, key, "allowed")}
              {#if isOpen(key)}
                <ul class="divide-y divide-base-300 px-2 pb-1">
                  {#each g.items as r, i (i)}
                    {@const k = ruleKey(r)}
                    <li class="flex flex-col gap-1 py-2 text-sm">
                      <div class="flex items-center gap-2">
                        <button type="button" class="flex min-w-0 flex-1 cursor-pointer items-baseline gap-2 text-left" aria-expanded={!!shown[k]} title="Show all of it" onclick={() => (shown[k] = !shown[k])}>
                          {#if g.server}<span class="shrink-0 opacity-70" title={r.tool}>{upstream(r.tool)?.name}</span>{/if}
                          <code class="min-w-0 truncate">{what(r)}</code>
                          {#if note(r)}<span class="shrink-0 text-xs opacity-70">{note(r)}</span>{/if}
                        </button>
                        <button class="d-btn d-btn-xs d-btn-ghost shrink-0 text-error" disabled={!!busy} onclick={() => revoke(r)}>{busy === "rule" + k ? "Taking back…" : "Take back"}</button>
                      </div>
                      {#if shown[k]}
                        <code class="wrap-any block rounded-field bg-base-200 p-2 whitespace-pre-wrap" title={r.command ? JSON.stringify(r.command) : r.match}>{what(r)}</code>
                      {/if}
                    </li>
                  {/each}
                </ul>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  </div>

  <div class="d-card d-card-border bg-base-100">
    <div class="d-card-body gap-3 p-5">
      <h2 class="d-card-title text-lg">Always asked, or never allowed</h2>
      <p class="text-sm opacity-70">
        These hold whatever was answered above, for the operator too. They are set in this node's policy and on tags, not here. Commands a tag never runs are on the
        <a class="d-link" href="#/access">People</a> page, with these.
      </p>
      {#if fixedError}
        <div class="d-alert d-alert-error d-alert-soft" role="alert">{fixedError}</div>
      {:else if fixed === null}
        <span class="d-loading d-loading-dots d-loading-sm opacity-60"></span>
      {:else if fixed.length === 0}
        <p class="text-sm opacity-70">No rules.</p>
      {:else}
        <ul class="flex flex-col gap-2">
          {#each fixed as f, i (i)}
            <li class="rounded-box border border-base-300 p-3"><span class="wrap-any font-medium">{toolOf(f)}</span><FenceLine fence={f} /></li>
          {/each}
        </ul>
      {/if}
    </div>
  </div>
</section>
