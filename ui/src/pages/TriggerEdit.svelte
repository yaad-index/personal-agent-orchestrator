<script lang="ts">
  import { onMount } from "svelte";
  import { getTask, getTrigger, setTrigger, type SignalKind, type Trigger } from "../lib/api";
  import { hasSchedule, withSchedule } from "../lib/triggers";
  import { list } from "../lib/tasks";
  import { copyName, triggerName } from "../lib/route";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";
  import TagPicker from "../components/TagPicker.svelte";
  import ProfilePicker from "../components/ProfilePicker.svelte";

  // name is the trigger changed; empty for a new one. A new one may be filled
  // in from a task, saved as a template, or from a trigger it duplicates.
  let {
    name = "",
    fromTask = "",
    copy = "",
    onLost,
  }: { name?: string; fromTask?: string; copy?: string; onLost: (err: unknown) => void } = $props();
  let tname = $state("");
  // a template is always run by hand; it may also take an outside call with
  // its key, and may also have a schedule
  let callKey = $state(false);
  // whether it was loaded with a key, to say what turning it off does
  let hadKey = $state(false);
  let scheduled = $state(false);
  let schedule = $state<"every" | "daily" | "weekly">("daily");
  let every = $state("24h");
  let daily = $state("09:00");
  // a weekly schedule is a day and a time of day
  const days = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];
  let weekday = $state("Mon");
  let weektime = $state("09:00");
  let fires = $state<"task" | "reminder">("task");
  let title = $state("");
  let description = $state("");
  let done = $state("");
  let tags = $state<string[]>([]);
  let profile = $state("");
  let how = $state("");
  let stillAsk = $state(false);
  let allowDuplicates = $state(false);
  let tools = $state("");
  let scripts = $state("");
  let secret = $state("");
  // no field here for these: saving keeps them as loaded
  let checkout = $state("");
  let priority = $state("");
  let notify = $state("");
  // More options starts open when a copy fills any of them in
  let more = $state(false);
  let busy = $state(false);
  let error = $state("");
  // a new call trigger's key, shown this once
  let key = $state("");
  // set once the operator tries to save it with something still missing
  let tried = $state(false);
  const timeLacks = $derived(
    !scheduled
      ? false
      : schedule === "every"
        ? !every.trim()
        : schedule === "weekly"
          ? !weektime.trim()
          : !daily.trim(),
  );
  const task = $derived(fires === "task");
  const lacks = $derived(
    lacking([
      [!name && !tname.trim(), { name: "a name", id: "g-name" }],
      [timeLacks, { name: "when it fires", id: "g-when" }],
      [!task && !notify.trim(), { name: "the message", id: "g-notify" }],
      [task && !title.trim(), { name: "a title", id: "g-title" }],
      [task && !description.trim(), { name: "what to do", id: "g-desc" }],
      [task && !done.trim(), { name: "when it is done", id: "g-done" }],
      [task && tags.length === 0, { name: "a tag", id: "g-tags" }],
    ]),
  );

  onMount(async () => {
    if (fromTask) return fillFromTask();
    if (!name && !copy) return;
    try {
      const t = await getTrigger(name || copy);
      tname = name ? t.name : copyName(t.name);
      callKey = t.signal.kind === "call";
      hadKey = !!name && callKey;
      scheduled = hasSchedule(t.signal);
      schedule = t.signal.every ? "every" : t.signal.weekly ? "weekly" : "daily";
      every = t.signal.every || "24h";
      daily = t.signal.daily || "09:00";
      if (t.signal.weekly) {
        const [d, at] = t.signal.weekly.split(" ");
        weekday = days.find((x) => x.toLowerCase() === d.toLowerCase()) ?? "Mon";
        weektime = at ?? "09:00";
      }
      fires = t.notify ? "reminder" : "task";
      notify = t.notify ?? "";
      title = t.task?.title ?? "";
      description = t.task?.description ?? "";
      done = t.task?.done ?? "";
      tags = t.task?.tags ?? [];
      profile = t.task?.profile ?? "";
      how = t.task?.how ?? "";
      stillAsk = t.task?.still_ask ?? false;
      allowDuplicates = t.task?.allow_duplicates ?? false;
      tools = (t.task?.attachments?.tools ?? []).join(", ");
      scripts = (t.task?.attachments?.scripts ?? []).join(", ");
      secret = t.task?.attachments?.secret ?? "";
      checkout = t.task?.attachments?.checkout ?? "";
      priority = t.task?.priority ?? "";
      more = !!(how || tools || scripts || secret || checkout || priority);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the template.";
    }
  });

  // fillFromTask makes a template of a task: a trigger fired by hand that
  // makes the task again each time.
  async function fillFromTask() {
    try {
      const t = await getTask(fromTask);
      tname = triggerName(t.title);
      callKey = false;
      scheduled = false;
      fires = "task";
      title = t.title;
      description = t.description;
      done = t.done;
      tags = [...t.tags];
      profile = t.profile ?? "";
      how = t.how ?? "";
      stillAsk = t.still_ask ?? false;
      allowDuplicates = false;
      tools = (t.attachments?.tools ?? []).join(", ");
      scripts = (t.attachments?.scripts ?? []).join(", ");
      secret = t.attachments?.secret ?? "";
      checkout = t.attachments?.checkout ?? "";
      priority = t.priority ?? "";
      more = !!(how || tools || scripts || secret || checkout || priority);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the task.";
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (lacks.length) {
      tried = true;
      showFirst(lacks);
      return;
    }
    const kind: SignalKind = callKey ? "call" : "manual";
    const at =
      schedule === "every"
        ? { every: every.trim() }
        : schedule === "weekly"
          ? { weekly: `${weekday} ${weektime.trim()}` }
          : { daily: daily.trim() };
    const t: Trigger = {
      name: (name || tname).trim(),
      signal: withSchedule({ kind }, scheduled ? at : null),
    };
    if (fires === "reminder") t.notify = notify.trim();
    else {
      const attachments = {
        tools: list(tools),
        scripts: list(scripts),
        secret: secret.trim() || undefined,
        checkout: checkout || undefined,
      };
      t.task = {
        title: title.trim(),
        description: description.trim(),
        done: done.trim(),
        tags,
        profile,
        how: how.trim() || undefined,
        attachments:
          attachments.tools.length || attachments.scripts.length || attachments.secret || attachments.checkout
            ? attachments
            : undefined,
        still_ask: stillAsk || undefined,
        allow_duplicates: allowDuplicates || undefined,
        priority: priority || undefined,
      };
    }
    busy = true;
    error = "";
    try {
      const r = await setTrigger(t);
      if (r.key) key = r.key;
      else location.hash = "#/triggers/" + encodeURIComponent(r.trigger.name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not save the template.";
    } finally {
      busy = false;
    }
  }
</script>

{#snippet field(id: string, label: string, hint = "")}
  <label class="mt-2 flex flex-col text-sm font-medium" for={id}>{label}{#if hint}<span class="font-normal opacity-70">{hint}</span>{/if}</label>
{/snippet}

<section class="flex flex-col gap-5">
  <a class="d-link d-link-hover text-sm opacity-80" href={name ? "#/triggers/" + encodeURIComponent(name) : "#/tasks"}>← {name || "Tasks"}</a>
  <div>
    <h1 class="text-2xl font-bold tracking-tight">{name ? `Change ${name}` : fromTask ? "Save as template" : "New template"}</h1>
    {#if fromTask}
      <p class="mt-1 max-w-3xl opacity-70">
        A template waits on the Tasks page until you run it, and makes this task again each time. Give it a schedule to also run it on its own. Filled in from <a class="d-link" href={"#/tasks/" + encodeURIComponent(fromTask)}>the task</a>; nothing is saved until you save it.
      </p>
    {:else if copy}
      <p class="mt-1 opacity-70">Filled in from <a class="d-link" href={"#/triggers/" + encodeURIComponent(copy)}>{copy}</a>; nothing is saved until you save it.</p>
    {/if}
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if key}
    <div class="flex flex-col gap-2 rounded-box border-l-4 border-info bg-info/10 p-4 text-sm">
      <p><strong>Saved. Its key, shown this once.</strong> pao keeps only a hash of it, so store it where the calling system reads it now.</p>
      <code class="wrap-any block rounded-field bg-base-100 p-2 font-mono">{key}</code>
      <p class="text-xs opacity-80">The other system starts it with <code>POST /v1/signal/{tname}</code> and the header <code>Authorization: Bearer &lt;key&gt;</code>; the body is the note for the task.</p>
      <a class="d-btn d-btn-sm d-btn-primary self-start" href={"#/triggers/" + encodeURIComponent(tname)}>Done</a>
    </div>
  {:else}
    <form class="flex flex-col gap-5" novalidate onsubmit={save}>
      <div class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-2 p-5">
          <h2 class="d-card-title text-lg">How it starts</h2>
          <p class="text-sm">By hand, any time, with <strong>Run now</strong>.</p>
          <label class="flex items-center gap-2 text-sm"><input class="d-checkbox d-checkbox-sm" type="checkbox" bind:checked={callKey} /> Also when another system calls pao with its key</label>
          {#if hadKey && !callKey}<p class="ml-6 text-xs text-warning">Saving without this ends its key: a call with it starts nothing from then on.</p>{/if}
          <div class="mt-2 flex flex-col gap-2 rounded-box border border-base-300 p-3" id="g-schedule">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h3 class="text-sm font-semibold">Schedule</h3>
              {#if scheduled}
                <button class="d-btn d-btn-xs d-btn-ghost d-btn-error" type="button" onclick={() => (scheduled = false)}>Remove schedule</button>
              {:else}
                <button class="d-btn d-btn-xs d-btn-outline" type="button" onclick={() => (scheduled = true)}>Add a schedule</button>
              {/if}
            </div>
            {#if scheduled}
              <div class="flex flex-wrap items-center gap-2">
                <select class="d-select d-select-sm w-auto" aria-label="Schedule" bind:value={schedule}>
                  <option value="daily">every day at</option>
                  <option value="weekly">every week on</option>
                  <option value="every">every</option>
                </select>
                {#if schedule === "daily"}
                  <input class="d-input d-input-sm w-28" id="g-when" aria-label="Time of day" bind:value={daily} placeholder="HH:MM" required />
                {:else if schedule === "weekly"}
                  <select class="d-select d-select-sm w-auto" aria-label="Day of the week" bind:value={weekday}>
                    {#each days as d (d)}<option value={d}>{d}</option>{/each}
                  </select>
                  <span class="text-sm">at</span>
                  <input class="d-input d-input-sm w-28" id="g-when" aria-label="Time of day" bind:value={weektime} placeholder="HH:MM" required />
                {:else}
                  <input class="d-input d-input-sm w-28" id="g-when" aria-label="Interval" bind:value={every} placeholder="e.g. 6h, 30m" required />
                {/if}
              </div>
              <p class="text-xs opacity-70">In this node's time zone, looked at about once a minute: it may come a minute or two late. A schedule added or changed counts from when it is saved.</p>
            {:else}
              <p class="text-xs opacity-70">None: it starts only by hand{callKey ? " or by a call" : ""}. With a schedule it also starts on its own, and is listed with the scheduled templates.</p>
            {/if}
          </div>
        </div>
      </div>

      <div class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-1 p-5">
          <h2 class="d-card-title text-lg">What it does</h2>
          <label class="flex items-center gap-2 text-sm"><input class="d-radio d-radio-sm" type="radio" bind:group={fires} value="task" /> Makes a task for an agent</label>
          <label class="flex items-center gap-2 text-sm"><input class="d-radio d-radio-sm" type="radio" bind:group={fires} value="reminder" /> Reminds me, with no agent involved</label>
          {#if fires === "reminder"}
            {@render field("g-notify", "The reminder")}
            <textarea class="d-textarea w-full" id="g-notify" rows="3" bind:value={notify} required></textarea>
          {:else}
            {@render field("g-title", "Title")}
            <input class="d-input w-full" id="g-title" bind:value={title} required />
            {@render field("g-desc", "What to do")}
            <textarea class="d-textarea w-full font-mono" id="g-desc" rows="5" bind:value={description} required></textarea>
            {@render field("g-done", "Done when", "What the agent reports as met when it is finished.")}
            <textarea class="d-textarea w-full font-mono" id="g-done" rows="3" bind:value={done} required></textarea>
            <div class="mt-2">
              <ProfilePicker bind:value={profile} {onLost} />
              <TagPicker bind:value={tags} id="g-tags" mode="held" legend="Task tags" {onLost} />
            </div>
            <label class="mt-3 flex items-center gap-2 text-sm"><input class="d-checkbox d-checkbox-sm" type="checkbox" bind:checked={stillAsk} /> Ask me before every action of its tasks, even where they could go ahead on their own</label>
            <label class="mt-3 flex items-center gap-2 text-sm"><input class="d-checkbox d-checkbox-sm" type="checkbox" bind:checked={allowDuplicates} /> Allow multiple active tasks for the same target</label>
            <details class="d-collapse d-collapse-arrow mt-3 border border-base-300" bind:open={more}>
              <summary class="d-collapse-title text-sm font-medium">More options</summary>
              <div class="d-collapse-content flex flex-col gap-1">
                {@render field("g-how", "How (optional)", "The skill, tool or template it is done with.")}
                <input class="d-input w-full" id="g-how" bind:value={how} />
                {@render field("g-tools", "Other tools it uses (optional)", "Comma-separated.")}
                <input class="d-input w-full" id="g-tools" bind:value={tools} />
                {@render field("g-scripts", "Scripts it runs (optional)", "Comma-separated.")}
                <input class="d-input w-full" id="g-scripts" bind:value={scripts} />
                {@render field("g-secret", "Secret it needs (optional)", "Its name only, never its value.")}
                <input class="d-input w-full" id="g-secret" bind:value={secret} autocomplete="off" />
                {#if checkout || priority}
                  <dl class="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
                    {#if checkout}<dt class="opacity-70">Checks out</dt><dd class="wrap-any font-mono">{checkout}</dd>{/if}
                    {#if priority}<dt class="opacity-70">Priority</dt><dd>{priority}</dd>{/if}
                  </dl>
                  <p class="text-xs opacity-70">These are not changed here; saving keeps them as they are.</p>
                {/if}
              </div>
            </details>
          {/if}
        </div>
      </div>

      <div class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-1 p-5">
          {@render field("g-name", "Its name", "Lowercase letters, digits, - or _. It is how pao and other systems refer to it.")}
          <input class="d-input w-full" id="g-name" bind:value={tname} required disabled={!!name} placeholder="e.g. morning-report" />
          <div class="mt-4 flex flex-wrap items-center gap-3">
            <button class="d-btn d-btn-primary" type="submit" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
            {#if lacks.length}<p class={["text-sm", tried ? "text-error" : "opacity-70"]} role="status">{stillNeeded(lacks)}</p>{/if}
          </div>
        </div>
      </div>
    </form>
  {/if}
</section>
