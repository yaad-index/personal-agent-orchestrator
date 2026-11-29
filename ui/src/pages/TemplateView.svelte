<script lang="ts">
  import { onMount } from "svelte";
  import { template, type TemplateFile } from "../lib/api";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let t: TemplateFile | null = $state(null);
  let error = $state("");

  onMount(async () => {
    try {
      t = await template(name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the template.";
    }
  });
</script>

<section>
  <p><a href="#/profiles">← Profiles</a></p>
  <div class="heading">
    <h1>{name}</h1>
    {#if t}<span class="badge" class:warn={!!t.error}>{t.error ? "Invalid" : t.backend}</span>{/if}
  </div>
  <p class="muted">A template, read-only here: change it as the file {name}.yaml in the profiles directory. The node reads templates when it starts, so a change applies when pao restarts, or to one agent when its file is saved again here.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if t?.error}<p class="error">{t.error}</p>{/if}
  {#if t}
    <label for="template-text">{name}.yaml</label>
    <textarea id="template-text" class="code" spellcheck="false" rows="22" readonly value={t.text}></textarea>
  {/if}
</section>
