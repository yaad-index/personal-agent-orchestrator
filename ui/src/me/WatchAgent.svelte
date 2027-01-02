<script lang="ts">
  import { onDestroy, tick } from "svelte";
  import type { WatchLine } from "../lib/api";
  import { watchURL } from "../lib/userApi";
  import { watch } from "../lib/watch";

  let { agent, onLost }: { agent: string; onLost: (err: unknown) => void } = $props();

  // A long watch keeps only its latest lines on the page.
  const keep = 1000;
  const levels = [
    { n: 1, label: "What it says" },
    { n: 2, label: "…and what it does" },
    { n: 3, label: "…and what comes back, and its thinking" },
    { n: 4, label: "Everything" },
  ];
  let level = $state(1);
  let lines: WatchLine[] = $state([]);
  let dropped = $state(0);
  let watching = $state(false);
  let error = $state("");
  let pane: HTMLElement | undefined = $state();
  let abort: AbortController | null = null;

  async function start() {
    stop();
    lines = [];
    dropped = 0;
    error = "";
    const ac = new AbortController();
    abort = ac;
    watching = true;
    try {
      await watch(agent, level, 0, add, ac.signal, watchURL(agent));
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "The watch ended.";
    } finally {
      if (abort === ac) {
        watching = false;
        abort = null;
      }
    }
  }

  function stop() {
    abort?.abort();
    abort = null;
    watching = false;
  }

  async function add(l: WatchLine) {
    lines.push(l);
    if (lines.length > keep) {
      dropped += lines.length - keep;
      lines.splice(0, lines.length - keep);
    }
    await tick();
    pane?.scrollTo({ top: pane.scrollHeight });
  }

  onDestroy(stop);
  const at = (t?: string) => (t ? new Date(t).toLocaleTimeString() : "");
</script>

<div class="flex flex-col gap-2">
  <div class="flex flex-wrap items-end gap-2">
    <label class="flex flex-col gap-1 text-sm">
      <span class="opacity-70">Show</span>
      <select class="d-select d-select-sm" bind:value={level} disabled={watching}>
        {#each levels as l (l.n)}<option value={l.n}>{l.label}</option>{/each}
      </select>
    </label>
    {#if watching}
      <button class="d-btn d-btn-sm d-btn-outline" onclick={stop}>Stop watching</button>
      <span class="flex items-center gap-2 text-sm opacity-70"><span class="d-status d-status-success animate-pulse"></span>following</span>
    {:else}
      <button class="d-btn d-btn-sm d-btn-primary" onclick={start}>Watch</button>
    {/if}
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft text-sm" role="alert">{error}</div>{/if}
  {#if watching || lines.length}
    <div class="h-[40vh] overflow-y-auto rounded-box border border-base-300 bg-base-200 p-2 font-mono text-xs" bind:this={pane} role="log" aria-live="polite">
      {#if dropped}<div class="opacity-60">{dropped} earlier lines are no longer shown.</div>{/if}
      {#each lines as l, i (i + dropped)}
        <div class={["py-0.5", l.history && "opacity-70"]}><span class="opacity-60">{at(l.time)}</span> <span class="wrap-any whitespace-pre-wrap">{l.text}</span></div>
      {/each}
      {#if watching && lines.length === 0}<div class="opacity-60">Waiting for it to say something…</div>{/if}
    </div>
  {/if}
</div>
