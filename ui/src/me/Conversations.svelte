<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { Board } from "../lib/me.svelte";
  import { conversations as loadConversations, type Conversation } from "../lib/userApi";

  let { onLost }: { onLost: (err: unknown) => void } = $props();

  // the session's own: a late answer after a sign-out reaches no one
  const board = new Board<Conversation>(loadConversations, untrack(() => onLost));

  onMount(() => {
    board.refresh();
    const every = setInterval(() => !document.hidden && board.poll(), 30_000);
    return () => {
      clearInterval(every);
      board.dispose();
    };
  });
</script>

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Your conversations</h1>
    <p class="mt-1 max-w-2xl opacity-70">The chat channels you added and still own. Add and remove them in chat with <code>/pao channels</code>.</p>
  </div>
  {#if board.stale}<div class="d-alert d-alert-warning d-alert-soft" role="alert">The list may be out of date: {board.stale}</div>{/if}
  {#if board.loaded && board.list.length === 0}<p class="opacity-70">You have added no channels.</p>{/if}
  <ul class="flex flex-col gap-2">
    {#each board.list as c (c.name)}
      <li class="d-card d-card-border bg-base-100">
        <div class="d-card-body flex-row flex-wrap items-center gap-2 p-3">
          <span class="font-semibold">{c.name}</span>
          <span class="d-badge d-badge-sm">{c.provider}</span>
          {#if !c.applied}<span class="d-badge d-badge-sm d-badge-warning">applied when pao next starts</span>{/if}
        </div>
      </li>
    {/each}
  </ul>
</section>
