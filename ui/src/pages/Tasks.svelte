<script lang="ts">
  import { onMount } from "svelte";
  import { tasks, triggers, fireTrigger, resumeTrigger, type Task, type Trigger } from "../lib/api";
  import { terminal, warns, statusText } from "../lib/tasks";
  import { whenText } from "../lib/triggers";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let all = $state<Task[] | null>(null);
  let starters = $state<Trigger[] | null>(null);
  let error = $state("");
  let notice = $state("");
  let busy = $state("");
  // the task a by-hand start just made, linked from the notice
  let made = $state("");
  // a payload for each by-hand start, by trigger name
  let payloads = $state<Record<string, string>>({});

  const newest = (a: Task, b: Task) => b.updated.localeCompare(a.updated);
  const needs = (t: Task) => warns(t.status) || !!t.unaccepted;
  const open = $derived((all ?? []).filter((t) => !terminal(t.status)).sort(newest));
  const ended = $derived((all ?? []).filter((t) => terminal(t.status)).sort(newest));
  const asking = $derived(open.filter(needs));
  const going = $derived(open.filter((t) => !needs(t)));
  // every trigger only the operator starts, a template or a reminder
  const byHand = $derived((starters ?? []).filter((t) => t.signal.kind === "manual"));
  const byThemselves = $derived((starters ?? []).filter((t) => t.signal.kind !== "manual"));

  async function load() {
    try {
      [all, starters] = await Promise.all([tasks(), triggers()]);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the tasks.";
    }
  }

  onMount(load);

  async function run(key: string, what: () => Promise<string>) {
    busy = key;
    error = "";
    notice = "";
    made = "";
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

  const start = (t: Trigger) =>
    run("fire" + t.name, async () => {
      const task = await fireTrigger(t.name, payloads[t.name] ?? "");
      payloads[t.name] = "";
      made = task.id ?? "";
      return t.notify ? "The reminder was sent." : `Started ${t.task?.title ?? t.name}.`;
    });

  const resume = (t: Trigger) =>
    run("resume" + t.name, async () => {
      await resumeTrigger(t.name);
      return `${t.name} runs again.`;
    });

  const href = (id: string) => "#/tasks/" + encodeURIComponent(id);
  const triggerHref = (name: string) => "#/triggers/" + encodeURIComponent(name);
  const when = (iso: string) => new Date(iso).toLocaleString();
  // who made it: an agent is named as itself
  const maker = (m: string) => m.replace(/^agent:/, "");
</script>

{#snippet taskCard(t: Task)}
  <li class="d-card d-card-border bg-base-100 shadow-xs">
    <div class="d-card-body gap-2 p-4">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <a class="wrap-any min-w-0 font-semibold hover:underline" href={href(t.id)}>{t.title}</a>
        <span class={["d-badge d-badge-sm", warns(t.status) ? "d-badge-warning" : terminal(t.status) ? "d-badge-ghost" : "d-badge-info d-badge-soft"]}>
          {statusText(t.status, t.assignee)}
        </span>
      </div>
      {#if t.unaccepted}
        <p class="rounded-field border-l-4 border-warning bg-warning/15 px-2 py-1.5 text-sm">
          An agent wrote part of it and you have not accepted that yet, so every action it takes asks you first.
          <a class="d-link" href={href(t.id)}>Read and accept</a>
        </p>
      {:else if t.still_ask}
        <p class="text-sm opacity-80">Asks you before every action.</p>
      {/if}
      <p class="text-sm opacity-70">
        {#if t.tags.length}Uses what {t.tags.join(", ")} allow{t.tags.length === 1 ? "s" : ""}.{" "}{/if}
        {#if t.trigger}Started by <a class="d-link" href={triggerHref(t.trigger)}>{t.trigger}</a>.{" "}{:else if t.maker}Set up by {maker(t.maker)}.{" "}{/if}
        Updated {when(t.updated)}.
      </p>
    </div>
  </li>
{/snippet}

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Tasks</h1>
      <p class="mt-1 max-w-2xl opacity-70">What your agents are working on, and what starts work by itself.</p>
    </div>
    <div class="flex flex-wrap gap-2">
      <a class="d-btn d-btn-primary d-btn-sm" href="#/tasks/new">New task</a>
      <a class="d-btn d-btn-outline d-btn-sm" href="#/triggers/new">New schedule</a>
      <button class="d-btn d-btn-ghost d-btn-sm" onclick={load}>Refresh</button>
    </div>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}{#if made}{" "}<a class="d-link" href={href(made)}>Open the task</a>{/if}</div>{/if}

  {#if all === null || starters === null}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else}
    {#if asking.length}
      <div class="flex flex-col gap-3">
        <h2 class="text-lg font-semibold">Needs you</h2>
        <ul class="grid gap-3 lg:grid-cols-2">
          {#each asking as t (t.id)}{@render taskCard(t)}{/each}
        </ul>
      </div>
    {/if}

    <div class="flex flex-col gap-3">
      <h2 class="text-lg font-semibold">{asking.length ? "Under way" : "Open tasks"}</h2>
      {#if going.length === 0}
        <div class="d-card d-card-border bg-base-100"><div class="d-card-body p-4 opacity-70">{asking.length ? "Nothing else is open." : "No open tasks."}</div></div>
      {:else}
        <ul class="grid gap-3 lg:grid-cols-2">
          {#each going as t (t.id)}{@render taskCard(t)}{/each}
        </ul>
      {/if}
    </div>

    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-lg">What starts work by itself</h2>
        <p class="text-sm opacity-70">A schedule makes a task, or sends a reminder, at a time. A call from another system can do the same, with the key it was given.</p>
        {#if byThemselves.length === 0}
          <p class="text-sm opacity-70">Nothing starts by itself.</p>
        {:else}
          <ul class="flex flex-col gap-2">
            {#each byThemselves as t (t.name)}
              <li class="flex flex-wrap items-start justify-between gap-2 rounded-box border border-base-300 p-3">
                <div class="min-w-0 text-sm">
                  <div>
                    <span class="font-medium">{whenText(t.signal)}</span>,
                    {#if t.notify}reminds {!t.owner || t.owner === "operator" ? "you" : t.owner}: <span class="wrap-any italic">{t.notify}</span>
                    {:else if t.task}makes the task <span class="wrap-any font-medium">{t.task.title}</span>
                    {:else}does nothing yet{/if}
                  </div>
                  <div class="mt-1 opacity-70">
                    <a class="d-link" href={triggerHref(t.name)}>{t.name}</a>
                    · {#if t.fired}last {when(t.fired)}{#if t.last_task}, <a class="d-link" href={href(t.last_task)}>the task it made</a>{/if}{:else}never yet{/if}
                  </div>
                  {#if t.unaccepted}
                    <p class="mt-1 rounded-field border-l-4 border-warning bg-warning/15 px-2 py-1.5">
                      {t.maker ? maker(t.maker) : "An agent"} set this up and you have not accepted it, so what it starts asks you first.
                      <a class="d-link" href={triggerHref(t.name)}>Read and accept</a>
                    </p>
                  {/if}
                </div>
                <div class="flex items-center gap-2">
                  {#if t.state === "paused"}
                    <span class="d-badge d-badge-sm d-badge-warning">paused</span>
                    <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} onclick={() => resume(t)}>{busy === "resume" + t.name ? "Resuming…" : "Resume"}</button>
                  {/if}
                  <a class="d-btn d-btn-sm d-btn-ghost" href={triggerHref(t.name) + "/edit"}>Change</a>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>

    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-lg">Ready to start by hand</h2>
        <p class="text-sm opacity-70">Tasks saved to run again, and reminders sent only when you ask. Start one, with a note for the task to read if you like. Save another from any task's page with "Save as template".</p>
        {#if byHand.length === 0}
          <p class="text-sm opacity-70">None saved yet.</p>
        {:else}
          <ul class="flex flex-col gap-2">
            {#each byHand as t (t.name)}
              <li class="flex flex-col gap-2 rounded-box border border-base-300 p-3">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <a class="wrap-any min-w-0 font-medium hover:underline" href={triggerHref(t.name)}>{t.task?.title ?? (t.notify ? `Reminder: ${t.notify}` : t.name)}</a>
                  <div class="flex items-center gap-2">
                    {#if t.state === "paused"}
                      <span class="d-badge d-badge-sm d-badge-warning">paused</span>
                      <button class="d-btn d-btn-sm d-btn-outline" disabled={!!busy} onclick={() => resume(t)}>{busy === "resume" + t.name ? "Resuming…" : "Resume"}</button>
                    {/if}
                    {#if t.unaccepted}<span class="d-badge d-badge-sm d-badge-warning">not accepted</span>{/if}
                    <a class="d-btn d-btn-sm d-btn-ghost" href={triggerHref(t.name) + "/edit"}>Change</a>
                    <a class="d-btn d-btn-sm d-btn-ghost" href={"#/triggers/new?copy=" + encodeURIComponent(t.name)}>Duplicate</a>
                  </div>
                </div>
                <div class="flex flex-wrap gap-2">
                  {#if !t.notify}<input class="d-input d-input-sm min-w-0 flex-1" aria-label={"Note for " + t.name} placeholder="a note for the task to read (optional)" bind:value={payloads[t.name]} />{/if}
                  <button class="d-btn d-btn-sm d-btn-primary" disabled={!!busy || t.state === "paused"} onclick={() => start(t)}>{busy === "fire" + t.name ? "Starting…" : "Start"}</button>
                </div>
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </div>

    <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
      <summary class="d-collapse-title font-semibold">Ended tasks ({ended.length})</summary>
      <div class="d-collapse-content">
        {#if ended.length === 0}
          <p class="text-sm opacity-70">None yet.</p>
        {:else}
          <ul class="grid gap-3 lg:grid-cols-2">
            {#each ended as t (t.id)}{@render taskCard(t)}{/each}
          </ul>
        {/if}
      </div>
    </details>
  {/if}
</section>
