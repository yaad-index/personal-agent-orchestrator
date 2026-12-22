<script lang="ts">
  import { onMount } from "svelte";
  import { draftProfile, templates, type Template } from "../lib/api";
  import TagPicker from "../components/TagPicker.svelte";

  let { onDraft, onLost }: { onDraft: (text: string) => void; onLost: (err: unknown) => void } = $props();
  let name = $state("");
  let workdir = $state("");
  // The templates the node can make a new agent's file on.
  let choices: Template[] = $state([]);
  let profile = $state("");
  let tags = $state<string[]>([]);
  let error = $state("");
  let busy = $state(false);

  onMount(async () => {
    try {
      choices = (await templates()).filter((t) => t.drafts && !t.error);
      if (choices.length === 1) profile = choices[0].name;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the templates.";
    }
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = "";
    try {
      const d = await draftProfile({
        name: name.trim(),
        workdir: workdir.trim(),
        profile,
        tags,
      });
      onDraft(d.text);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not make the profile.";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <p><a href="#/profiles">← Profiles</a></p>
  <h1>New agent</h1>
  <p class="muted">A starting agent file on a template. You can read and change all of it before it is created.</p>
  <form class="stack" onsubmit={submit}>
    <label for="name">Agent name</label>
    <input id="name" bind:value={name} placeholder="notes" required />
    <label for="workdir">Working directory (optional)</label>
    <input id="workdir" bind:value={workdir} placeholder="Let PAO create a private directory" />
    <p class="muted small">Leave blank for a private agent home. Tag mounts appear inside it. To use an existing directory, enter its absolute path.</p>
    <label for="template">Template</label>
    <select id="template" bind:value={profile} required>
      {#if choices.length !== 1}<option value="" disabled>Choose a template</option>{/if}
      {#each choices as t (t.name)}<option value={t.name}>{t.name}</option>{/each}
    </select>
    {#if choices.length === 0 && !error}<p class="muted">The node has no template in its profiles directory to make an agent on yet.</p>{/if}
    <TagPicker bind:value={tags} mode="known" legend="Tags" onLost={onLost} />
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button type="submit" disabled={busy || !name.trim() || !profile}>{busy ? "Working…" : "Continue"}</button>
  </form>
</section>
