<script lang="ts">
  import { onMount } from "svelte";
  import { questions as loadQuestions, answer, APIError, type Decision, type Question } from "../lib/userApi";

  let { onLost, onCount }: { onLost: (err: unknown) => void; onCount: (n: number) => void } = $props();

  let list: Question[] = $state([]);
  let loaded = $state(false);
  let error = $state("");
  let busy = $state("");
  // the reason typed for a denial, by question
  let reasons: Record<string, string> = $state({});

  async function refresh() {
    try {
      list = await loadQuestions();
      loaded = true;
      onCount(list.length);
    } catch (err) {
      onLost(err);
      error = err instanceof APIError ? err.message : "The node did not answer.";
    }
  }

  onMount(() => {
    refresh();
    const every = setInterval(() => {
      if (!document.hidden && !busy) refresh();
    }, 10_000);
    return () => clearInterval(every);
  });

  async function decide(q: Question, d: Decision, scope = "") {
    busy = q.id;
    error = "";
    try {
      await answer(q.id, d, d === "deny" ? (reasons[q.id] ?? "").trim() : "", scope);
    } catch (err) {
      onLost(err);
      // answered elsewhere, or no longer waiting: the list says so next
      error = err instanceof APIError ? err.message : "The node did not answer.";
    } finally {
      busy = "";
      await refresh();
    }
  }

  const when = (t: string) => new Date(t).toLocaleString();
</script>

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Approvals</h1>
    <p class="mt-1 max-w-2xl opacity-70">What your agents are waiting for you to allow, oldest first. An answer given in chat takes it off this list too.</p>
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if loaded && list.length === 0}<p class="opacity-70">Nothing is waiting for you.</p>{/if}
  <ul class="flex flex-col gap-3">
    {#each list as q (q.id)}
      <li class="d-card d-card-border bg-base-100">
        <div class="d-card-body gap-2 p-4">
          <div class="flex flex-wrap items-center gap-2 text-sm">
            <span class="font-semibold">{q.agent}</span>
            <span class="d-badge d-badge-sm">{q.tool}</span>
            <span class="opacity-60">{when(q.asked)}</span>
          </div>
          <pre class="wrap-any max-h-60 overflow-y-auto whitespace-pre-wrap rounded-box bg-base-200 p-2 text-xs">{q.text}</pre>
          <div class="flex flex-wrap items-center gap-2">
            <button class="d-btn d-btn-sm d-btn-success" disabled={busy === q.id} onclick={() => decide(q, "allow")}>Allow once</button>
            <button class="d-btn d-btn-sm" disabled={busy === q.id} onclick={() => decide(q, "always")}>Always allow</button>
            {#if q.binaries?.length}
              <button class="d-btn d-btn-sm" disabled={busy === q.id} onclick={() => decide(q, "always", "any")}>Always allow {q.binaries.join(", ")}, any arguments</button>
            {/if}
            <input class="d-input d-input-sm w-48" type="text" placeholder="reason (optional)" bind:value={reasons[q.id]} aria-label="Reason for denying" />
            <button class="d-btn d-btn-sm d-btn-error" disabled={busy === q.id} onclick={() => decide(q, "deny")}>Deny</button>
          </div>
        </div>
      </li>
    {/each}
  </ul>
</section>
