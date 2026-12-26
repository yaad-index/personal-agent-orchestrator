<script lang="ts">
  import { onMount } from "svelte";
  import { harvests, deleteHarvest, type Harvest } from "../lib/api";
  import { size } from "../lib/size";
  import { byLaunchProfile, curated, origin, name } from "../lib/harvests";
  import { matches } from "../lib/approvals";
  import TagChip from "../components/TagChip.svelte";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list = $state<Harvest[] | null>(null);
  let error = $state("");
  let notice = $state("");
  let busy = $state("");

  // what narrows the list: an agent, a profile, a tag, a label or an id
  let filter = $state("");
  const filtering = $derived(filter.trim() !== "");
  // the profiles opened or closed by a click; one never clicked is open only
  // while the list is filtered
  let opened: Record<string, boolean> = $state({});
  const isOpen = (key: string) => opened[key] ?? filtering;
  // the harvests whose details are shown
  let shown: Record<string, boolean> = $state({});

  async function load() {
    try {
      list = await harvests();
      error = "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the harvests.";
    }
  }
  onMount(load);

  const groups = $derived(
    byLaunchProfile(
      (list ?? []).filter((h) => matches(filter, [h.id, h.agent, h.recipe, h.label, h.seed, h.requester, ...(h.tags ?? [])])),
      filtering,
    ),
  );

  async function remove(h: Harvest) {
    const on = (list ?? []).filter((x) => x.seed === h.id).length;
    const note = on ? ` ${on} harvest${on === 1 ? " was" : "s were"} made on top of it; ${on === 1 ? "it stays" : "they stay"}.` : "";
    if (!confirm(`Delete ${name(h)} (${h.id})? Its ${h.files.length} file(s) are gone for good.${note}`)) return;
    busy = h.id;
    error = "";
    notice = "";
    try {
      await deleteHarvest(h.id);
      notice = `Deleted ${h.id}.`;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not delete the harvest.";
    } finally {
      busy = "";
      await load();
    }
  }
</script>

<section class="flex flex-col gap-6">
  <div class="flex flex-wrap items-end justify-between gap-3">
    <div>
      <h1 class="text-2xl font-bold tracking-tight">Harvests</h1>
      <p class="mt-1 max-w-2xl opacity-70">What temporary agents left in their working directories when they ended, by profile, each under the harvest it was made on top of.</p>
    </div>
    <button class="d-btn d-btn-ghost d-btn-sm" onclick={load}>Refresh</button>
  </div>

  <label class="d-input w-full max-w-xl">
    <span class="opacity-60" aria-hidden="true">⌕</span>
    <input type="search" class="grow" aria-label="Filter by agent, launchProfile, tag, label or id" placeholder="Filter by agent, launchProfile, tag, label or id" bind:value={filter} />
  </label>

  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if notice}<div class="d-alert d-alert-success d-alert-soft" role="status">{notice}</div>{/if}

  {#if list === null}
    {#if !error}<div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>{/if}
  {:else if list.length === 0}
    <div class="d-card d-card-border bg-base-100"><div class="d-card-body p-4 opacity-70">No harvests on this node. A temporary agent's working directory is harvested when it is ended.</div></div>
  {:else if groups.length === 0}
    <p class="text-sm opacity-70">No harvest matches the filter.</p>
  {:else}
    <ul class="flex flex-col gap-2">
      {#each groups as g (g.launchProfile)}
        {@const key = "r:" + g.launchProfile}
        <li class="d-card d-card-border bg-base-100 shadow-xs">
          <div class="p-2">
            <button type="button" class="flex w-full cursor-pointer items-center gap-2 rounded-field px-2 py-1.5 text-left hover:bg-base-200" aria-expanded={isOpen(key)} onclick={() => (opened[key] = !isOpen(key))}>
              <span class={["inline-block w-3 shrink-0 text-xs opacity-60 transition-transform", isOpen(key) && "rotate-90"]} aria-hidden="true">▶</span>
              {#if g.launchProfile}<span class="wrap-any min-w-0 font-semibold">{g.launchProfile}</span>{:else}<span class="min-w-0 font-semibold opacity-70">No profile recorded</span>{/if}
              <span class="d-badge d-badge-sm d-badge-ghost ms-auto shrink-0">{g.rows.length} · {size(g.bytes)}</span>
            </button>
            {#if isOpen(key)}
              <ul class="divide-y divide-base-300 px-2">
                {#each g.rows as r (r.h.id)}
                  {@const h = r.h}
                  <li class="py-2" style:padding-inline-start={`${Math.min(r.depth, 6) * 1.25}rem`}>
                    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                      <button type="button" class="flex min-w-0 flex-1 basis-60 cursor-pointer items-baseline gap-2 text-left" aria-expanded={!!shown[h.id]} title="Show its details" onclick={() => (shown[h.id] = !shown[h.id])}>
                        {#if r.depth > 0}<span class="shrink-0 opacity-50" aria-label="made on top of the one above">↳</span>{/if}
                        <span class="wrap-any min-w-0 font-semibold">{name(h)}</span>
                        <span class="shrink-0 text-xs opacity-60">{new Date(h.time).toLocaleString()}</span>
                        <span class="shrink-0 text-xs opacity-60">{h.files.length} file{h.files.length === 1 ? "" : "s"} · {size(h.bytes)}</span>
                      </button>
                      <div class="flex flex-wrap items-center gap-1">
                        {#if !h.complete}<span class="d-badge d-badge-sm d-badge-warning">incomplete</span>{/if}
                        {#if curated(h)}<span class="d-badge d-badge-sm d-badge-info" title="The operator added or deleted files since its run">changed</span>{/if}
                        {#if r.depth === 0 && !h.seed && !h.fresh}<span class="d-badge d-badge-sm d-badge-ghost" title="It is from before pao recorded what a harvest was made on top of">seed not recorded</span>{/if}
                        {#if r.parentGone}<span class="d-badge d-badge-sm d-badge-ghost" title={"Made on top of " + h.seed + ", which is not in this list"}>seed gone</span>{/if}
                        <a class="d-btn d-btn-xs d-btn-ghost" href={"#/harvests/" + encodeURIComponent(h.id)}>Open</a>
                        <button class="d-btn d-btn-xs d-btn-ghost text-error" disabled={!!busy} onclick={() => remove(h)}>{busy === h.id ? "Deleting…" : "Delete"}</button>
                      </div>
                    </div>
                    {#if shown[h.id]}
                      <dl class="mt-2 grid grid-cols-[max-content_1fr] gap-x-3 gap-y-1 rounded-field bg-base-200 p-3 text-sm">
                        <dt class="opacity-60">id</dt><dd class="wrap-any font-mono">{h.id}</dd>
                        <dt class="opacity-60">agent</dt><dd class="wrap-any">{h.agent}</dd>
                        <dt class="opacity-60">made</dt>
                        <dd class="wrap-any">{#if h.seed}made on top of <a class="d-link" href={"#/harvests/" + encodeURIComponent(h.seed)}>{h.seed}</a>{:else}{origin(h)}{/if}</dd>
                        <dt class="opacity-60">tags</dt>
                        <dd class="flex flex-wrap gap-1">{#each h.tags ?? [] as t (t)}<TagChip name={t} />{:else}<span class="opacity-60">none</span>{/each}</dd>
                        <dt class="opacity-60">ended by</dt><dd>{h.requester}</dd>
                      </dl>
                    {/if}
                  </li>
                {/each}
              </ul>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</section>
