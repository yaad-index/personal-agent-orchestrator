<script lang="ts">
  import { onMount } from "svelte";
  import { harvest, harvests, deleteHarvest, harvestFileURL, harvestFileBytes, type Harvest, type HarvestFile } from "../lib/api";
  import { size } from "../lib/size";
  import { curated, name } from "../lib/harvests";
  import TagChip from "../components/TagChip.svelte";

  let { id, onLost }: { id: string; onLost: (err: unknown) => void } = $props();
  let h = $state<Harvest | null>(null);
  // the harvests made on top of this one
  let onTop = $state<Harvest[]>([]);
  let busy = $state("");
  let error = $state("");

  // A harvest held by another node is read here but changed only on its own
  // node.
  const remote = $derived(id.includes(":"));

  const fail = (err: unknown, fallback: string) => {
    onLost(err);
    error = err instanceof Error ? err.message : fallback;
  };

  onMount(async () => {
    try {
      h = await harvest(id);
    } catch (err) {
      fail(err, "Could not load the harvest.");
    }
    if (!remote) {
      harvests()
        .then((all) => (onTop = all.filter((x) => x.seed === id)))
        .catch(onLost);
    }
  });

  // --- the files, by their top directory

  interface Dir {
    dir: string;
    files: HarvestFile[];
    bytes: number;
  }
  const dirs = $derived.by(() => {
    const top: HarvestFile[] = [];
    const by = new Map<string, HarvestFile[]>();
    for (const f of h?.files ?? []) {
      const at = f.path.indexOf("/");
      if (at < 0) top.push(f);
      else by.set(f.path.slice(0, at), [...(by.get(f.path.slice(0, at)) ?? []), f]);
    }
    const out: Dir[] = [...by].sort(([a], [b]) => a.localeCompare(b)).map(([dir, files]) => ({ dir, files, bytes: files.reduce((n, f) => n + f.size, 0) }));
    return { top, dirs: out };
  });
  let openDir: Record<string, boolean> = $state({});

  // A file is shown here only as text, escaped, and only when it is small
  // and reads as UTF-8; anything else downloads. It is never shown as a page.
  const maxShown = 1 << 20;
  type Shown = { text: string } | { binary: true } | { error: string };
  let shown: Record<string, Shown | "loading"> = $state({});
  async function toggleFile(f: HarvestFile) {
    if (shown[f.path]) {
      delete shown[f.path];
      return;
    }
    shown[f.path] = "loading";
    try {
      const bytes = await harvestFileBytes(id, f.path);
      try {
        shown[f.path] = { text: new TextDecoder("utf-8", { fatal: true }).decode(bytes) };
      } catch {
        shown[f.path] = { binary: true };
      }
    } catch (err) {
      onLost(err);
      shown[f.path] = { error: err instanceof Error ? err.message : "Could not read it." };
    }
  }

  async function remove() {
    if (!h) return;
    const note = onTop.length ? ` ${onTop.length} harvest${onTop.length === 1 ? " was" : "s were"} made on top of it; ${onTop.length === 1 ? "it stays" : "they stay"}.` : "";
    if (!confirm(`Delete ${name(h)} (${id})? Its files are gone for good.${note}`)) return;
    busy = "delete";
    error = "";
    try {
      await deleteHarvest(id);
      location.hash = "#/harvests";
    } catch (err) {
      fail(err, "Could not delete the harvest.");
      busy = "";
    }
  }

  const when = (t: string) => new Date(t).toLocaleString();
  const opLabel = { add: "added", delete: "deleted", label: "named it" } as const;
</script>

{#snippet fileRow(f: HarvestFile, shownPath: string)}
  {@const s = shown[f.path]}
  <li class="flex flex-col gap-1 py-1.5">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span class="wrap-any min-w-0 flex-1 basis-48 font-mono text-sm" title={f.path}>{shownPath}</span>
      {#if f.added}<span class="d-badge d-badge-sm d-badge-info" title={"Added by the operator " + when(f.added)}>added</span>{/if}
      <span class="shrink-0 text-xs opacity-60">{size(f.size)}</span>
      <div class="flex items-center gap-1">
        {#if f.size <= maxShown}
          <button class="d-btn d-btn-xs d-btn-ghost" aria-expanded={!!s} onclick={() => toggleFile(f)}>{s ? "Close" : "Open"}</button>
        {/if}
        <a class="d-btn d-btn-xs d-btn-ghost" href={harvestFileURL(id, f.path)} download={f.path.split("/").pop() || f.path}>Download</a>
      </div>
    </div>
    {#if s === "loading"}
      <span class="d-loading d-loading-dots d-loading-sm opacity-60"></span>
    {:else if s && "text" in s}
      <pre class="wrap-any max-h-96 overflow-auto rounded-field bg-base-200 p-3 text-sm whitespace-pre-wrap">{s.text}</pre>
    {:else if s && "binary" in s}
      <p class="text-sm opacity-70">Not text: download it to look at it.</p>
    {:else if s && "error" in s}
      <p class="text-sm text-error">{s.error}</p>
    {/if}
  </li>
{/snippet}

<section class="flex flex-col gap-6">
  <a class="d-link text-sm opacity-80" href="#/harvests">← Harvests</a>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}

  {#if h}
    <div class="flex flex-col gap-2">
      <div class="flex flex-wrap items-center gap-2">
        <h1 class="wrap-any text-2xl font-bold tracking-tight">{name(h)}</h1>
        {#if !h.complete}<span class="d-badge d-badge-warning">incomplete</span>{/if}
        {#if curated(h)}<span class="d-badge d-badge-info">changed since its run</span>{/if}
        {#if !remote}
          {#if h.complete}
            <a class="d-btn d-btn-xs d-btn-primary" href={"#/agents?" + new URLSearchParams({ seed: h.id })} title="Start a temporary agent whose working directory is this harvest">Launch from this</a>
          {:else}
            <span class="d-btn d-btn-xs d-btn-disabled" title="Only in part, so a launch can't start from it">Launch from this</span>
          {/if}
        {/if}
      </div>
      <p class="wrap-any font-mono text-xs opacity-60">{h.id}</p>
      <p class="text-sm opacity-80">
        From {h.agent}{h.profile ? `, of ${h.profile}` : ""}{#if h.legacy_origin} (legacy origin {h.legacy_origin}){/if} · {when(h.time)} · ended by {h.requester}
      </p>
      <p class="text-sm opacity-80">
        {#if h.seed}
          Made on top of <a class="d-link" href={"#/harvests/" + encodeURIComponent(h.seed)}>{h.seed}</a>.
        {:else if h.fresh}
          Made fresh, from its profile's source.{#if h.checkout} Checked out <code>{h.checkout}</code>.{/if}
        {:else if remote}
          What it was made on top of is not known here: another node holds it.
        {:else}
          What it was made on top of was not recorded: it is from before pao recorded it.
        {/if}
        {#if onTop.length}
          Made on top of it:
          {#each onTop as o, i (o.id)}{i ? ", " : ""}<a class="d-link" href={"#/harvests/" + encodeURIComponent(o.id)}>{name(o)}</a>{/each}.
        {/if}
      </p>
      {#if h.tags?.length}<div class="flex flex-wrap gap-1.5">{#each h.tags ?? [] as t (t)}<TagChip name={t} />{/each}</div>{/if}
      {#if remote}<p class="text-sm opacity-70">Another node holds this harvest: it is read here, and changed on its own node.</p>{/if}
    </div>

    {#if !h.complete}
      <div class="d-alert d-alert-warning d-alert-soft">Incomplete: a limit stopped the copy, so some files were not captured. The agent's working directory was kept.</div>
    {/if}

    <div class="d-card d-card-border bg-base-100">
      <div class="d-card-body gap-3 p-5">
        <h2 class="d-card-title text-lg">Files <span class="text-sm font-normal opacity-60">{h.files.length} · {size(h.bytes)}</span></h2>
        <p class="text-sm opacity-70">A small text file opens here as plain text. Anything else downloads.</p>
        {#if h.files.length === 0}
          <p class="text-sm opacity-70">No files.</p>
        {:else}
          <ul class="flex flex-col">
            {#each dirs.dirs as d (d.dir)}
              <li class="rounded-box border border-base-300 my-0.5">
                <button type="button" class="flex w-full cursor-pointer items-center gap-2 rounded-field px-2 py-1.5 text-left hover:bg-base-200" aria-expanded={!!openDir[d.dir]} onclick={() => (openDir[d.dir] = !openDir[d.dir])}>
                  <span class={["inline-block w-3 shrink-0 text-xs opacity-60 transition-transform", openDir[d.dir] && "rotate-90"]} aria-hidden="true">▶</span>
                  <span class="wrap-any min-w-0 font-mono text-sm font-semibold">{d.dir}/</span>
                  <span class="d-badge d-badge-sm d-badge-ghost ms-auto shrink-0">{d.files.length} · {size(d.bytes)}</span>
                </button>
                {#if openDir[d.dir]}
                  <ul class="divide-y divide-base-300 px-3">
                    {#each d.files as f (f.path)}{@render fileRow(f, f.path.slice(d.dir.length + 1))}{/each}
                  </ul>
                {/if}
              </li>
            {/each}
          </ul>
          {#if dirs.top.length}
            <ul class="divide-y divide-base-300 px-2">
              {#each dirs.top as f (f.path)}{@render fileRow(f, f.path)}{/each}
            </ul>
          {/if}
        {/if}

      </div>
    </div>

    {#if h.changes?.length}
      <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
        <summary class="d-collapse-title text-sm font-semibold">Changes since its run <span class="font-normal opacity-60">{h.changes.length}</span></summary>
        <div class="d-collapse-content">
          <ul class="flex flex-col gap-1 text-sm">
            {#each h.changes as c, i (i)}
              <li class="flex flex-wrap gap-x-2">
                <span class="opacity-60">{when(c.time)}</span>
                <span>{c.by} {opLabel[c.op]}</span>
                {#if c.op === "label"}<span>{c.label ? `“${c.label}”` : "(name taken away)"}</span>{:else}<code class="wrap-any">{c.path}</code>{/if}
              </li>
            {/each}
          </ul>
        </div>
      </details>
    {/if}

    {#if h.skipped?.length}
      <details class="d-collapse d-collapse-arrow d-card-border bg-base-100">
        <summary class="d-collapse-title text-sm font-semibold">Not copied <span class="font-normal opacity-60">{h.skipped_total ?? h.skipped.length}</span></summary>
        <div class="d-collapse-content">
          <ul class="flex flex-col gap-1 text-sm">
            {#each h.skipped as s (s.path)}<li><code class="wrap-any">{s.path}</code> <span class="opacity-60">— {s.reason}</span></li>{/each}
          </ul>
          {#if (h.skipped_total ?? 0) > h.skipped.length}<p class="text-sm opacity-60">and {(h.skipped_total ?? 0) - h.skipped.length} more.</p>{/if}
        </div>
      </details>
    {/if}

    <div>
      <button class="d-btn d-btn-sm d-btn-outline d-btn-error" disabled={!!busy} onclick={remove}>{busy === "delete" ? "Deleting…" : "Delete this harvest"}</button>
    </div>
  {:else if !error}
    <div class="flex justify-center py-12"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
  {/if}
</section>
