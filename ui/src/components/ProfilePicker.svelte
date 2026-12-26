<script lang="ts">
  import { onMount } from "svelte";
  import { launchProfiles, type LaunchProfile } from "../lib/api";

  let { value = $bindable(""), onLost }: { value?: string; onLost: (err: unknown) => void } = $props();
  let options = $state<LaunchProfile[]>([]);
  const selected = $derived(options.find((p) => p.name === value));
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
{#if selected}
  <p class="text-sm opacity-80">{selected.backend} · {selected.model || "default model"} · {selected.account || "no named account"}
    <a class="d-link" href={"#/launch-profiles/" + encodeURIComponent(selected.name)}>View settings</a>
  </p>
{/if}
{#if error}<p role="alert">{error}</p>{/if}
