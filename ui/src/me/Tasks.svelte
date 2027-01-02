<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { Board } from "../lib/me.svelte";
  import { tasks as loadTasks, type MyTask } from "../lib/userApi";

  let { onLost }: { onLost: (err: unknown) => void } = $props();

  // the session's own: a late answer after a sign-out reaches no one
  const board = new Board<MyTask>(loadTasks, untrack(() => onLost));
  // the task unfolded
  let open = $state("");

  onMount(() => {
    board.refresh();
    const every = setInterval(() => !document.hidden && board.poll(), 30_000);
    return () => {
      clearInterval(every);
      board.dispose();
    };
  });

  const when = (t: string) => new Date(t).toLocaleString();
  const ended = (s: string) => s === "done" || s === "failed" || s === "canceled";
  let current = $derived(board.list.filter((t) => !ended(t.status)));
  let past = $derived(board.list.filter((t) => ended(t.status)));
</script>

{#snippet card(t: MyTask)}
  <li class="d-card d-card-border bg-base-100">
    <div class="d-card-body gap-2 p-4">
      <button class="flex flex-wrap items-center gap-2 text-left" onclick={() => (open = open === t.id ? "" : t.id)} aria-expanded={open === t.id}>
        <span class="font-semibold">{t.title}</span>
        <span class="d-badge d-badge-sm">{t.status}</span>
        {#if t.assignee}<span class="text-sm opacity-70">with {t.assignee}</span>{/if}
        <span class="text-xs opacity-60">updated {when(t.updated)}</span>
      </button>
      {#if open === t.id}
        <div class="flex flex-col gap-2 text-sm">
          <p class="wrap-any whitespace-pre-wrap">{t.description}</p>
          <p><span class="opacity-70">Done when:</span> <span class="wrap-any whitespace-pre-wrap">{t.done}</span></p>
          <p class="font-mono text-xs opacity-60">{t.id}</p>
          {#if t.log?.length}
            <ul class="flex flex-col gap-1 border-l-2 border-base-300 pl-3 text-xs">
              {#each t.log as e, i (i)}
                <li><span class="opacity-60">{when(e.at)} · {e.by}</span> {e.status ? `→ ${e.status}` : ""} <span class="wrap-any whitespace-pre-wrap">{e.text ?? ""}</span></li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}
    </div>
  </li>
{/snippet}

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Your tasks</h1>
    <p class="mt-1 max-w-2xl opacity-70">The tasks you own, newest first, refreshed every half minute. Create and change them in chat for now.</p>
  </div>
  {#if board.stale}<div class="d-alert d-alert-warning d-alert-soft" role="alert">The list may be out of date: {board.stale}</div>{/if}
  {#if board.loaded && board.list.length === 0}<p class="opacity-70">You have no tasks.</p>{/if}
  {#if current.length}<ul class="flex flex-col gap-3">{#each current as t (t.id)}{@render card(t)}{/each}</ul>{/if}
  {#if past.length}
    <h2 class="font-semibold opacity-80">Ended</h2>
    <ul class="flex flex-col gap-3">{#each past as t (t.id)}{@render card(t)}{/each}</ul>
  {/if}
</section>
