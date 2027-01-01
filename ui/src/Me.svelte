<script lang="ts">
  import { onMount } from "svelte";
  import SignIn from "./me/SignIn.svelte";
  import Agents from "./me/Agents.svelte";
  import Approvals from "./me/Approvals.svelte";
  import Tasks from "./me/Tasks.svelte";
  import Conversations from "./me/Conversations.svelte";
  import { session, signOut, questions, Unauthorized, type Session } from "./lib/userApi";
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

  // checking: asking whether the cookie is still good; out: the sign-in; in: the pages.
  let me: Session | null = $state(null);
  let phase: "checking" | "out" | "in" = $state("checking");
  let page: Page = $state("agents");
  let waiting = $state(0);
  let theme: Theme = $state("pao-light");

  onMount(() => {
    theme = current();
    page = pageOf(location.hash);
    const onHash = () => (page = pageOf(location.hash));
    window.addEventListener("hashchange", onHash);
    session()
      .then(enter)
      .catch(() => (phase = "out"));
    const every = setInterval(() => phase === "in" && count(), 15_000);
    return () => {
      window.removeEventListener("hashchange", onHash);
      clearInterval(every);
    };
  });

  function enter(s: Session) {
    me = s;
    phase = "in";
    count();
  }

  function count() {
    questions()
      .then((q) => (waiting = q.length))
      .catch(lost);
  }

  // lost sends a page whose session has ended back to the sign-in.
  function lost(err: unknown) {
    if (err instanceof Unauthorized) {
      me = null;
      phase = "out";
    }
  }

  async function leave() {
    try {
      await signOut();
    } finally {
      me = null;
      phase = "out";
    }
  }
</script>

{#if phase === "out"}
  <SignIn onSignedIn={enter} />
{:else if phase === "in" && me}
  <div class="min-h-screen bg-base-200">
    <header class="border-b border-base-300 bg-base-100">
      <nav class="mx-auto flex max-w-5xl flex-wrap items-center gap-2 px-4 py-2" aria-label="Pages">
        <span class="mr-2 text-lg font-bold tracking-tight">pao</span>
        {#each pages as p (p.id)}
          <a class={["d-btn d-btn-ghost d-btn-sm", page === p.id && "d-btn-active"]} href={"#/" + p.id} aria-current={page === p.id ? "page" : undefined}>
            {p.label}{#if p.id === "approvals" && waiting}<span class="d-badge d-badge-sm d-badge-warning">{waiting}</span>{/if}
          </a>
        {/each}
        <span class="ml-auto text-sm opacity-70">{me.person}</span>
        <button class="d-btn d-btn-ghost d-btn-sm d-btn-square" aria-label={theme === "pao-dark" ? "Use the light theme" : "Use the dark theme"} onclick={() => (theme = toggle())}>
          {#if theme === "pao-dark"}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="4" /><path stroke-linecap="round" d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></svg>
          {:else}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linejoin="round" d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z" /></svg>
          {/if}
        </button>
        <button class="d-btn d-btn-ghost d-btn-sm" onclick={leave}>Sign out</button>
      </nav>
    </header>
    <main class="mx-auto max-w-5xl px-4 py-6">
      {#if page === "agents"}
        <Agents onLost={lost} />
      {:else if page === "approvals"}
        <Approvals onLost={lost} onCount={(n) => (waiting = n)} />
      {:else if page === "tasks"}
        <Tasks onLost={lost} />
      {:else}
        <Conversations onLost={lost} />
      {/if}
    </main>
  </div>
{/if}
