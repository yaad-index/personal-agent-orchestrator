<script lang="ts">
  import { onMount } from "svelte";
  import { createTask, getTask } from "../lib/api";
  import { list } from "../lib/tasks";
  import { lacking, showFirst, stillNeeded } from "../lib/forms";
  import TagPicker from "../components/TagPicker.svelte";
  import ProfilePicker from "../components/ProfilePicker.svelte";

  // from is the task a duplicate is filled in from; empty for a blank one
  let { from = "", onLost }: { from?: string; onLost: (err: unknown) => void } = $props();
  let title = $state("");
  let description = $state("");
  let done = $state("");
  let tags = $state<string[]>([]);
  let profile = $state("");
  let how = $state("");
  let parent = $state("");
  let tools = $state("");
  let scripts = $state("");
  let secret = $state("");
  let stillAsk = $state(false);
  // More options starts open when a copied task fills any of them in
  let more = $state(false);
  let busy = $state(false);
  let error = $state("");
  // set once the operator tries to create it with something still missing
  let tried = $state(false);
  // a draft is kept, not handed out, and needs only what to do (ADR-0115)
  let asDraft = $state(false);
  const lacks = $derived(
    lacking([
      [!title.trim() && !asDraft, { name: "a title", id: "t-title" }],
      [!description.trim(), { name: "what to do", id: "t-desc" }],
      [!done.trim() && !asDraft, { name: "when it is done", id: "t-done" }],
      [tags.length === 0 && !asDraft, { name: "a tag", id: "t-tags" }],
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
      profile = t.profile ?? "";
      how = t.how ?? "";
      parent = t.parent ?? "";
      tools = (t.attachments?.tools ?? []).join(", ");
      scripts = (t.attachments?.scripts ?? []).join(", ");
      secret = t.attachments?.secret ?? "";
      stillAsk = t.still_ask ?? false;
      more = !!(how || parent || tools || scripts || secret);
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
        profile,
        how: how.trim() || undefined,
        parent: parent.trim() || undefined,
        attachments: { tools: list(tools), scripts: list(scripts), secret: secret.trim() || undefined },
        still_ask: stillAsk || undefined,
        draft: asDraft || undefined,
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

{#snippet field(id: string, label: string, hint = "")}
  <label class="mt-2 flex flex-col text-sm font-medium" for={id}>{label}{#if hint}<span class="font-normal opacity-70">{hint}</span>{/if}</label>
{/snippet}

<section class="flex flex-col gap-5">
  <a class="d-link d-link-hover text-sm opacity-80" href="#/tasks">← Tasks</a>
  <div>
    <h1 class="text-2xl font-bold tracking-tight">New task</h1>
    {#if from}<p class="mt-1 opacity-70">Filled in from <a class="d-link" href={"#/tasks/" + encodeURIComponent(from)}>another task</a>. Nothing is created until you create it.</p>{/if}
    <p class="mt-1 max-w-3xl text-sm opacity-70">
      An agent that can use what it needs picks it up. It asks you before each action, unless everything it needs is cleared to run on its own and it gets an agent started just for it: then those actions, and the tools and scripts named below, go ahead without asking.
    </p>
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  <form class="d-card d-card-border bg-base-100" novalidate onsubmit={submit}>
    <div class="d-card-body gap-1 p-5">
      {@render field("t-title", "Title")}
      <input class="d-input w-full" id="t-title" bind:value={title} required />
      {@render field("t-desc", "What to do")}
      <textarea class="d-textarea w-full font-mono" id="t-desc" rows="5" bind:value={description} required></textarea>
      {@render field("t-done", "Done when", "What the agent reports as met when it is finished.")}
      <textarea class="d-textarea w-full font-mono" id="t-done" rows="3" bind:value={done} required></textarea>
      <div class="mt-2">
        <ProfilePicker bind:value={profile} {onLost} />
        <TagPicker bind:value={tags} id="t-tags" mode="held" legend="Task tags" {onLost} />
      </div>
      <label class="mt-3 flex items-center gap-2 text-sm"><input class="d-checkbox d-checkbox-sm" type="checkbox" bind:checked={stillAsk} /> Ask me before every action, even where it could go ahead on its own</label>
      <details class="d-collapse d-collapse-arrow mt-3 border border-base-300" bind:open={more}>
        <summary class="d-collapse-title text-sm font-medium">More options</summary>
        <div class="d-collapse-content flex flex-col gap-1">
          {@render field("t-how", "How (optional)", "The skill, tool or template it is done with.")}
          <input class="d-input w-full" id="t-how" bind:value={how} />
          {@render field("t-parent", "Made from task (optional)", "The id of the task this one follows on from.")}
          <input class="d-input w-full" id="t-parent" bind:value={parent} />
          {@render field("t-tools", "Other tools it uses (optional)", "Comma-separated.")}
          <input class="d-input w-full" id="t-tools" bind:value={tools} />
          {@render field("t-scripts", "Scripts it runs (optional)", "Comma-separated.")}
          <input class="d-input w-full" id="t-scripts" bind:value={scripts} />
          {@render field("t-secret", "Secret it needs (optional)", "Its name only, never its value.")}
          <input class="d-input w-full" id="t-secret" bind:value={secret} autocomplete="off" />
        </div>
      </details>
      <div class="mt-4 flex flex-wrap items-center gap-3">
        <button class="d-btn d-btn-primary" type="submit" disabled={busy}>{busy ? "Creating…" : asDraft ? "Save draft" : "Create task"}</button>
        <label class="flex items-center gap-2 text-sm"><input class="d-checkbox d-checkbox-sm" type="checkbox" bind:checked={asDraft} /> Keep as a draft: no one picks it up until you promote it, and only what to do is needed</label>
        {#if lacks.length}<p class={["text-sm", tried ? "text-error" : "opacity-70"]} role="status">{stillNeeded(lacks)}</p>{/if}
      </div>
    </div>
  </form>
</section>
