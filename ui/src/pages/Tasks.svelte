<script lang="ts">
  import { onMount } from "svelte";
  import { tasks, triggers, fireTrigger, resumeTrigger, promoteTask, retryTask, dismissTask, bundles, fences, type Task, type Trigger } from "../lib/api";
  import { terminal, warns, blockingComment, needsAttention, retryable, statusText } from "../lib/tasks";
  import { grouped, scheduleText } from "../lib/triggers";
  import TagChip from "../components/TagChip.svelte";
  import { tagRules } from "../lib/tagrules";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let all = $state<Task[] | null>(null);
  let starters = $state<Trigger[] | null>(null);
  let error = $state("");
  let notice = $state("");
  let busy = $state("");
  // the task a by-hand start just made, linked from the notice
  let made = $state("");
  // a payload for each run-now start, by template name
  let payloads = $state<Record<string, string>>({});
  // the tab shown
  let tab = $state<"tasks" | "drafts" | "templates" | "ended" | "attention">("tasks");
  // the chips' deny and ask marks; the page works without them
  let marks: Map<string, { deny: boolean; ask: boolean }> = $state.raw(new Map());
  onMount(() => {
    Promise.all([bundles(), fences()])
      .then(([bs, fs]) => (marks = new Map(bs.map((b) => [b.name, tagRules(b, fs)]))))
      .catch(onLost);
  });

  const newest = (a: Task, b: Task) => b.updated.localeCompare(a.updated);
  const needs = (t: Task) => warns(t.status) || !!t.unaccepted;
  // a draft is kept apart from the live queue: it is handed out to no one
  // until it is promoted (ADR-0115 point 6)
  const open = $derived((all ?? []).filter((t) => !terminal(t.status) && t.status !== "draft").sort(newest));
  const drafts = $derived((all ?? []).filter((t) => t.status === "draft").sort(newest));
  // an abnormal end is kept out of the finished pile: failed, canceled and
  // stuck tasks are listed on their own, with a count in the tab
  const attention = $derived((all ?? []).filter((t) => needsAttention(t)).sort(newest));
  const ended = $derived((all ?? []).filter((t) => terminal(t.status) && !needsAttention(t)).sort(newest));
  const asking = $derived(open.filter(needs));
  const going = $derived(open.filter((t) => !needs(t)));
  // one kind of template, each run now by hand, by an outside call where it
  // has a key, and on its schedule where it has one: grouped by the schedule
  const groups = $derived(grouped(starters ?? []));

  // the tasks and the triggers load on their own: one failing shows its
  // error and leaves the other in place, never a page that waits forever
  async function load() {
    const failed = (what: string, keep: () => void) => (err: unknown) => {
      onLost(err);
      keep();
      error = err instanceof Error ? `${what}: ${err.message}` : `Could not load the ${what}.`;
    };
    await Promise.all([
      tasks()
        .then((t) => (all = t))
        .catch(failed("tasks", () => (all ??= []))),
      triggers()
        .then((t) => (starters = t))
        .catch(failed("templates", () => (starters ??= []))),
    ]);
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
      if (task.duplicate) return "A task for this target is already active.";
      return t.notify ? "The reminder was sent." : `Ran ${t.task?.title ?? t.name} now.`;
    });

  const promote = (t: Task) =>
    run("promote" + t.id, async () => {
      await promoteTask(t.id);
      return `Promoted ${t.title}: it will be handed out.`;
    });

  const retry = (t: Task) =>
    run("retry" + t.id, async () => {
      await retryTask(t.id);
      return `Retrying ${t.title}: it is open and will be handed out again.`;
    });

  const dismiss = (t: Task) =>
    run("dismiss" + t.id, async () => {
      await dismissTask(t.id);
      return `Dismissed ${t.title}: it no longer needs attention.`;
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

{#snippet chips(tags: string[])}
  {#each tags as t (t)}<TagChip name={t} deny={marks.get(t)?.deny} ask={marks.get(t)?.ask} />{/each}
{/snippet}

{#snippet retryButton(t: Task)}
  {#if retryable(t.status)}<button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy} onclick={() => retry(t)}>{busy === "retry" + t.id ? "Retrying…" : "Retry"}</button>{/if}
{/snippet}

{#snippet taskCard(t: Task)}
  <li class="d-card d-card-border bg-base-100 shadow-xs">
    <div class="d-card-body gap-2 p-4">
      <div class="flex items-start justify-between gap-2">
        <a class="wrap-any min-w-0 font-semibold hover:underline" href={href(t.id)}>{t.title}</a>
        <span class={["d-badge d-badge-sm shrink-0", warns(t.status) ? "d-badge-warning" : terminal(t.status) ? "d-badge-ghost" : "d-badge-info d-badge-soft"]}>
          {statusText(t.status, t.assignee)}
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-1.5">
        {@render chips(t.tags)}
        {#if blockingComment(t)}<p class="wrap-any w-full whitespace-pre-wrap">{blockingComment(t)}</p>{/if}
        {#if t.dismissed && !terminal(t.status)}<span class="d-badge d-badge-sm d-badge-ghost">Dismissed</span>{/if}
        {@render retryButton(t)}
        {#if t.unaccepted}<a class="d-badge d-badge-sm d-badge-warning" href={href(t.id)} title="An agent wrote part of it: every action asks you until you accept it">not accepted</a>
        {:else if t.still_ask}<span class="d-badge d-badge-sm d-badge-ghost" title="Asks you before every action">asks first</span>{/if}
      </div>
      <div class="flex flex-wrap gap-x-2 text-xs opacity-60">
        {#if t.trigger}<a class="d-link" href={triggerHref(t.trigger)}>{t.trigger}</a>{:else if t.maker}<span>by {maker(t.maker)}</span>{/if}
        <span>{when(t.updated)}</span>
      </div>
    </div>
  </li>
{/snippet}

<section class="flex flex-col gap-4">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Tasks</h1>
      <div class="mt-2 flex flex-wrap gap-2">
        <a class="d-btn d-btn-primary d-btn-sm" href="#/tasks/new">New task</a>
        <a class="d-btn d-btn-outline d-btn-sm" href="#/triggers/new">New template</a>
        <button class="d-btn d-btn-ghost d-btn-sm" onclick={() => ((error = ""), load())}>Refresh</button>
      </div>
    </div>
    <div role="tablist" class="d-tabs d-tabs-box d-tabs-sm">
      {#if attention.length}
        <button role="tab" class={["d-tab text-error", tab === "attention" && "d-tab-active"]} aria-selected={tab === "attention"} onclick={() => (tab = "attention")}>Needs attention <span class="d-badge d-badge-error d-badge-sm ms-1">{attention.length}</span></button>
      {/if}
      <button role="tab" class={["d-tab", tab === "tasks" && "d-tab-active"]} aria-selected={tab === "tasks"} onclick={() => (tab = "tasks")}>Open <span class="ms-1 opacity-60">{open.length}</span></button>
      <button role="tab" class={["d-tab", tab === "drafts" && "d-tab-active"]} aria-selected={tab === "drafts"} onclick={() => (tab = "drafts")}>Drafts <span class="ms-1 opacity-60">{drafts.length}</span></button>
      <button role="tab" class={["d-tab", tab === "templates" && "d-tab-active"]} aria-selected={tab === "templates"} onclick={() => (tab = "templates")}>Templates <span class="ms-1 opacity-60">{(starters ?? []).length}</span></button>
      <button role="tab" class={["d-tab", tab === "ended" && "d-tab-active"]} aria-selected={tab === "ended"} onclick={() => (tab = "ended")}>Ended <span class="ms-1 opacity-60">{ended.length}</span></button>
    </div>
  </div>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}{#if made}{" "}<a class="d-link" href={href(made)}>Open the task</a>{/if}</div>{/if}

  {#if all !== null && attention.length && tab !== "attention"}
    <div class="d-alert d-alert-error d-alert-soft" role="alert">
      <span>{attention.length === 1 ? "1 task failed, was canceled, is blocked or has gone quiet." : `${attention.length} tasks failed, were canceled, are blocked or have gone quiet.`}</span>
      <button class="d-btn d-btn-xs d-btn-error" onclick={() => (tab = "attention")}>Review</button>
    </div>
  {/if}

  {#if all === null || starters === null}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else if tab === "tasks"}
    {#if asking.length}
      <h2 class="text-sm font-semibold">Needs you</h2>
      <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{#each asking as t (t.id)}{@render taskCard(t)}{/each}</ul>
    {/if}
    {#if asking.length && going.length}<h2 class="text-sm font-semibold">Under way</h2>{/if}
    {#if going.length}
      <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{#each going as t (t.id)}{@render taskCard(t)}{/each}</ul>
    {:else if !asking.length}
      <p class="text-sm opacity-70">No open tasks.</p>
    {/if}
  {:else if tab === "attention"}
    <p class="max-w-3xl text-sm opacity-70">Tasks that failed, were canceled, are blocked or have gone quiet. Retry puts a failed or canceled task back to open to be handed out again; Dismiss removes a task from this list without changing its status; a blocked one is answered on its page, with Add a note or Change it.</p>
    {#if attention.length === 0}
      <p class="text-sm opacity-70">Nothing needs attention.</p>
    {:else}
      <ul class="flex flex-col gap-1.5">
        {#each attention as t (t.id)}
          <li class="flex flex-wrap items-center gap-2 rounded-box border border-error/40 bg-base-100 px-3 py-2 text-sm">
            <span class="d-badge d-badge-sm d-badge-error">{statusText(t.status, t.assignee)}</span>
            <a class="wrap-any min-w-0 font-medium hover:underline" href={href(t.id)}>{t.title}</a>
            {@render chips(t.tags)}
        {#if blockingComment(t)}<p class="wrap-any w-full whitespace-pre-wrap">{blockingComment(t)}</p>{/if}
            <span class="text-xs opacity-60">{when(t.updated)}</span>
            <span class="ms-auto flex gap-1">
              <a class="d-btn d-btn-xs d-btn-ghost" href={href(t.id)}>Open</a>
              {@render retryButton(t)}
              <button class="d-btn d-btn-xs d-btn-ghost" disabled={!!busy} onclick={() => dismiss(t)}>{busy === "dismiss" + t.id ? "Dismissing…" : "Dismiss"}</button>
            </span>
          </li>
        {/each}
      </ul>
    {/if}
  {:else if tab === "drafts"}
    <p class="max-w-3xl text-sm opacity-70">Ideas kept for later. No agent picks a draft up until you promote it, and promoting checks it as a new task.</p>
    {#if drafts.length === 0}
      <p class="text-sm opacity-70">No drafts.</p>
    {:else}
      <ul class="flex flex-col gap-1.5">
        {#each drafts as t (t.id)}
          <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 bg-base-100 px-3 py-2 text-sm">
            <a class="wrap-any min-w-0 font-medium hover:underline" href={href(t.id)}>{t.title}</a>
            {@render chips(t.tags)}
        {#if blockingComment(t)}<p class="wrap-any w-full whitespace-pre-wrap">{blockingComment(t)}</p>{/if}
            {#if t.owner !== "operator"}<span class="text-xs opacity-60">{maker(t.owner)}</span>{/if}
            <span class="text-xs opacity-60">{when(t.updated)}</span>
            <span class="ms-auto flex gap-1">
              <a class="d-btn d-btn-xs d-btn-ghost" href={href(t.id)}>Edit</a>
              <button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy} onclick={() => promote(t)}>{busy === "promote" + t.id ? "Promoting…" : "Promote"}</button>
            </span>
          </li>
        {/each}
      </ul>
    {/if}
  {:else if tab === "templates"}
    <p class="max-w-3xl text-sm opacity-70">One kind of template, started three ways: <strong>Run now</strong> by hand, any time; by another system calling pao with its key, where it has one; and on its schedule, where it has one. Adding or removing a schedule moves a template between the two groups below.</p>

    <section class="flex flex-col gap-3 rounded-box border-2 border-info/40 bg-info/5 p-4" aria-labelledby="scheduled-heading">
      <div class="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="scheduled-heading" class="text-lg font-semibold">Scheduled <span class="ms-1 text-sm font-normal opacity-60">{groups.scheduled.length}</span></h2>
        <p class="text-xs opacity-70">Start on their own at their time, and still run by hand or by a call.</p>
      </div>
      {#if groups.scheduled.length === 0}
        <p class="text-sm opacity-70">No template has a schedule. Add one from a template's Edit.</p>
      {:else}
        <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
          {#each groups.scheduled as t (t.name)}
            <li class="d-card d-card-border bg-base-100 shadow-xs">
              <div class="d-card-body gap-2 p-4">
                <div class="flex items-center gap-2 text-info">
                  <span class="text-base font-bold">{scheduleText(t.signal)}</span>
                  {#if t.state === "paused"}<span class="d-badge d-badge-sm d-badge-warning ms-auto">paused</span>{/if}
                </div>
                <a class="wrap-any min-w-0 font-semibold hover:underline" href={triggerHref(t.name)}>{t.task?.title ?? (t.notify ? `Reminder: ${t.notify}` : t.name)}</a>
                <div class="flex flex-wrap items-center gap-1.5">
                  {@render chips(t.task?.tags ?? [])}
                  {#if t.signal.kind === "call"}<span class="d-badge d-badge-sm d-badge-ghost" title="Another system can also start it with its key">outside call</span>{/if}
                  {#if t.unaccepted}<a class="d-badge d-badge-sm d-badge-warning" href={triggerHref(t.name)} title="Set up by an agent: what it starts asks you until you accept it">not accepted</a>{/if}
                </div>
                <div class="text-xs opacity-60">{t.fired ? `last ran ${when(t.fired)}` : "has not run yet"}</div>
                <div class="flex flex-wrap gap-1">
                  {#if t.state === "paused"}<button class="d-btn d-btn-xs d-btn-outline" disabled={!!busy} onclick={() => resume(t)}>{busy === "resume" + t.name ? "Resuming…" : "Resume"}</button>{/if}
                  <button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy || t.state === "paused"} onclick={() => start(t)}>{busy === "fire" + t.name ? "Running…" : "Run now"}</button>
                  <a class="d-btn d-btn-xs d-btn-ghost" href={triggerHref(t.name) + "/edit"}>Edit schedule</a>
                </div>
              </div>
            </li>
          {/each}
        </ul>
      {/if}
    </section>

    <section class="flex flex-col gap-2" aria-labelledby="unscheduled-heading">
      <div class="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="unscheduled-heading" class="text-lg font-semibold">Unscheduled <span class="ms-1 text-sm font-normal opacity-60">{groups.unscheduled.length}</span></h2>
        <p class="text-xs opacity-70">Run only by hand, or by another system's call with the key.</p>
      </div>
      {#if groups.unscheduled.length === 0}
        <p class="text-sm opacity-70">None. Save one from a task's page with "Save as template", or make a new template.</p>
      {:else}
        <ul class="flex flex-col gap-1.5">
          {#each groups.unscheduled as t (t.name)}
            <li class="flex flex-wrap items-center gap-2 rounded-box border border-base-300 bg-base-100 px-3 py-2 text-sm">
              <a class="wrap-any min-w-0 font-medium hover:underline" href={triggerHref(t.name)}>{t.task?.title ?? (t.notify ? `Reminder: ${t.notify}` : t.name)}</a>
              {@render chips(t.task?.tags ?? [])}
              {#if t.signal.kind === "call"}<span class="d-badge d-badge-sm d-badge-ghost" title="Another system can also start it with its key">outside call</span>{/if}
              {#if t.unaccepted}<a class="d-badge d-badge-sm d-badge-warning" href={triggerHref(t.name)} title="Set up by an agent: what it starts asks you until you accept it">not accepted</a>{/if}
              {#if t.state === "paused"}<span class="d-badge d-badge-sm d-badge-warning">paused</span>{/if}
              <span class="ms-auto flex flex-wrap items-center gap-1">
                {#if !t.notify}<input class="d-input d-input-xs w-40" aria-label={"Note for " + t.name} placeholder="note (optional)" bind:value={payloads[t.name]} />{/if}
                {#if t.state === "paused"}<button class="d-btn d-btn-xs d-btn-outline" disabled={!!busy} onclick={() => resume(t)}>{busy === "resume" + t.name ? "Resuming…" : "Resume"}</button>{/if}
                <button class="d-btn d-btn-xs d-btn-primary" disabled={!!busy || t.state === "paused"} onclick={() => start(t)}>{busy === "fire" + t.name ? "Running…" : "Run now"}</button>
                <a class="d-btn d-btn-xs d-btn-ghost" href={triggerHref(t.name) + "/edit"}>Edit</a>
                <a class="d-btn d-btn-xs d-btn-ghost" href={"#/triggers/new?copy=" + encodeURIComponent(t.name)}>Copy</a>
              </span>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {:else}
    {#if ended.length === 0}
      <p class="text-sm opacity-70">None yet.</p>
    {:else}
      <ul class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{#each ended as t (t.id)}{@render taskCard(t)}{/each}</ul>
    {/if}
  {/if}
</section>
