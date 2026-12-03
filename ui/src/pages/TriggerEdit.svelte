<script lang="ts">
  import { onMount } from "svelte";
  import { getTask, getTrigger, setTrigger, type SignalKind, type Trigger } from "../lib/api";
  import { list } from "../lib/tasks";
  import { copyName, triggerName } from "../lib/route";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";
  import TagPicker from "../components/TagPicker.svelte";

  // name is the trigger changed; empty for a new one. A new one may be filled
  // in from a task, saved as a template, or from a trigger it duplicates.
  let {
    name = "",
    fromTask = "",
    copy = "",
    onLost,
  }: { name?: string; fromTask?: string; copy?: string; onLost: (err: unknown) => void } = $props();
  let tname = $state("");
  let kind = $state<SignalKind>("time");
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
  let how = $state("");
  let stillAsk = $state(false);
  let tools = $state("");
  let scripts = $state("");
  let secret = $state("");
  let notify = $state("");
  let busy = $state(false);
  let error = $state("");
  // a new call trigger's key, shown this once
  let key = $state("");
  // set once the operator tries to save it with something still missing
  let tried = $state(false);
  const timeLacks = $derived(
    kind !== "time"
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
      kind = t.signal.kind;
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
      how = t.task?.how ?? "";
      stillAsk = t.task?.still_ask ?? false;
      tools = (t.task?.attachments?.tools ?? []).join(", ");
      scripts = (t.task?.attachments?.scripts ?? []).join(", ");
      secret = t.task?.attachments?.secret ?? "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the trigger.";
    }
  });

  // fillFromTask makes a template of a task: a trigger fired by hand that
  // makes the task again each time.
  async function fillFromTask() {
    try {
      const t = await getTask(fromTask);
      tname = triggerName(t.title);
      kind = "manual";
      fires = "task";
      title = t.title;
      description = t.description;
      done = t.done;
      tags = [...t.tags];
      how = t.how ?? "";
      stillAsk = t.still_ask ?? false;
      tools = (t.attachments?.tools ?? []).join(", ");
      scripts = (t.attachments?.scripts ?? []).join(", ");
      secret = t.attachments?.secret ?? "";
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
    const timed =
      schedule === "every"
        ? { kind, every: every.trim() }
        : schedule === "weekly"
          ? { kind, weekly: `${weekday} ${weektime.trim()}` }
          : { kind, daily: daily.trim() };
    const t: Trigger = {
      name: (name || tname).trim(),
      signal: kind === "time" ? timed : { kind },
    };
    if (fires === "reminder") t.notify = notify.trim();
    else {
      const attachments = { tools: list(tools), scripts: list(scripts), secret: secret.trim() || undefined };
      t.task = {
        title: title.trim(),
        description: description.trim(),
        done: done.trim(),
        tags,
        how: how.trim() || undefined,
        attachments: attachments.tools.length || attachments.scripts.length || attachments.secret ? attachments : undefined,
        still_ask: stillAsk || undefined,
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
      error = err instanceof Error ? err.message : "Could not save the trigger.";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <p><a href={name ? "#/triggers/" + encodeURIComponent(name) : "#/triggers"}>← {name || "Triggers"}</a></p>
  <h1>{name ? `Change ${name}` : fromTask ? "Save as template" : "New trigger"}</h1>
  {#if fromTask}
    <p class="muted">A template is a trigger fired by hand: each time you fire it, it makes this task again. Filled in from task <a href={"#/tasks/" + encodeURIComponent(fromTask)}>{fromTask}</a>; nothing is saved until you save it.</p>
  {:else if copy}
    <p class="muted">Filled in from trigger <a href={"#/triggers/" + encodeURIComponent(copy)}>{copy}</a>; nothing is saved until you save it.</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if key}
    <div class="card notice">
      <p>Saved. Its key, shown this once: pao keeps only a hash of it, so store it where the caller reads it now.</p>
      <p><code class="wrap">{key}</code></p>
      <p class="muted small">A call fires it with <code>POST /v1/signal/{tname}</code> and the header <code>Authorization: Bearer &lt;key&gt;</code>; the body is the payload.</p>
      <a class="button" href={"#/triggers/" + encodeURIComponent(tname)}>Done</a>
    </div>
  {:else}
    <form class="stack" novalidate onsubmit={save}>
      <label for="g-name">Name</label>
      <input id="g-name" bind:value={tname} required disabled={!!name} placeholder="lowercase letters, digits, - or _" />

      <fieldset>
        <legend>Fires</legend>
        <label class="check"><input type="radio" bind:group={kind} value="time" /> on a schedule</label>
        {#if kind === "time"}
          <div class="group-row">
            <select aria-label="Schedule" bind:value={schedule}>
              <option value="daily">daily at</option>
              <option value="weekly">weekly on</option>
              <option value="every">every</option>
            </select>
            {#if schedule === "daily"}
              <input id="g-when" aria-label="Time of day" bind:value={daily} placeholder="HH:MM" required />
            {:else if schedule === "weekly"}
              <select aria-label="Day of the week" bind:value={weekday}>
                {#each days as d (d)}<option value={d}>{d}</option>{/each}
              </select>
              <input id="g-when" aria-label="Time of day" bind:value={weektime} placeholder="HH:MM" required />
            {:else}
              <input id="g-when" aria-label="Interval" bind:value={every} placeholder="e.g. 6h, 30m" required />
            {/if}
          </div>
          <p class="muted small">Checked about once a minute, in the node's time zone: a firing may come a minute or two late.</p>
        {/if}
        <label class="check"><input type="radio" bind:group={kind} value="manual" /> by hand only</label>
        <label class="check"><input type="radio" bind:group={kind} value="call" /> when another system calls pao with its key</label>
      </fieldset>

      <fieldset>
        <legend>Does</legend>
        <label class="check"><input type="radio" bind:group={fires} value="task" /> makes a task, which an agent with its tags runs</label>
        <label class="check"><input type="radio" bind:group={fires} value="reminder" /> reminds you, with no agent</label>
        {#if fires === "reminder"}
          <label for="g-notify">Message</label>
          <textarea id="g-notify" rows="3" bind:value={notify} required></textarea>
        {:else}
          <label for="g-title">Title</label>
          <input id="g-title" bind:value={title} required />
          <label for="g-desc">What to do</label>
          <textarea id="g-desc" class="code" rows="5" bind:value={description} required></textarea>
          <label for="g-done">Done when</label>
          <textarea id="g-done" class="code" rows="3" bind:value={done} required></textarea>
          <TagPicker bind:value={tags} id="g-tags" mode="held" legend="Tags of the agents that may run it: only tags you hold" {onLost} />
          <label for="g-how">How (optional)</label>
          <input id="g-how" bind:value={how} />
          <label for="g-tools">Tools it uses (optional, comma-separated)</label>
          <input id="g-tools" bind:value={tools} />
          <label for="g-scripts">Scripts it runs (optional, comma-separated)</label>
          <input id="g-scripts" bind:value={scripts} />
          <label for="g-secret">Secret it needs (optional): its name, never its value</label>
          <input id="g-secret" bind:value={secret} autocomplete="off" />
          <label class="check"><input type="checkbox" bind:checked={stillAsk} /> Still ask before each call of its tasks, even if they could run unattended</label>
        {/if}
      </fieldset>

      <div class="submit-row">
        <button type="submit" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
        {#if lacks.length}<p class={tried ? "error" : "muted small"} role="status">{stillNeeded(lacks)}</p>{/if}
      </div>
    </form>
  {/if}
</section>
