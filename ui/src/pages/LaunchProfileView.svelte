<script lang="ts">
  import { onMount } from "svelte";
  import { launchProfile, type LaunchProfileDetail } from "../lib/api";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let r: LaunchProfileDetail | null = $state(null);
  let error = $state("");
  onMount(() => {
    launchProfile(name).then((profile) => (r = profile)).catch((err) => {
      onLost(err);
      error = "Could not load the profile.";
    });
  });
</script>

<section>
  <p><a href="#/launch-profiles">← Launch profiles</a></p>
  <div class="heading">
    <h1>{name}</h1>
    {#if r}<span class="badge">{r.backend}</span>{/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if r}
    {#if r.description}<p>{r.description}</p>{/if}
    <p class="muted small">Its file is read-only here: change it as <code>{r.file}</code> in the profiles directory. A change applies to the next spawn.</p>

    <h2>Runs on</h2>
    <p>
      <span class="muted">Backend:</span> {r.backend}
      <br /><span class="muted">Model:</span> {r.model || "backend default"}
      <br /><span class="muted">Instructions:</span> {r.instructions || "none"}
      <br /><span class="muted">Shared login:</span> {r.share_login ? "yes" : "no"}
      <br /><span class="muted">Account:</span> {#if r.account}{r.account}{:else}<span class="muted">none named</span>{/if}
      <br /><span class="muted">Transcript:</span> {r.format}, {#if r.transcript}<code>{r.transcript}</code>{:else}<span class="muted">located by the backend from the working directory</span>{/if}
    </p>
    <label for="launchProfile-command">Startup command</label>
    <textarea id="launchProfile-command" class="code" spellcheck="false" rows="3" readonly value={r.command}></textarea>
    <p class="muted small">At spawn <code>{"{model}"}</code>, <code>{"{name}"}</code>, <code>{"{workdir}"}</code> and <code>{"{tools}"}</code> become the model, agent's name, its working directory and its tool set.</p>

    <h2>Startup tools</h2>
    <p>
      <span class="muted">Tool set:</span>
      {#if r.tools.length}{#each r.tools as t, i (t)}{#if i > 0}{", "}{/if}<code>{t}</code>{/each}{:else}<span class="muted">none</span>{/if}
    </p>
    <h2>Working directory</h2>
    {#if r.workdir.git}
      <p>A clone of <code>{r.workdir.git.url}</code>{#if r.workdir.git.ref}{" "}at <code>{r.workdir.git.ref}</code>{/if}{#if r.workdir.git.dir} in <code>{r.workdir.git.dir}</code>{/if}.</p>
    {:else if r.workdir.files.length}
      <p>
        Files pushed into a fresh directory:
        {#each r.workdir.files as f, i (f)}{#if i > 0}{", "}{/if}<code>{f}</code>{/each}
      </p>
    {:else}
      <p>Empty private directory.</p>
    {/if}

    <h2>Agents spawned from it</h2>
    {#if r.agents.length}
      <p>{#each r.agents as a, i (a)}{#if i > 0}{", "}{/if}<a href={"#/watch/" + encodeURIComponent(a)}>{a}</a>{/each}</p>
    {:else}
      <p class="muted">None on this node now.</p>
    {/if}

    <a class="d-btn d-btn-primary" href={"#/agents?profile=" + encodeURIComponent(name)}>Start with this profile</a>
  {/if}
</section>

<style>
  section {
    overflow-wrap: break-word;
  }
  .small {
    font-size: 0.9rem;
  }
</style>
