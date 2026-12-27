<script lang="ts">
  import { onMount } from "svelte";
  import { getTask, cancelTask, resumeTask, acceptTask, rejectTask, promoteTask, commentTask, editTask, releaseTask, type Task } from "../lib/api";
  import { editOf, terminal, warns, statusText } from "../lib/tasks";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";
  import TagPicker from "../components/TagPicker.svelte";
  import ProfilePicker from "../components/ProfilePicker.svelte";

  let { id, onLost }: { id: string; onLost: (err: unknown) => void } = $props();
  let t: Task | null = $state(null);
  let reason = $state("");
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  let comment = $state("");
  let releaseReason = $state("");
  // the text being edited; null when the edit form is closed. It carries tags
  // only when the task is a draft, which needs no definition of done yet.
  let draft = $state<{ title: string; description: string; done: string; how: string; profile?: string; tags?: string[] } | null>(null);
  // set once the operator tries to save an edit with something missing
  let tried = $state(false);

  const lacks = $derived(
    draft
      ? lacking([
          [!draft.title.trim(), { name: "a title", id: "e-title" }],
          [!draft.description.trim(), { name: "what to do", id: "e-description" }],
          [!draft.done.trim() && !draft.tags, { name: "when it is done", id: "e-done" }],
        ])
      : [],
  );

  async function load() {
    try {
      t = await getTask(id);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the task.";
    }
  }

  onMount(load);

  async function resume() {
    busy = true;
    error = "";
    try {
      t = await resumeTask(id);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not resume the task.";
    } finally {
      busy = false;
    }
  }

  // promote hands a draft out as a new task: it is checked as one then
  const promote = () => act(() => promoteTask(id), "Promoted: it is open and will be handed out.", "Could not promote the draft.");

  async function accept() {
    busy = true;
    error = "";
    try {
      t = await acceptTask(id);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not accept the task.";
    } finally {
      busy = false;
    }
  }

  // reject cancels a task the operator has not accepted, in place of
  // accepting it, so what no one read never runs
  async function reject() {
    if (!t || !confirm(`Reject "${t.title}"? It is canceled and never handed out again.`)) return;
    busy = true;
    error = "";
    try {
      t = await rejectTask(id, reason.trim());
      reason = "";
      notice = "Rejected: the task is canceled.";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not reject the task.";
    } finally {
      busy = false;
    }
  }

  // act runs one change to the task, keeps the task it answers with, and says
  // how it went.
  async function act(what: () => Promise<Task>, done: string, failed: string) {
    busy = true;
    error = "";
    notice = "";
    try {
      t = await what();
      notice = done;
      return true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : failed;
      return false;
    } finally {
      busy = false;
    }
  }

  async function addComment(e: SubmitEvent) {
    e.preventDefault();
    const text = comment.trim();
    if (!text) return;
    const to = t?.assignee ? ` and delivered to ${t.assignee}` : "";
    if (await act(() => commentTask(id, text), `Note added to the log${to}.`, "Could not add the note.")) comment = "";
  }

  function openEdit() {
    if (!t) return;
    draft = { title: t.title, description: t.description, done: t.done, how: t.how ?? "", profile: t.status === "draft" ? t.profile ?? "" : undefined, tags: t.status === "draft" ? [...t.tags] : undefined };
    tried = false;
  }

  async function saveEdit(e: SubmitEvent) {
    e.preventDefault();
    if (!t || !draft) return;
    if (lacks.length) {
      tried = true;
      showFirst(lacks);
      return;
    }
    const edit = editOf(t, draft);
    if (Object.keys(edit).length === 0) {
      draft = null;
      notice = "Nothing changed.";
      return;
    }
    const to = t.assignee ? `; ${t.assignee} is told what changed` : "";
    if (await act(() => editTask(id, edit), `Saved${to}.`, "Could not save the edit.")) draft = null;
  }

  async function release() {
    if (!t || !confirm(`Take "${t.title}" back from ${t.assignee} and hand it out again?`)) return;
    if (await act(() => releaseTask(id, releaseReason.trim()), "Released: it is open again and will be handed out afresh.", "Could not release the task.")) releaseReason = "";
  }

  async function cancel() {
    if (!t || !confirm(`Cancel "${t.title}"? A one-off agent started for it is harvested and removed.`)) return;
    busy = true;
    error = "";
    try {
      t = await cancelTask(id, reason.trim());
      reason = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not cancel the task.";
    } finally {
      busy = false;
    }
  }
</script>

{#snippet field(id: string, label: string)}
  <label class="text-sm font-medium" for={id}>{label}</label>
{/snippet}

<section class="flex flex-col gap-5">
  <a class="d-link d-link-hover text-sm opacity-80" href="#/tasks">← Tasks</a>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}
  {#if t}
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h1 class="wrap-any text-2xl font-bold tracking-tight">{t.title}</h1>
        <p class="mt-1 text-sm opacity-70">
          {#if t.trigger}Started by <a class="d-link" href={"#/triggers/" + encodeURIComponent(t.trigger)}>{t.trigger}</a>{:else if t.maker}Set up by {t.maker.replace(/^agent:/, "")}{:else}Set up by {t.owner === "operator" ? "you" : t.owner}{/if}{#if t.parent}{", from "}<a class="d-link" href={"#/tasks/" + encodeURIComponent(t.parent)}>another task</a>{/if}
          · <span class="font-mono text-xs">{t.id}</span>
        </p>
      </div>
      <span class={["d-badge", warns(t.status) ? "d-badge-warning" : terminal(t.status) ? "d-badge-ghost" : "d-badge-info d-badge-soft"]}>{statusText(t.status, t.assignee)}</span>
    </div>

    {#if t.unaccepted && !terminal(t.status)}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-box border-l-4 border-warning bg-warning/15 p-4">
        <p class="max-w-3xl text-sm">
          {#if t.awaits_acceptance}
            <strong>Not accepted yet.</strong> An agent set it up, or what started it is not accepted, and no one has read it. It is handed out to no one until you accept it as it stands; reject it to cancel it. Read it below.
          {:else}
            <strong>Not accepted yet.</strong> Someone else wrote, changed or commented on it, or what started it is not accepted. Until you accept it as it stands, every action it takes asks you first; reject it to cancel it. Read it below.
          {/if}
        </p>
        <div class="flex flex-wrap gap-2">
          <button class="d-btn d-btn-sm d-btn-warning" disabled={busy} onclick={accept}>{busy ? "Working…" : "Accept it"}</button>
          <button class="d-btn d-btn-sm d-btn-outline d-btn-error" disabled={busy} onclick={reject}>{busy ? "Working…" : "Reject it"}</button>
        </div>
      </div>
    {/if}
    {#if t.status === "draft"}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-box border-l-4 border-info bg-info/15 p-4">
        <p class="max-w-3xl text-sm">
          <strong>Draft.</strong> It is kept here and handed out to no one until you promote it. Promoting checks it as a new task: it needs when it is done and what it may use.
        </p>
        <button class="d-btn d-btn-sm d-btn-info" disabled={busy} onclick={promote}>{busy ? "Promoting…" : "Promote"}</button>
      </div>
    {/if}
    {#if t.status === "paused"}
      <div class="flex flex-wrap items-center justify-between gap-3 rounded-box border-l-4 border-warning bg-warning/15 p-4">
        <p class="max-w-3xl text-sm">
          <strong>Paused.</strong> Whoever it belongs to can no longer give it something it uses; the log says what. Give that back on the People page, then resume it, or cancel it.
        </p>
        <button class="d-btn d-btn-sm d-btn-warning" disabled={busy} onclick={resume}>{busy ? "Resuming…" : "Resume"}</button>
      </div>
    {/if}

    <div class="grid gap-5 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
      <div class="flex flex-col gap-5">
        <div class="d-card d-card-border bg-base-100">
          <div class="d-card-body gap-3 p-5">
            <dl class="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-[10rem_minmax(0,1fr)]">
              <dt class="opacity-70">What to do</dt><dd class="wrap-any whitespace-pre-wrap">{t.description}</dd>
              <dt class="opacity-70">Done when</dt><dd class="wrap-any whitespace-pre-wrap">{t.done || "not set yet"}</dd>
              {#if t.how}<dt class="opacity-70">How</dt><dd class="wrap-any">{t.how}</dd>{/if}
              <dt class="opacity-70">Profile</dt><dd>{t.profile || "Not selected"}</dd>
              <dt class="opacity-70">Uses</dt><dd>{#if t.tags.length}what {t.tags.join(", ")} allow{t.tags.length === 1 ? "s" : ""}{:else}nothing set yet{/if}</dd>
              <dt class="opacity-70">Who works on it</dt>
              <dd>{t.assignee ?? "no one yet"}{t.one_off ? (t.removed ? " (started for it, now ended)" : " (started just for it)") : ""}</dd>
              {#if t.attachments?.tools?.length}<dt class="opacity-70">Also uses</dt><dd>{t.attachments.tools.join(", ")}</dd>{/if}
              {#if t.attachments?.scripts?.length}<dt class="opacity-70">Runs scripts</dt><dd>{t.attachments.scripts.join(", ")}</dd>{/if}
              {#if t.attachments?.secret}<dt class="opacity-70">Secret</dt><dd>{t.attachments.secret} (its name; the value is never shown)</dd>{/if}
              {#if t.still_ask}<dt class="opacity-70">Asks first</dt><dd>before every action</dd>{/if}
              <dt class="opacity-70">Kept under</dt><dd class="wrap-any font-mono text-xs opacity-80">{t.folder}</dd>
              <dt class="opacity-70">Created</dt><dd>{new Date(t.created).toLocaleString()}</dd>
              <dt class="opacity-70">Updated</dt><dd>{new Date(t.updated).toLocaleString()}</dd>
            </dl>
          </div>
        </div>

        <div class="d-card d-card-border bg-base-100">
          <div class="d-card-body gap-3 p-5">
            <div class="flex items-center justify-between gap-2">
              <h2 class="d-card-title text-lg">What has happened</h2>
              <button class="d-btn d-btn-xs d-btn-ghost" onclick={load}>Refresh</button>
            </div>
            {#if t.dropped}<p class="text-sm opacity-70">{t.dropped} older entries were let go.</p>{/if}
            {#if !t.log?.length}
              <p class="text-sm opacity-70">Nothing reported yet.</p>
            {:else}
              <ol class="flex flex-col divide-y divide-base-300">
                {#each t.log as e, i (i)}
                  <li class="py-2 text-sm">
                    <div class="flex flex-wrap items-center gap-2 text-xs opacity-70">
                      <span>{new Date(e.at).toLocaleString()}</span><span>·</span><span>{e.by.replace(/^agent:/, "")}</span><span>·</span><span>{e.kind}</span>
                      {#if e.status}<span class={["d-badge d-badge-xs", warns(e.status) ? "d-badge-warning" : "d-badge-ghost"]}>{statusText(e.status)}</span>{/if}
                    </div>
                    {#if e.text}<div class="wrap-any mt-0.5 whitespace-pre-wrap">{e.text}</div>{/if}
                  </li>
                {/each}
              </ol>
            {/if}
          </div>
        </div>
      </div>

      <div class="flex flex-col gap-5">
        {#if !terminal(t.status)}
          <div class="d-card d-card-border bg-base-100">
            <form class="d-card-body gap-2 p-5" onsubmit={addComment}>
              <h2 class="d-card-title text-lg">Add a note</h2>
              <p class="text-sm opacity-70">It goes into the log{t.assignee ? `, and to ${t.assignee}` : ""}. This is how you answer a question the agent asked.</p>
              <textarea class="d-textarea w-full" aria-label="Note" rows="3" bind:value={comment}></textarea>
              <button class="d-btn d-btn-sm d-btn-primary self-start" type="submit" disabled={busy || !comment.trim()}>Add</button>
            </form>
          </div>

          <div class="d-card d-card-border bg-base-100">
            <div class="d-card-body gap-2 p-5">
              <h2 class="d-card-title text-lg">Change it</h2>
              {#if !draft}
                <p class="text-sm opacity-70">The title, what to do, when it is done, or how{t.status === "draft" ? ", and what it may use" : ""}. The log keeps the earlier text{t.assignee ? `, and ${t.assignee} is told` : ""}.</p>
                <button class="d-btn d-btn-sm d-btn-outline self-start" disabled={busy} onclick={openEdit}>Change the text</button>
              {:else}
                <form class="flex flex-col gap-2" novalidate onsubmit={saveEdit}>
                  {@render field("e-title", "Title")}
                  <input class="d-input w-full" id="e-title" bind:value={draft.title} />
                  {@render field("e-description", "What to do")}
                  <textarea class="d-textarea w-full" id="e-description" rows="5" bind:value={draft.description}></textarea>
                  {@render field("e-done", "Done when")}
                  <textarea class="d-textarea w-full" id="e-done" rows="3" bind:value={draft.done}></textarea>
                  {@render field("e-how", "How (optional): the skill, tool or template it is done with")}
                  <input class="d-input w-full" id="e-how" bind:value={draft.how} />
                  {#if draft.tags}
                    <ProfilePicker bind:value={draft.profile} {onLost} />
                    <div class="mt-1"><TagPicker bind:value={draft.tags} id="e-tags" mode="held" legend="What it may use: an agent carrying these can run it" {onLost} /></div>
                  {/if}
                  {#if lacks.length}<p class={["text-sm", tried ? "text-error" : "opacity-70"]} role="status">{stillNeeded(lacks)}</p>{/if}
                  <div class="flex gap-2">
                    <button class="d-btn d-btn-sm d-btn-primary" type="submit" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
                    <button class="d-btn d-btn-sm d-btn-ghost" type="button" disabled={busy} onclick={() => (draft = null)}>Discard</button>
                  </div>
                </form>
              {/if}
            </div>
          </div>

          {#if t.assignee && t.status !== "paused"}
            <div class="d-card d-card-border bg-base-100">
              <div class="d-card-body gap-2 p-5">
                <h2 class="d-card-title text-lg">Take it back</h2>
                <p class="text-sm opacity-70">{t.assignee} is told to stop, and the task is handed out again.</p>
                <div class="flex flex-wrap gap-2">
                  <input class="d-input d-input-sm min-w-40 flex-1" aria-label="Reason to take it back" placeholder="why (optional)" bind:value={releaseReason} />
                  <button class="d-btn d-btn-sm d-btn-outline" disabled={busy} onclick={release}>{busy ? "Taking back…" : "Take back"}</button>
                </div>
              </div>
            </div>
          {/if}
        {/if}

        <div class="d-card d-card-border bg-base-100">
          <div class="d-card-body gap-2 p-5">
            <h2 class="d-card-title text-lg">Use it again</h2>
            <p class="text-sm opacity-70">Duplicate fills in a new task from this one. Save as template keeps it on the Tasks page, to start by hand whenever you like.</p>
            <div class="flex flex-wrap gap-2">
              <a class="d-btn d-btn-sm d-btn-outline" href={"#/tasks/new?from=" + encodeURIComponent(t.id)}>Duplicate</a>
              <a class="d-btn d-btn-sm d-btn-outline" href={"#/triggers/new?task=" + encodeURIComponent(t.id)}>Save as template</a>
            </div>
          </div>
        </div>

        {#if !terminal(t.status)}
          <div class="d-card d-card-border border-error/40 bg-base-100">
            <div class="d-card-body gap-2 p-5">
              <h2 class="d-card-title text-lg">Cancel it</h2>
              <div class="flex flex-wrap gap-2">
                <input class="d-input d-input-sm min-w-40 flex-1" aria-label="Reason to cancel" placeholder="why (optional)" bind:value={reason} />
                <button class="d-btn d-btn-sm d-btn-outline d-btn-error" disabled={busy} onclick={cancel}>{busy ? "Cancelling…" : "Cancel task"}</button>
              </div>
            </div>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</section>
