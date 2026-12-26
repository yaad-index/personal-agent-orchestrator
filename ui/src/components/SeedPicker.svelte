<script lang="ts">
  // SeedPicker chooses what a launch from a profile starts from (ADR-0089): the
  // harvests of agents spawned from it, newest first, the latest complete one
  // chosen, or a fresh directory from the profile. A preset harvest, from
  // "Launch from this" on a harvest, is offered and chosen whatever its profile
  // (ADR-0096). It shows nothing for a profile with no harvests and no preset,
  // whose launch starts fresh.
  import { lineage, type Harvest } from "../lib/api";

  let {
    launchProfile,
    preset = null,
    seed = $bindable(""),
    id,
    plain = false,
  }: { launchProfile: string; preset?: Harvest | null; seed?: string; id: string; plain?: boolean } = $props();

  let list: Harvest[] = $state([]);

  $effect(() => {
    const r = launchProfile;
    const p = preset;
    list = [];
    seed = p?.complete ? p.id : "";
    if (!r) return;
    let live = true;
    lineage(r)
      .then((hs) => {
        if (!live) return;
        list = hs;
        if (!p) seed = hs.find((h) => h.complete)?.id ?? "";
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  });

  // foreign is the preset when it is not of the profile's lineage, offered first
  const foreign = $derived(preset && !list.some((h) => h.id === preset.id) ? preset : null);
  const options = $derived(foreign ? [foreign, ...list] : list);

  function label(h: Harvest): string {
    const when = new Date(h.time).toLocaleString();
    const files = `${h.files.length} file${h.files.length === 1 ? "" : "s"}`;
    const of = h !== foreign ? "" : h.profile ? `, a run of ${h.profile}` : ", a run of no profile";
    return `what ${h.label || h.agent} left${of}, ${when}, ${files}${h.complete ? "" : " (only in part, so not offered)"}`;
  }
</script>

{#snippet choices()}
  {#each options as h (h.id)}<option value={h.id} disabled={!h.complete}>{label(h)}</option>{/each}
  <option value="">a fresh directory from the profile</option>
{/snippet}

{#if options.length}
  {#if plain}
    <label for={id}>Starts from</label>
    <select {id} bind:value={seed}>{@render choices()}</select>
    <p class="muted small">A harvest becomes its working directory as that agent left it, and it is told so.</p>
  {:else}
    <label class="d-fieldset min-w-0 p-0 sm:col-span-2">
      <span class="d-fieldset-legend">Starts from</span>
      <select {id} class="d-select w-full min-w-0" bind:value={seed}>{@render choices()}</select>
      <span class="text-xs whitespace-normal opacity-70">
        A harvest becomes its working directory as that agent left it, and it is told so.{#if foreign && seed === foreign.id}{" "}This one is not of {launchProfile}'s runs: the agent runs as {launchProfile} says, and gets that harvest's files, with whatever they hold.{/if}
      </span>
    </label>
  {/if}
{/if}
