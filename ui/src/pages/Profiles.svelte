<script lang="ts">
  import { onMount } from "svelte";
  import { templates, type Template } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let tmpls: Template[] | null = $state(null);
  let error = $state("");

  onMount(() => {
    templates().then(
      (t) => (tmpls = t),
      (err) => {
        onLost(err);
        error = err instanceof Error ? err.message : "Could not load the templates.";
      },
    );
  });
</script>

<section>
  <h1>Templates</h1>
  <p class="muted">A template says how to run a backend; the <a href="#/launch-profiles">launch profiles</a> every agent starts from run on one. Templates are edited as files in the profiles directory.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if tmpls && tmpls.length === 0}
    <p class="muted">No templates yet.</p>
  {:else if tmpls}
    <table class="trim">
      <thead>
        <tr><th>Template</th><th>Backend</th></tr>
      </thead>
      <tbody>
        {#each tmpls as t (t.name)}
          <tr>
            <td><a href={"#/templates/" + encodeURIComponent(t.name)}>{t.name}</a></td>
            <td>{#if t.error}<span class="badge warn">Invalid</span>{:else}{t.backend}{/if}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>
