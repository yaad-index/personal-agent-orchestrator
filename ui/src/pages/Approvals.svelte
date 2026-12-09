<script lang="ts">
  import { onMount } from "svelte";
  import { questions, decide, remembered, forget, fences, type Question, type Remembered, type Fence, type Scope } from "../lib/api";
  import { commandLine } from "../lib/policy";
  import { toolOf } from "../lib/capabilities";
  import FenceLine from "../components/FenceLine.svelte";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: Question[] | null = $state(null);
  let reasons: Record<string, string> = $state({});
  let busy = $state("");
  let error = $state("");
  let rules: Remembered[] | null = $state(null);
  let notice = $state("");
  // the rules that always ask or always refuse, whatever was answered here
  let fixed: Fence[] | null = $state.raw(null);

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
    // a question is asked while the page is open; look again every few seconds
    const timer = setInterval(load, 3000);
    return () => clearInterval(timer);
  });

  // The question's text ends with how to answer it in chat; here the buttons
  // below are the answer.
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

  async function revoke(r: Remembered, i: number) {
    if (!confirm(`Take back the approval of ${toolOf(r)}? The next such call is asked again.`)) return;
    busy = `rule${i}`;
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
</script>


<section class="flex flex-col gap-6">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Approvals</h1>
    <p class="mt-1 max-w-2xl opacity-70">What your agents are waiting for you to allow, and what they may do without asking.</p>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  <div class="flex flex-col gap-3">
    <h2 class="text-lg font-semibold">Waiting for you</h2>
    {#if list === null}
      {#if !error}<div class="flex justify-center py-6"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
    {:else if list.length === 0}
      <div class="d-card d-card-border bg-base-100"><div class="d-card-body p-4 opacity-70">Nothing is waiting. A question appears here as soon as an agent asks, and waits until you answer or it times out.</div></div>
    {:else}
      <ul class="flex flex-col gap-3">
        {#each list as q (q.id)}
          <li class="d-card d-card-border border-warning bg-base-100 shadow-xs">
            <div class="d-card-body gap-3 p-4">
              <div class="flex flex-wrap items-baseline justify-between gap-2">
                <span class="wrap-any font-semibold" title={q.tool}>{q.agent} asks to use {toolOf(q)}</span>
                <span class="text-xs opacity-60">asked {new Date(q.asked).toLocaleTimeString()} · {q.id}</span>
              </div>
              <pre class="wrap-any max-h-72 overflow-auto rounded-field bg-base-200 p-3 text-sm whitespace-pre-wrap">{asked(q.text)}</pre>
              <div class="flex flex-wrap items-center gap-2">
                <button class="d-btn d-btn-sm d-btn-primary" disabled={!!busy} onclick={() => answer(q, "allow")}>Allow once</button>
                {#if q.binaries?.length}
                  <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always")} title="Remember exactly this command">Always: exactly this</button>
                  <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always", "any")} title="Remember these programs with any arguments">Always: {q.binaries.join(", ")}, any arguments</button>
                {:else}
                  <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} onclick={() => answer(q, "always")}>Always allow</button>
                {/if}
                <input class="d-input d-input-sm min-w-48 flex-1" aria-label="Reason to deny" placeholder="why not (optional, the agent reads it)" bind:value={reasons[q.id]} />
                <button class="d-btn d-btn-sm d-btn-outline d-btn-error" disabled={!!busy} onclick={() => answer(q, "deny")}>Deny</button>
              </div>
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
      {:else}
        <ul class="flex flex-col gap-2">
          {#each rules as r, i (i)}
            <li class="flex flex-wrap items-start justify-between gap-2 rounded-box border border-base-300 p-3">
              <div class="min-w-0 text-sm">
                <div class="wrap-any font-medium" title={r.tool}>{toolOf(r)}</div>
                <code class="wrap-any block whitespace-pre-wrap" title={r.command ? JSON.stringify(r.command) : r.match}>{what(r)}</code>
                {#if !r.command && !r.input}<div class="text-xs opacity-70">any request matching this pattern</div>{/if}
                {#if r.command && r.scope}<div class="text-xs opacity-70">{scopeNote[r.scope]}</div>{/if}
              </div>
              <button class="d-btn d-btn-sm d-btn-ghost text-error" disabled={!!busy} onclick={() => revoke(r, i)}>{busy === `rule${i}` ? "Taking back…" : "Take back"}</button>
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
