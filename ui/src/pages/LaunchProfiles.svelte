<script lang="ts">
  import { onMount } from "svelte";
  import { launchProfileFailures, launchProfiles, type LaunchProfile, type LaunchProfileFailure } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: LaunchProfile[] | null = $state(null);
  let failed: LaunchProfileFailure[] = $state([]);
  let error = $state("");

  onMount(async () => {
    try {
      [list, failed] = await Promise.all([launchProfiles(), launchProfileFailures()]);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the profiles.";
    }
  });
</script>

<section>
  <h1>Launch profiles</h1>
  <p class="muted">
    Launch profiles define the runtime and fresh working directory. Select tags when starting an agent. Spawn one from <a href="#/agents">Agents</a>.
  </p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if failed.length}
    <div class="error" role="alert">
      <p>These profile files could not be read, so nothing spawns from them until they are fixed. The other profiles are unaffected.</p>
      <ul>
        {#each failed as f (f.file + f.error)}
          <li><code>{f.file}</code>: {f.error}</li>
        {/each}
      </ul>
    </div>
  {/if}
  {#if list && list.length === 0}
    <p class="muted">No profiles on this node.</p>
  {:else if list}
    <table class="trim">
      <thead>
        <tr><th>Profile</th><th>Backend</th><th>Model</th><th>Account</th><th>Description</th></tr>
      </thead>
      <tbody>
        {#each list as r (r.name)}
          <tr>
            <td><a href={"#/launch-profiles/" + encodeURIComponent(r.name)}>{r.name}</a></td>
            <td>{r.backend}</td>
            <td>{r.model || "default"}</td>
            <td>{r.account || "—"}</td>
            <td class="muted">{r.description}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .error {
    overflow-wrap: anywhere;
  }
</style>
