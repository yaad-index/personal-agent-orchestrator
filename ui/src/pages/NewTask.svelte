<script lang="ts">
  import { onMount } from "svelte";
  import { createTask, getTask } from "../lib/api";
  import { list } from "../lib/tasks";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";
  import TagPicker from "../components/TagPicker.svelte";

  // from is the task a duplicate is filled in from; empty for a blank one
  let { from = "", onLost }: { from?: string; onLost: (err: unknown) => void } = $props();
  let title = $state("");
  let description = $state("");
  let done = $state("");
  let tags = $state<string[]>([]);
  let how = $state("");
  let parent = $state("");
  let tools = $state("");
  let scripts = $state("");
  let secret = $state("");
  let stillAsk = $state(false);
  let busy = $state(false);
  let error = $state("");
  // set once the operator tries to create it with something still missing
  let tried = $state(false);
  const lacks = $derived(
    lacking([
      [!title.trim(), { name: "a title", id: "t-title" }],
      [!description.trim(), { name: "what to do", id: "t-desc" }],
      [!done.trim(), { name: "when it is done", id: "t-done" }],
      [tags.length === 0, { name: "a tag", id: "t-tags" }],
    ]),
  );

  onMount(async () => {
    if (!from) return;
    try {
      const t = await getTask(from);
      title = t.title;
      description = t.description;
      done = t.done;
      tags = [...t.tags];
      how = t.how ?? "";
      parent = t.parent ?? "";
      tools = (t.attachments?.tools ?? []).join(", ");
      scripts = (t.attachments?.scripts ?? []).join(", ");
      secret = t.attachments?.secret ?? "";
      stillAsk = t.still_ask ?? false;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the task to copy.";
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (lacks.length) {
      tried = true;
      showFirst(lacks);
      return;
    }
    busy = true;
    error = "";
    try {
      const t = await createTask({
        title: title.trim(),
        description: description.trim(),
        done: done.trim(),
        tags,
        how: how.trim() || undefined,
        parent: parent.trim() || undefined,
        attachments: { tools: list(tools), scripts: list(scripts), secret: secret.trim() || undefined },
        still_ask: stillAsk || undefined,
      });
      location.hash = "#/tasks/" + encodeURIComponent(t.id);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not create the task.";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <p><a href="#/tasks">← Tasks</a></p>
  <h1>New task</h1>
  {#if from}<p class="muted">Filled in from task <a href={"#/tasks/" + encodeURIComponent(from)}>{from}</a>: nothing is created until you create it.</p>{/if}
  <p class="muted">An agent whose tags match picks it up. Its calls go through the gate, unless every tag it carries is listed in <code>unattended_tags</code> and it runs on a one-off: then the tools its tags grant, and the tools and scripts named here, run without asking.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <form class="stack" novalidate onsubmit={submit}>
    <label for="t-title">Title</label>
    <input id="t-title" bind:value={title} required />
    <label for="t-desc">What to do</label>
    <textarea id="t-desc" class="code" rows="5" bind:value={description} required></textarea>
    <label for="t-done">Done when</label>
    <textarea id="t-done" class="code" rows="3" bind:value={done} required></textarea>
    <TagPicker bind:value={tags} id="t-tags" mode="held" legend="Tags of the agents that may run it: only tags you hold" {onLost} />
    <label for="t-how">How (optional): the skill, tool or template it is done with</label>
    <input id="t-how" bind:value={how} />
    <label for="t-parent">Created from task (optional)</label>
    <input id="t-parent" bind:value={parent} />
    <label for="t-tools">Tools it uses (optional, comma-separated)</label>
    <input id="t-tools" bind:value={tools} />
    <label for="t-scripts">Scripts it runs (optional, comma-separated)</label>
    <input id="t-scripts" bind:value={scripts} />
    <label for="t-secret">Secret it needs (optional): its name, never its value</label>
    <input id="t-secret" bind:value={secret} autocomplete="off" />
    <label class="check"><input type="checkbox" bind:checked={stillAsk} /> Still ask before each call, even if it could run unattended</label>
    <div class="submit-row">
      <button type="submit" disabled={busy}>{busy ? "Creating…" : "Create task"}</button>
      {#if lacks.length}<p class={tried ? "error" : "muted small"} role="status">{stillNeeded(lacks)}</p>{/if}
    </div>
  </form>
</section>
