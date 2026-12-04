<script lang="ts">
  import { onMount } from "svelte";
  import { getTask, cancelTask, resumeTask, acceptTask, commentTask, editTask, releaseTask, type Task } from "../lib/api";
  import { editOf, terminal, warns } from "../lib/tasks";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";

  let { id, onLost }: { id: string; onLost: (err: unknown) => void } = $props();
  let t: Task | null = $state(null);
  let reason = $state("");
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  let comment = $state("");
  let releaseReason = $state("");
  // the text being edited; null when the edit form is closed
  let draft = $state<{ title: string; description: string; done: string; how: string } | null>(null);
  // set once the operator tries to save an edit with something missing
  let tried = $state(false);

  const lacks = $derived(
    draft
      ? lacking([
          [!draft.title.trim(), { name: "a title", id: "e-title" }],
          [!draft.description.trim(), { name: "what to do", id: "e-description" }],
          [!draft.done.trim(), { name: "when it is done", id: "e-done" }],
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
    if (await act(() => commentTask(id, text), `Comment added to the log${to}.`, "Could not add the comment.")) comment = "";
  }

  function openEdit() {
    if (!t) return;
    draft = { title: t.title, description: t.description, done: t.done, how: t.how ?? "" };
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

<section>
  <p><a href="#/tasks">← Tasks</a></p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="ok" role="status">{notice}</p>{/if}
  {#if t}
    <div class="heading">
      <h1>{t.title}</h1>
      <span class="badge" class:warn={warns(t.status)}>{t.status}</span>
    </div>
    <p class="muted">
      {t.id} · owner {t.owner}{t.maker ? ` · made by ${t.maker}` : ""}{t.parent ? ` · from ${t.parent}` : ""}{#if t.trigger}{" · made by trigger "}<a
          href={"#/triggers/" + encodeURIComponent(t.trigger)}>{t.trigger}</a
        >{/if}
    </p>

    <dl class="facts">
      <dt>What to do</dt><dd class="pre">{t.description}</dd>
      <dt>Done when</dt><dd class="pre">{t.done}</dd>
      {#if t.how}<dt>How</dt><dd>{t.how}</dd>{/if}
      <dt>Tags</dt><dd>{t.tags.join(", ")}</dd>
      <dt>Assignee</dt>
      <dd>{t.assignee ?? "not yet assigned"}{t.one_off ? (t.removed ? " (one-off, removed)" : " (one-off)") : ""}</dd>
      {#if t.attachments?.tools?.length}<dt>Tools</dt><dd>{t.attachments.tools.join(", ")}</dd>{/if}
      {#if t.attachments?.scripts?.length}<dt>Scripts</dt><dd>{t.attachments.scripts.join(", ")}</dd>{/if}
      {#if t.attachments?.secret}<dt>Secret</dt><dd>{t.attachments.secret}</dd>{/if}
      {#if t.still_ask}<dt>Still asks</dt><dd>every call goes to the gate</dd>{/if}
      <dt>Folder</dt><dd class="muted">{t.folder}</dd>
      <dt>Created</dt><dd>{new Date(t.created).toLocaleString()}</dd>
      <dt>Updated</dt><dd>{new Date(t.updated).toLocaleString()}</dd>
    </dl>

    <div class="heading">
      <h2>Log</h2>
      <button class="link" onclick={load}>Refresh</button>
    </div>
    {#if t.dropped}<p class="muted">{t.dropped} older entries were let go.</p>{/if}
    {#if !t.log?.length}
      <p class="muted">Nothing reported yet.</p>
    {:else}
      <ol class="log">
        {#each t.log as e, i (i)}
          <li>
            <span class="muted small">{new Date(e.at).toLocaleString()} · {e.by} · {e.kind}</span>
            {#if e.status}<span class="badge" class:warn={warns(e.status)}>{e.status}</span>{/if}
            {#if e.text}<div class="pre">{e.text}</div>{/if}
          </li>
        {/each}
      </ol>
    {/if}

    {#if t.unaccepted && !terminal(t.status)}
      <h2>Not accepted</h2>
      <p class="muted">
        It holds text you have not accepted: someone else made, edited or commented on it, or the trigger that fired it is not accepted. Every run of it goes to the gate until you accept it as it stands.
      </p>
      <div class="actions">
        <button disabled={busy} onclick={accept}>{busy ? "Accepting…" : "Accept task"}</button>
      </div>
    {/if}

    {#if t.status === "paused"}
      <h2>Paused</h2>
      <p class="muted">
        pao will not run this task: its owner no longer holds a tag it carries. The log says which. Grant the tag again, then resume it, or cancel it.
      </p>
      <div class="actions">
        <button disabled={busy} onclick={resume}>{busy ? "Resuming…" : "Resume task"}</button>
      </div>
    {/if}

    {#if !terminal(t.status)}
      <h2>Comment</h2>
      <p class="muted">A comment goes into the log{t.assignee ? `, and to ${t.assignee}` : ""}. It is how to answer a question the agent asked.</p>
      <form class="stack" onsubmit={addComment}>
        <textarea aria-label="Comment" rows="3" bind:value={comment}></textarea>
        <button type="submit" disabled={busy || !comment.trim()}>Add comment</button>
      </form>

      <h2>Edit</h2>
      {#if !draft}
        <p class="muted">Change the title, what to do, when it is done, or how. The log keeps the earlier text{t.assignee ? `, and ${t.assignee} is told` : ""}.</p>
        <div class="actions"><button class="secondary" disabled={busy} onclick={openEdit}>Edit text</button></div>
      {:else}
        <form class="stack" novalidate onsubmit={saveEdit}>
          <label for="e-title">Title</label>
          <input id="e-title" bind:value={draft.title} />
          <label for="e-description">What to do</label>
          <textarea id="e-description" rows="5" bind:value={draft.description}></textarea>
          <label for="e-done">Done when</label>
          <textarea id="e-done" rows="3" bind:value={draft.done}></textarea>
          <label for="e-how">How (optional): the skill, tool or template it is done with</label>
          <input id="e-how" bind:value={draft.how} />
          {#if lacks.length}<p class={tried ? "error" : "muted small"} role="status">{stillNeeded(lacks)}</p>{/if}
          <div class="actions">
            <button type="submit" disabled={busy}>{busy ? "Saving…" : "Save"}</button>
            <button type="button" class="secondary" disabled={busy} onclick={() => (draft = null)}>Discard</button>
          </div>
        </form>
      {/if}

      {#if t.assignee && t.status !== "paused"}
        <h2>Release</h2>
        <p class="muted">Take it back from {t.assignee}: it is told to stop, and the task goes back to open to be handed out afresh.</p>
        <div class="actions">
          <input aria-label="Reason to release" placeholder="reason (optional)" bind:value={releaseReason} />
          <button class="secondary" disabled={busy} onclick={release}>{busy ? "Releasing…" : "Release task"}</button>
        </div>
      {/if}
    {/if}

    <h2>Use again</h2>
    <p class="muted">Duplicate fills in a new task from this one. Save as template makes a trigger you fire by hand to make this task again.</p>
    <div class="actions">
      <a class="button" href={"#/tasks/new?from=" + encodeURIComponent(t.id)}>Duplicate</a>
      <a class="button" href={"#/triggers/new?task=" + encodeURIComponent(t.id)}>Save as template</a>
    </div>

    {#if !terminal(t.status)}
      <h2>Cancel</h2>
      <div class="actions">
        <input aria-label="Reason to cancel" placeholder="reason (optional)" bind:value={reason} />
        <button class="secondary danger" disabled={busy} onclick={cancel}>{busy ? "Cancelling…" : "Cancel task"}</button>
      </div>
    {/if}
  {/if}
</section>
