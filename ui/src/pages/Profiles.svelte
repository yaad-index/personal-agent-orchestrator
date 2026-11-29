<script lang="ts">
  import { onMount } from "svelte";
  import { profiles, templates, type Profile, type Template } from "../lib/api";
  import { statusLabel } from "../lib/status";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: Profile[] | null = $state(null);
  let tmpls: Template[] | null = $state(null);
  let error = $state("");

  let tmplError = $state("");

  // The two lists load on their own, so one failing leaves the other shown.
  onMount(() => {
    profiles().then(
      (l) => (list = l),
      (err) => {
        onLost(err);
        error = err instanceof Error ? err.message : "Could not load the agents.";
      },
    );
    templates().then(
      (t) => (tmpls = t),
      (err) => {
        onLost(err);
        tmplError = err instanceof Error ? err.message : "Could not load the templates.";
      },
    );
  });
</script>

<section>
  <div class="heading">
    <h1>Profiles</h1>
    <a class="button" href="#/profiles/new">New agent</a>
  </div>
  <p class="muted">A template says how to run a backend; each agent runs on one, with its own name, tags and working directory.</p>
  <h2>Agents</h2>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list && list.length === 0}
    <p class="muted">No agents yet.</p>
  {:else if list}
    <table class="trim">
      <thead>
        <tr><th>Agent</th><th>Status</th><th>Template</th><th>Tags</th><th>File</th></tr>
      </thead>
      <tbody>
        {#each list as p (p.file)}
          <tr>
            <td><a href={"#/profiles/" + encodeURIComponent(p.file)}>{p.name || "—"}</a>{#if p.running}<span class="muted"> · running</span>{/if}</td>
            <td><span class="badge" class:warn={p.status !== "loaded"}>{statusLabel(p.status)}</span></td>
            <td>{#if p.template}<a href={"#/templates/" + encodeURIComponent(p.template)}>{p.template}</a>{:else}—{/if}</td>
            <td>{p.tags.join(", ") || "—"}</td>
            <td class="muted">{p.file}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
  <h2>Templates</h2>
  <p class="muted">Edited as files in the profiles directory.</p>
  {#if tmplError}<p class="error" role="alert">{tmplError}</p>{/if}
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
