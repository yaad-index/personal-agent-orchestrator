<script lang="ts">
  import { onMount } from "svelte";
  import { profiles, type ProfileFile } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: ProfileFile[] | null = $state(null);
  let error = $state("");

  onMount(() => {
    profiles().then(
      (rows) => (list = rows),
      (err) => {
        onLost(err);
        error = err instanceof Error ? err.message : "Could not load the profiles.";
      },
    );
  });
</script>

<section>
  <h1>Profiles</h1>
  <p class="muted">Open a profile to inspect its settings or start an agent. Edit the YAML files in the profiles directory.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list && list.length === 0}
    <p class="muted">No profiles yet.</p>
  {:else if list}
    <table class="trim">
      <thead>
        <tr><th>Profile</th><th>Backend</th><th>Model</th><th>Account</th><th>Description or error</th></tr>
      </thead>
      <tbody>
        {#each list as p (p.name)}
          <tr>
            <td>{#if p.error}<code>{p.name}.yaml</code>{:else}<a href={"#/profiles/" + encodeURIComponent(p.name)}>{p.name}</a>{/if}</td>
            <td>{p.backend || "—"}</td>
            <td>{p.model || (p.error ? "—" : "default")}</td>
            <td>{p.account || "—"}</td>
            <td>{#if p.error}<span class="error">{p.error}</span>{:else}{p.description || "—"}{/if}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .error { overflow-wrap: anywhere; }
</style>
