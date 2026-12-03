<script lang="ts">
  import { onMount } from "svelte";
  import { tags as loadTags, type Tag } from "../lib/api";
  import { rows, tagName, type TagMode } from "../lib/tags";

  let {
    value = $bindable([]),
    mode,
    legend,
    id = undefined,
    onLost,
  }: { value?: string[]; mode: TagMode; legend: string; id?: string; onLost: (err: unknown) => void } = $props();

  let known = $state.raw<Tag[]>([]);
  let loaded = $state(false);
  let error = $state("");
  // every tag the value has held while the page is open, so one unchecked
  // here can be checked again
  let kept = $state<string[]>([]);
  let added = $state<string[]>([]);
  let fresh = $state("");
  let freshError = $state("");

  $effect(() => {
    const missing = value.filter((t) => !kept.includes(t));
    if (missing.length) kept = [...kept, ...missing];
  });

  onMount(async () => {
    try {
      known = await loadTags();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the tags.";
    } finally {
      loaded = true;
    }
  });

  const listed = $derived(rows(known, mode, kept, added));

  function toggle(name: string, on: boolean) {
    value = on ? [...value.filter((t) => t !== name), name] : value.filter((t) => t !== name);
  }

  function add() {
    const t = fresh.trim();
    freshError = "";
    if (!t) return;
    if (!tagName.test(t)) {
      freshError = "A tag is lowercase letters, digits, '-' or '_'.";
      return;
    }
    if (!added.includes(t) && !known.some((k) => k.name === t)) added = [...added, t];
    toggle(t, true);
    fresh = "";
  }
</script>

<fieldset class="tags" {id}>
  <legend>{legend}</legend>
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if loaded && listed.length === 0}
    <p class="muted small">
      {#if mode === "held"}
        No agent or recipe here carries a tag yet, so nothing could run it. Give an agent a tag on its <a href="#/profiles">profile</a>, then
        come back.
      {:else}No tags are known here yet; add one below.{/if}
    </p>
  {/if}
  <div class="tag-list">
    {#each listed as r (r.name)}
      <label class="check tag">
        <input type="checkbox" checked={value.includes(r.name)} onchange={(e) => toggle(r.name, e.currentTarget.checked)} />
        <span>{r.name}</span>
        {#if r.note}<span class="badge" class:warn={r.warn}>{r.note}</span>{/if}
      </label>
    {/each}
  </div>
  {#if mode === "known"}
    <div class="row">
      <input
        aria-label="New tag"
        placeholder="new tag"
        bind:value={fresh}
        onkeydown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            add();
          }
        }}
      />
      <button type="button" onclick={add} disabled={!fresh.trim()}>Add</button>
    </div>
    {#if freshError}<p class="error" role="alert">{freshError}</p>{/if}
  {/if}
</fieldset>
