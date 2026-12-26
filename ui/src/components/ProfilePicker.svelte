<script lang="ts">
  import { onMount } from "svelte";
  import { launchProfiles, type LaunchProfile } from "../lib/api";

  let { value = $bindable(""), onLost }: { value?: string; onLost: (err: unknown) => void } = $props();
  let options = $state<LaunchProfile[]>([]);
  let error = $state("");
  onMount(() => {
    launchProfiles().then((list) => (options = list)).catch((err) => {
      onLost(err);
      error = "Could not load launch profiles.";
    });
  });
</script>

<label class="d-fieldset">
  <span class="d-fieldset-legend">Runtime profile</span>
  <select class="d-select w-full" bind:value>
    <option value="">Select a profile</option>
    {#if value && !options.some((p) => p.name === value)}
      <option {value}>{value} (unavailable)</option>
    {/if}
    {#each options as p (p.name)}
      <option value={p.name}>{p.name}{p.description ? " — " + p.description : ""}</option>
    {/each}
  </select>
</label>
{#if error}<p role="alert">{error}</p>{/if}
