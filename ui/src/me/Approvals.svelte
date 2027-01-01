<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { Board, type Count } from "../lib/me.svelte";
  import { questions as loadQuestions, answer, type Decision, type Question } from "../lib/userApi";

  let { onLost, onCount }: { onLost: (err: unknown) => void; onCount: () => Count } = $props();

  // the session's own: a late answer after a sign-out reaches no one
  const [lost, count] = untrack(() => [onLost, onCount]);
  // the badge follows only the refreshes the board keeps, failures included
  const board = new Board<Question>(loadQuestions, lost, () => {
    const c = count();
    return { kept: (q) => c.set(q.length), failed: c.fail };
  });
  // the reason typed for a denial, by question
  let reasons: Record<string, string> = $state({});

  onMount(() => {
    board.refresh();
    const every = setInterval(() => {
      if (!document.hidden && board.idle) board.poll();
    }, 10_000);
    return () => {
      clearInterval(every);
      board.dispose();
    };
  });

  // decide answers q. Answered elsewhere, or no longer waiting: the node says
  // so, and the refresh after drops it from the list.
  async function decide(q: Question, d: Decision, scope = "") {
    if (board.busy(q.id)) return;
    if (await board.act(q.id, () => answer(q.id, d, d === "deny" ? (reasons[q.id] ?? "").trim() : "", scope))) delete reasons[q.id];
    await board.refresh();
  }

  const when = (t: string) => new Date(t).toLocaleString();
</script>

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Approvals</h1>
    <p class="mt-1 max-w-2xl opacity-70">What your agents are waiting for you to allow, oldest first. An answer given in chat takes it off this list too.</p>
  </div>
  {#if board.stale}<div class="d-alert d-alert-warning d-alert-soft" role="alert">The list may be out of date: {board.stale}</div>{/if}
  {#if board.error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{board.error}</div>{/if}
  {#if board.loaded && board.list.length === 0}<p class="opacity-70">Nothing is waiting for you.</p>{/if}
  <ul class="flex flex-col gap-3">
    {#each board.list as q (q.id)}
      <li class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-2 p-4">
          <div class="flex flex-wrap items-center gap-2 text-sm">
            <span class="font-semibold">{q.agent}</span>
            <span class="d-badge d-badge-sm">{q.tool}</span>
            <span class="opacity-60">{when(q.asked)}</span>
          </div>
          <pre class="wrap-any max-h-60 overflow-y-auto whitespace-pre-wrap rounded-box bg-base-200 p-2 text-xs">{q.text}</pre>
          <div class="flex flex-wrap items-center gap-2">
            <button class="d-btn d-btn-sm d-btn-success" disabled={board.busy(q.id)} onclick={() => decide(q, "allow")}>Allow once</button>
            <button class="d-btn d-btn-sm" disabled={board.busy(q.id)} onclick={() => decide(q, "always")}>Always allow</button>
            {#if q.binaries?.length}
              <button class="d-btn d-btn-sm" disabled={board.busy(q.id)} onclick={() => decide(q, "always", "any")}>Always allow {q.binaries.join(", ")}, any arguments</button>
            {/if}
            <input class="d-input d-input-sm w-48" type="text" placeholder="reason (optional)" bind:value={reasons[q.id]} aria-label="Reason for denying" />
            <button class="d-btn d-btn-sm d-btn-error" disabled={board.busy(q.id)} onclick={() => decide(q, "deny")}>Deny</button>
          </div>
        </div>
      </li>
    {/each}
  </ul>
</section>
