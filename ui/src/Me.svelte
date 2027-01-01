<script lang="ts">
  import { onMount } from "svelte";
  import SignIn from "./me/SignIn.svelte";
  import Agents from "./me/Agents.svelte";
  import Approvals from "./me/Approvals.svelte";
  import Tasks from "./me/Tasks.svelte";
  import Conversations from "./me/Conversations.svelte";
  import { MeSession } from "./lib/me.svelte";
  import { current, toggle, type Theme } from "./lib/theme";

  // The user UI (ADR-0162): a person's own agents, approvals, tasks and
  // conversations, after signing in with a code from their chat.
  const pages = [
    { id: "agents", label: "Agents" },
    { id: "approvals", label: "Approvals" },
    { id: "tasks", label: "Tasks" },
    { id: "conversations", label: "Conversations" },
  ] as const;
  type Page = (typeof pages)[number]["id"];
  const pageOf = (hash: string): Page => {
    const id = hash.replace(/^#\//, "");
    return pages.find((p) => p.id === id)?.id ?? "agents";
  };

  const s = new MeSession();
  let page: Page = $state("agents");
  let theme: Theme = $state("pao-light");

  onMount(() => {
    theme = current();
    page = pageOf(location.hash);
    const onHash = () => (page = pageOf(location.hash));
    window.addEventListener("hashchange", onHash);
    s.check();
    // the badge; the Approvals page keeps it current while it is open
    const every = setInterval(() => s.phase === "in" && page !== "approvals" && !document.hidden && s.poll(), 15_000);
    return () => {
      window.removeEventListener("hashchange", onHash);
      clearInterval(every);
      s.dispose();
    };
  });
</script>

{#if s.phase === "out"}
  <SignIn onSignedIn={(me) => s.enter(me)} />
{:else if s.phase === "unavailable"}
  <main class="grid min-h-screen place-items-center bg-base-200 px-4">
    <div class="d-card d-card-border w-full max-w-sm bg-base-100 shadow-sm">
      <div class="d-card-body gap-3">
        <div class="d-alert d-alert-error d-alert-soft text-sm" role="alert">Could not tell whether you are signed in: {s.error}</div>
        <button class="d-btn d-btn-primary" onclick={() => s.check()}>Try again</button>
      </div>
    </div>
  </main>
{:else if s.phase === "in" && s.me}
  <div class="min-h-screen bg-base-200">
    <header class="border-b border-base-300 bg-base-100">
      <nav class="mx-auto flex max-w-5xl flex-wrap items-center gap-2 px-4 py-2" aria-label="Pages">
        <span class="mr-2 text-lg font-bold tracking-tight">pao</span>
        {#each pages as p (p.id)}
          <a class={["d-btn d-btn-ghost d-btn-sm", page === p.id && "d-btn-active"]} href={"#/" + p.id} aria-current={page === p.id ? "page" : undefined}>
            {p.label}{#if p.id === "approvals" && s.waiting}<span class="d-badge d-badge-sm d-badge-warning">{s.waiting}</span>{/if}{#if p.id === "approvals" && s.countError}<span class="d-badge d-badge-sm d-badge-ghost" title={`The count may be out of date: ${s.countError}`} aria-label={`The count may be out of date: ${s.countError}`}>?</span>{/if}
          </a>
        {/each}
        <span class="ml-auto text-sm opacity-70">{s.me.person}</span>
        <button class="d-btn d-btn-ghost d-btn-sm d-btn-square" aria-label={theme === "pao-dark" ? "Use the light theme" : "Use the dark theme"} onclick={() => (theme = toggle())}>
          {#if theme === "pao-dark"}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="4" /><path stroke-linecap="round" d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></svg>
          {:else}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linejoin="round" d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z" /></svg>
          {/if}
        </button>
        <button class="d-btn d-btn-ghost d-btn-sm" disabled={s.leaving} onclick={() => s.leave()}>{s.leaving ? "Signing out…" : "Sign out"}</button>
      </nav>
    </header>
    <main class="mx-auto max-w-5xl px-4 py-6">
      {#if s.error}
        <div class="d-alert d-alert-error d-alert-soft mb-4" role="alert">
          <span>{s.error} You are still signed in.</span>
          <button class="d-btn d-btn-sm" disabled={s.leaving} onclick={() => s.leave()}>Try again</button>
        </div>
      {/if}
      {#if page === "agents"}
        <Agents onLost={s.lost} />
      {:else if page === "approvals"}
        <Approvals onLost={s.lost} onCount={s.onCount} />
      {:else if page === "tasks"}
        <Tasks onLost={s.lost} />
      {:else}
        <Conversations onLost={s.lost} />
      {/if}
    </main>
  </div>
{/if}
