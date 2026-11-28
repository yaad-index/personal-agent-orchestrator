<script lang="ts">
  import { createTask } from "../lib/api";
  import { list } from "../lib/tasks";
  import TagPicker from "../components/TagPicker.svelte";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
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

  async function submit(e: SubmitEvent) {
    e.preventDefault();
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
  <p class="muted">An agent whose tags match picks it up. Its calls go through the gate, unless every tag it carries is listed in <code>unattended_tags</code> and it runs on a one-off: then the tools its tags grant, and the tools and scripts named here, run without asking.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <form class="stack" onsubmit={submit}>
    <label for="t-title">Title</label>
    <input id="t-title" bind:value={title} required />
    <label for="t-desc">What to do</label>
    <textarea id="t-desc" class="code" rows="5" bind:value={description} required></textarea>
    <label for="t-done">Done when</label>
    <textarea id="t-done" class="code" rows="3" bind:value={done} required></textarea>
    <TagPicker bind:value={tags} mode="held" legend="Tags of the agents that may run it: only tags you hold" {onLost} />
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
    <button type="submit" disabled={busy || tags.length === 0}>{busy ? "Creating…" : "Create task"}</button>
  </form>
</section>
