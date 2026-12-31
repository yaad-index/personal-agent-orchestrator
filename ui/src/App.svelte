<script lang="ts">
  import { onMount } from "svelte";
  import { session, logout, Unauthorized, APIError } from "./lib/api";
  import Login from "./pages/Login.svelte";
  import Node from "./pages/Node.svelte";
  import Profiles from "./pages/Profiles.svelte";
  import Tags from "./pages/Tags.svelte";
  import Skills from "./pages/Skills.svelte";
  import LaunchProfileView from "./pages/LaunchProfileView.svelte";
  import Agents from "./pages/Agents.svelte";
  import Tasks from "./pages/Tasks.svelte";
  import TagDialog from "./components/TagDialog.svelte";
  import TriggerView from "./pages/TriggerView.svelte";
  import TriggerEdit from "./pages/TriggerEdit.svelte";
  import TaskView from "./pages/TaskView.svelte";
  import NewTask from "./pages/NewTask.svelte";
  import Bindings from "./pages/Bindings.svelte";
  import Harvests from "./pages/Harvests.svelte";
  import HarvestView from "./pages/HarvestView.svelte";
  import Rejected from "./pages/Rejected.svelte";
  import Approvals from "./pages/Approvals.svelte";
  import Watch from "./pages/Watch.svelte";
  import Conversations from "./pages/Conversations.svelte";
  import Access from "./pages/Access.svelte";
  import Advanced from "./pages/Advanced.svelte";
  import Updates from "./pages/Updates.svelte";
  import Caveats from "./pages/Caveats.svelte";
  import { route } from "./lib/route";
  import { setupSteps } from "./lib/setup";
  import { channelConfig, people, senderBindings, node, questions, notices, dismissNotice, type Notice } from "./lib/api";
  import { current, toggle, type Theme } from "./lib/theme";
  import { main, advanced, section } from "./lib/nav";

  // checking: asking whether the cookie is still good; out: the login form;
  // in: the pages.
  let phase: "checking" | "out" | "in" = $state("checking");
  let page = $state(location.hash.replace(/^#\//, "") || "agents");
  // the page without its query, and the query
  let at = $derived(route(page));

  onMount(() => {
    const onHash = () => {
      page = location.hash.replace(/^#\//, "") || "agents";
      menuOpen = false;
      refreshShell();
    };
    window.addEventListener("hashchange", onHash);
    session()
      .then(() => {
        phase = "in";
        refreshShell();
      })
      .catch(() => (phase = "out"));
    // the count of waiting questions and the notices are kept fresh while the
    // page is open
    const every = setInterval(() => phase === "in" && refreshShell(), 15000);
    return () => {
      window.removeEventListener("hashchange", onHash);
      clearInterval(every);
    };
  });

  // The node's name, how many questions wait, and the notices, for the
  // header. Any may fail without the page failing: the header shows what it
  // has.
  let nodeName = $state("");
  let waiting = $state(0);
  // banners are the node's notices: each stays until dismissed here.
  let banners: Notice[] = $state([]);
  let dismissError = $state("");
  let setup = $state<string[]>([]);
  let refresh = 0;
  function refreshShell() {
    const current = ++refresh;
    Promise.all([channelConfig(), people(), senderBindings()])
      .then(([config, persons, accounts]) => {
        if (current === refresh) setup = setupSteps(config, persons, accounts);
      })
      .catch(lost);
    node()
      .then((n) => (nodeName = n.node))
      .catch(lost);
    questions()
      .then((q) => (waiting = q.length))
      .catch(lost);
    notices()
      .then((n) => (banners = n))
      .catch(lost);
  }

  async function dismiss(key: string, rev: number) {
    dismissError = "";
    try {
      await dismissNotice(key, rev);
    } catch (err) {
      // a notice that changed since it was shown stays, as it reads now
      if (err instanceof APIError && err.status === 409) {
        refreshShell();
        return;
      }
      // a notice whose condition cleared meanwhile is gone already
      if (!(err instanceof APIError && err.status === 404)) {
        lost(err);
        dismissError = err instanceof Error ? err.message : String(err);
        return;
      }
    }
    banners = banners.filter((b) => b.key !== key);
  }

  let theme: Theme = $state(current());
  let menuOpen = $state(false);
  const here = $derived(section(page));
  const legacy = $derived(!(["agents", "advanced", "updates", "conversations", "channels", "access", "tasks", "approvals", "triggers", "watch", "bindings", "harvests", "caveats"].includes(at.path) || /^(tasks|triggers|watch|harvests)\//.test(at.path)));

  async function signOut() {
    try {
      await logout();
    } finally {
      phase = "out";
    }
  }

  // A page that finds the session gone sends the user back to sign in.
  function lost(err: unknown) {
    if (err instanceof Unauthorized) phase = "out";
  }
</script>

{#if phase === "checking"}
  <div class="grid min-h-screen place-items-center"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
{:else if phase === "out"}
  <Login onSignedIn={() => (phase = "in")} />
{:else}
  <header class="sticky top-0 z-30 border-b border-base-300 bg-base-100/90 backdrop-blur">
    <div class="mx-auto flex max-w-6xl items-center gap-2 px-3 py-2 sm:px-4">
      <button
        class="d-btn d-btn-ghost d-btn-square lg:hidden"
        aria-label="Menu"
        aria-expanded={menuOpen}
        aria-controls="menu"
        onclick={() => (menuOpen = !menuOpen)}
      >
        <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" d="M4 6h16M4 12h16M4 18h16" /></svg>
      </button>
      <a href="#/agents" class="flex items-baseline gap-2 px-1">
        <span class="text-lg font-bold tracking-tight">pao</span>
        {#if nodeName}<span class="hidden text-sm opacity-60 sm:inline">{nodeName}</span>{/if}
      </a>
      <nav class="ml-4 hidden flex-1 lg:block" aria-label="Main">
        <ul class="d-menu d-menu-horizontal gap-1 p-0">
          {#each main as item (item.href)}
            <li>
              <a href={item.href} class:d-menu-active={here === item.key}>
                {item.label}
                {#if item.key === "approvals" && waiting > 0}<span class="d-badge d-badge-sm d-badge-warning">{waiting}</span>{/if}
              </a>
            </li>
          {/each}
          <li><a href="#/advanced" class:d-menu-active={here === "advanced"}>Advanced</a></li>
        </ul>
      </nav>
      <div class="ml-auto flex items-center gap-1">
        <button class="d-btn d-btn-ghost d-btn-sm d-btn-square" aria-label={theme === "pao-dark" ? "Use the light theme" : "Use the dark theme"} onclick={() => (theme = toggle())}>
          {#if theme === "pao-dark"}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="4" /><path stroke-linecap="round" d="M12 2v2m0 16v2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4M2 12h2m16 0h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></svg>
          {:else}
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linejoin="round" d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z" /></svg>
          {/if}
        </button>
        <button class="d-btn d-btn-ghost d-btn-sm" onclick={signOut}>Sign out</button>
      </div>
    </div>
    {#if menuOpen}
      <nav id="menu" class="border-t border-base-300 lg:hidden" aria-label="Main">
        <ul class="d-menu w-full">
          {#each main as item (item.href)}
            <li>
              <a href={item.href} class:d-menu-active={here === item.key}>
                {item.label}
                {#if item.key === "approvals" && waiting > 0}<span class="d-badge d-badge-sm d-badge-warning">{waiting}</span>{/if}
              </a>
            </li>
          {/each}
          <li class="d-menu-title">Advanced</li>
          {#each advanced as item (item.href)}
            <li><a href={item.href} class:d-menu-active={page === item.href.slice(2)}>{item.label}</a></li>
          {/each}
        </ul>
      </nav>
    {/if}
  </header>
  {#if setup.length || banners.length > 0 || dismissError}
    <section class="mx-auto flex max-w-6xl flex-col gap-2 px-3 pt-3 sm:px-4" aria-label="Notices">
      {#if setup.length}
        <div class="d-alert d-alert-warning d-alert-soft" role="status">
          <div class="min-w-0 wrap-any">
            <strong>Finish setting up the operator’s channel</strong>
            <ul class="list-disc pl-5">
              {#each setup as step}<li>{step}</li>{/each}
            </ul>
            <a class="d-link" href="#/access">People</a> · <a class="d-link" href="#/conversations">Conversations</a>
          </div>
        </div>
      {/if}
      {#each banners as b (b.key)}
        <div class="d-alert d-alert-warning d-alert-soft items-start" role="alert">
          <div class="min-w-0 flex-1">
            <p class="break-words whitespace-pre-wrap">{b.text}</p>
            {#if b.key === "profiles" || b.key.startsWith("profile:")}<a class="d-link" href="#/profiles">Profiles</a>{/if}
            <p class="text-xs opacity-60">since {new Date(b.since).toLocaleString()}</p>
          </div>
          <button class="d-btn d-btn-ghost d-btn-sm" aria-label="Dismiss this notice" onclick={() => dismiss(b.key, b.rev)}>Dismiss</button>
        </div>
      {/each}
      {#if dismissError}<div class="d-alert d-alert-error d-alert-soft" role="alert">{dismissError}</div>{/if}
    </section>
  {/if}
  {#if here === "advanced" && page !== "advanced"}
    <div class="mx-auto max-w-6xl px-4 pt-3 text-sm">
      <div class="d-breadcrumbs py-0">
        <ul>
          <li><a href="#/advanced">Advanced</a></li>
          <li>{advanced.find((a) => at.path === a.href.slice(2) || at.path.startsWith(a.href.slice(2) + "/"))?.label ?? at.path}</li>
        </ul>
      </div>
    </div>
  {/if}
  <main class={legacy ? "legacy" : "mx-auto max-w-6xl px-3 py-6 sm:px-4"}>
    {#if page === "advanced"}
      <Advanced />
    {:else if page === "updates"}
      <Updates onLost={lost} />
    {:else if page === "node"}
      <Node onLost={lost} />
    {:else if at.path === "agents"}
      {#key page}<Agents profile={at.params.get("profile") ?? ""} seed={at.params.get("seed") ?? ""} onLost={lost} />{/key}
    {:else if page === "approvals"}
      <Approvals onLost={lost} />
    {:else if page === "watch"}
      <Watch onLost={lost} />
    {:else if page.startsWith("watch/")}
      {#key page}<Watch agent={decodeURIComponent(page.slice("watch/".length))} onLost={lost} />{/key}
    {:else if page === "harvests"}
      <Harvests onLost={lost} />
    {:else if page.startsWith("harvests/")}
      {#key page}<HarvestView id={decodeURIComponent(page.slice("harvests/".length))} onLost={lost} />{/key}
    {:else if at.path === "caveats"}
      {#key page}<Caveats agent={at.params.get("agent") ?? ""} onLost={lost} />{/key}
    {:else if page === "rejected"}
      <Rejected onLost={lost} />
    {:else if page === "conversations" || page === "channels"}
      <Conversations onLost={lost} />
    {:else if page === "access"}
      <Access onLost={lost} />
    {:else if page === "bindings"}
      <Bindings onLost={lost} />
    {:else if at.path === "triggers/new"}
      {#key page}<TriggerEdit fromTask={at.params.get("task") ?? ""} copy={at.params.get("copy") ?? ""} onLost={lost} />{/key}
    {:else if page.startsWith("triggers/") && page.endsWith("/edit")}
      {#key page}<TriggerEdit name={decodeURIComponent(page.slice("triggers/".length, -"/edit".length))} onLost={lost} />{/key}
    {:else if page.startsWith("triggers/")}
      {#key page}<TriggerView name={decodeURIComponent(page.slice("triggers/".length))} onLost={lost} />{/key}
    {:else if page === "tasks" || at.path === "triggers"}
      <Tasks onLost={lost} />
    {:else if at.path === "tasks/new"}
      {#key page}<NewTask from={at.params.get("from") ?? ""} onLost={lost} />{/key}
    {:else if page.startsWith("tasks/")}
      {#key page}<TaskView id={decodeURIComponent(page.slice("tasks/".length))} onLost={lost} />{/key}
    {:else if page === "tags"}
      <Tags onLost={lost} />
    {:else if page === "skills"}
      <Skills onLost={lost} />
    {:else if page.startsWith("profiles/")}
      {#key page}<LaunchProfileView name={decodeURIComponent(page.slice("profiles/".length))} onLost={lost} />{/key}
    {:else if page === "profiles"}
      <Profiles onLost={lost} />
    {:else}
      <p class="muted">No such page.</p>
    {/if}
  </main>
  <TagDialog onLost={lost} />
{/if}
