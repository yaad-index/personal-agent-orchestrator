<script lang="ts">
  import { onMount } from "svelte";
  import { getTrigger, fireTrigger, resumeTrigger, acceptTrigger, removeTrigger, rotateTriggerKey, unscheduleTrigger, type Trigger } from "../lib/api";
  import { hasSchedule, scheduleText, whenText } from "../lib/triggers";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let t = $state<Trigger | null>(null);
  let payload = $state("");
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  // the task a start just made, linked from the notice
  let made = $state("");
  // a call trigger's new key, shown this once
  let key = $state("");

  async function load() {
    try {
      t = await getTrigger(name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the template.";
    }
  }

  onMount(load);

  async function act(what: string, f: () => Promise<void>) {
    busy = true;
    error = "";
    notice = "";
    made = "";
    try {
      await f();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : `Could not ${what}.`;
    } finally {
      busy = false;
      await load();
    }
  }

  const fire = () =>
    act("fire it", async () => {
      const made1 = await fireTrigger(name, payload);
      payload = "";
      made = made1.id ?? "";
      notice = made1.duplicate ? "A task for this target is already active." : made ? "Ran it now." : "The reminder was sent.";
    });
  // removing the schedule keeps the template, and its key, and moves it to
  // the unscheduled templates
  const unschedule = () => {
    if (!t || !confirm(`Remove ${name}'s schedule? It stays, to run by hand${t.signal.kind === "call" ? " or by a call" : ""}.`)) return;
    // only the schedule changes: who made it and whether it is accepted stay
    return act("remove its schedule", async () => {
      await unscheduleTrigger(name);
      notice = "Its schedule was removed.";
    });
  };
  const resume = () => act("resume it", async () => void (await resumeTrigger(name)));
  const accept = () => act("accept it", async () => void (await acceptTrigger(name)));
  const rotate = () => {
    if (!confirm(`Give ${name} a new key? The old key fires nothing from then on.`)) return;
    return act("make a new key", async () => {
      key = (await rotateTriggerKey(name)).key;
    });
  };
  const remove = () => {
    if (!confirm(`Remove ${name}? The tasks it made stay.`)) return;
    return act("remove it", async () => {
      await removeTrigger(name);
      location.hash = "#/tasks";
    });
  };
</script>

<section class="flex flex-col gap-5">
  <a class="d-link d-link-hover text-sm opacity-80" href="#/tasks">← Tasks</a>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}{#if made}{" "}<a class="d-link" href={"#/tasks/" + encodeURIComponent(made)}>Open the task</a>{/if}</div>{/if}
  {#if key}
    <div class="flex flex-col gap-2 rounded-box border-l-4 border-info bg-info/10 p-4 text-sm">
      <p><strong>The new key, shown this once.</strong> pao keeps only a hash of it, so store it where the calling system reads it now.</p>
      <code class="wrap-any block rounded-field bg-base-100 p-2 font-mono">{key}</code>
      <p class="text-xs opacity-80">The other system starts it with <code>POST /v1/signal/{name}</code> and the header <code>Authorization: Bearer &lt;key&gt;</code>; the body is the note for the task.</p>
    </div>
  {/if}
  {#if t}
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h1 class="wrap-any text-2xl font-bold tracking-tight">{t.task?.title ?? (t.notify ? "A reminder" : t.name)}</h1>
        <p class="mt-1">{whenText(t.signal)}, {t.notify ? "it sends you a reminder" : t.task ? "it makes this task" : "it does nothing yet"}.</p>
        <p class="mt-1 text-sm opacity-70">
          <span class="font-mono text-xs">{t.name}</span>
          · belongs to {!t.owner || t.owner === "operator" ? "you" : t.owner}{#if t.maker}{" · set up by "}{t.maker.replace(/^agent:/, "")}{/if}
          · {#if t.fired}last {new Date(t.fired).toLocaleString()}{#if t.last_task}{", "}<a class="d-link" href={"#/tasks/" + encodeURIComponent(t.last_task)}>the task it made</a>{/if}{:else}never yet{/if}
        </p>
      </div>
      <div class="flex items-center gap-2">
        {#if t.state === "paused"}<span class="d-badge d-badge-warning">paused</span>{/if}
        <a class="d-btn d-btn-sm d-btn-outline" href={"#/triggers/" + encodeURIComponent(t.name) + "/edit"}>Change</a>
        <a class="d-btn d-btn-sm d-btn-ghost" href={"#/triggers/new?copy=" + encodeURIComponent(t.name)}>Duplicate</a>
      </div>
    </div>

    {#if t.unaccepted}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-box border-l-4 border-warning bg-warning/15 p-4">
        <p class="max-w-3xl text-sm"><strong>Not accepted yet.</strong> {t.maker ? t.maker.replace(/^agent:/, "") : "An agent"} set it up without your answer, so no one has read it. Until you accept it as it stands, every task it starts asks you before each action.</p>
        <button class="d-btn d-btn-sm d-btn-warning" disabled={busy} onclick={accept}>{busy ? "Accepting…" : "Accept it"}</button>
      </div>
    {/if}
    {#if t.state === "paused"}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-box border-l-4 border-warning bg-warning/15 p-4">
        <p class="max-w-3xl text-sm"><strong>Paused.</strong> It starts nothing: whoever it belongs to can no longer give its task something it uses. The log says what. Give that back on the People page, then resume it.</p>
        <button class="d-btn d-btn-sm d-btn-warning" disabled={busy} onclick={resume}>{busy ? "Resuming…" : "Resume"}</button>
      </div>
    {/if}

    <div class="grid gap-5 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
      <div class="flex flex-col gap-5">
        <div class="d-card d-card-border bg-base-100">
          <div class="d-card-body gap-3 p-5">
            {#if t.notify}
              <h2 class="d-card-title text-lg">The reminder</h2>
              <p class="wrap-any whitespace-pre-wrap">{t.notify}</p>
            {:else if t.task}
              <h2 class="d-card-title text-lg">The task it starts</h2>
              <dl class="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-[10rem_minmax(0,1fr)]">
                <dt class="opacity-70">Title</dt><dd class="wrap-any">{t.task.title}</dd>
                <dt class="opacity-70">What to do</dt><dd class="wrap-any whitespace-pre-wrap">{t.task.description}</dd>
                <dt class="opacity-70">Done when</dt><dd class="wrap-any whitespace-pre-wrap">{t.task.done}</dd>
                <dt class="opacity-70">Uses</dt><dd>what {t.task.tags.join(", ")} allow{t.task.tags.length === 1 ? "s" : ""}</dd>
              </dl>
            {/if}
          </div>
        </div>
        {#if t.log?.length}
          <div class="d-card d-card-border bg-base-100">
            <div class="d-card-body gap-2 p-5">
              <h2 class="d-card-title text-lg">What it has done</h2>
              <ol class="flex flex-col divide-y divide-base-300">
                {#each [...t.log].reverse() as e, i (i)}
                  <li class="py-2 text-sm">
                    <div class="text-xs opacity-70">{new Date(e.at).toLocaleString()}</div>
                    <span class="wrap-any">{e.text}</span>
                    {#if e.task}<a class="d-link" href={"#/tasks/" + encodeURIComponent(e.task)}>open the task</a>{/if}
                  </li>
                {/each}
              </ol>
            </div>
          </div>
        {/if}
      </div>

      <div class="flex flex-col gap-5">
        {#if t.state !== "paused"}
          <div class="d-card d-card-border bg-base-100">
            <div class="d-card-body gap-2 p-5">
              <h2 class="d-card-title text-lg">Run now</h2>
              <p class="text-sm opacity-70">{hasSchedule(t.signal) ? "Without waiting for its time. " : ""}{t.notify ? "The reminder is sent now." : "A note, if you give one, is there for the task to read."}</p>
              <div class="flex flex-wrap gap-2">
                {#if !t.notify}<input class="d-input d-input-sm min-w-40 flex-1" aria-label="Note for the task" placeholder="a note (optional)" bind:value={payload} />{/if}
                <button class="d-btn d-btn-sm d-btn-primary" disabled={busy} onclick={fire}>{busy ? "Running…" : "Run now"}</button>
              </div>
            </div>
          </div>
        {/if}
        <div class={["d-card d-card-border", hasSchedule(t.signal) ? "border-info/40 bg-info/5" : "bg-base-100"]}>
          <div class="d-card-body gap-2 p-5">
            <h2 class="d-card-title text-lg">Schedule</h2>
            {#if hasSchedule(t.signal)}
              <p class="font-semibold text-info">{scheduleText(t.signal)}</p>
              <p class="text-sm opacity-70">It starts on its own at this time, besides by hand{t.signal.kind === "call" ? " and by a call" : ""}.</p>
              <div class="flex flex-wrap gap-2">
                <a class="d-btn d-btn-sm d-btn-outline" href={"#/triggers/" + encodeURIComponent(t.name) + "/edit"}>Edit schedule</a>
                <button class="d-btn d-btn-sm d-btn-ghost d-btn-error" disabled={busy} onclick={unschedule}>Remove schedule</button>
              </div>
            {:else}
              <p class="text-sm opacity-70">None: it starts only by hand{t.signal.kind === "call" ? " or by a call" : ""}.</p>
              <a class="d-btn d-btn-sm d-btn-outline self-start" href={"#/triggers/" + encodeURIComponent(t.name) + "/edit"}>Add a schedule</a>
            {/if}
          </div>
        </div>
        {#if t.signal.kind === "call"}
          <div class="d-card d-card-border bg-base-100">
            <div class="d-card-body gap-2 p-5">
              <h2 class="d-card-title text-lg">Its key</h2>
              <p class="text-sm opacity-70">The other system needs it to start this. It was shown once, when this was made. A new one replaces it.</p>
              <button class="d-btn d-btn-sm d-btn-outline self-start" disabled={busy} onclick={rotate}>Make a new key</button>
            </div>
          </div>
        {/if}
        <div class="d-card d-card-border border-error/40 bg-base-100">
          <div class="d-card-body gap-2 p-5">
            <h2 class="d-card-title text-lg">Remove it</h2>
            <p class="text-sm opacity-70">The tasks it started stay.</p>
            <button class="d-btn d-btn-sm d-btn-outline d-btn-error self-start" disabled={busy} onclick={remove}>Remove</button>
          </div>
        </div>
      </div>
    </div>
  {/if}
</section>
