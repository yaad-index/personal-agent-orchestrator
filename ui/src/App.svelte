<script lang="ts">
  import { onMount } from "svelte";
  import { session, logout, Unauthorized } from "./lib/api";
  import Login from "./pages/Login.svelte";
  import Node from "./pages/Node.svelte";
  import Profiles from "./pages/Profiles.svelte";
  import ProfileEdit from "./pages/ProfileEdit.svelte";
  import NewProfile from "./pages/NewProfile.svelte";
  import TemplateView from "./pages/TemplateView.svelte";
  import Tags from "./pages/Tags.svelte";
  import Skills from "./pages/Skills.svelte";
  import Recipes from "./pages/Recipes.svelte";
  import RecipeView from "./pages/RecipeView.svelte";
  import Nodes from "./pages/Nodes.svelte";
  import Agents from "./pages/Agents.svelte";
  import Tasks from "./pages/Tasks.svelte";
  import Triggers from "./pages/Triggers.svelte";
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
  import Channels from "./pages/Channels.svelte";
  import Access from "./pages/Access.svelte";
  import { route } from "./lib/route";

  // checking: asking whether the cookie is still good; out: the login form;
  // in: the pages.
  let phase: "checking" | "out" | "in" = $state("checking");
  let page = $state(location.hash.replace(/^#\//, "") || "node");
  // draft is a new profile's text, from the new-profile form to the editor.
  let draft = $state("");
  // the page without its query, and the query
  let at = $derived(route(page));

  onMount(() => {
    const onHash = () => {
      page = location.hash.replace(/^#\//, "") || "node";
      if (page !== "profiles/new") draft = "";
    };
    window.addEventListener("hashchange", onHash);
    session()
      .then(() => (phase = "in"))
      .catch(() => (phase = "out"));
    return () => window.removeEventListener("hashchange", onHash);
  });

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
  <main class="center"><p class="muted">Loading…</p></main>
{:else if phase === "out"}
  <Login onSignedIn={() => (phase = "in")} />
{:else}
  <header class="bar">
    <span class="brand">pao</span>
    <nav>
      <a href="#/node" class:active={page === "node"}>Node</a>
      <a href="#/agents" class:active={page === "agents"}>Agents</a>
      <a href="#/approvals" class:active={page === "approvals"}>Approvals</a>
      <a href="#/watch" class:active={page.startsWith("watch")}>Watch</a>
      <a href="#/tasks" class:active={page.startsWith("tasks")}>Tasks</a>
      <a href="#/triggers" class:active={page.startsWith("triggers")}>Triggers</a>
      <a href="#/bindings" class:active={page === "bindings"}>Bindings</a>
      <a href="#/channels" class:active={page === "channels"}>Channels</a>
      <a href="#/access" class:active={page === "access"}>Access</a>
      <a href="#/harvests" class:active={page.startsWith("harvests")}>Harvests</a>
      <a href="#/rejected" class:active={page === "rejected"}>Rejected</a>
      <a href="#/profiles" class:active={page.startsWith("profiles") || page.startsWith("templates")}>Profiles</a>
      <a href="#/tags" class:active={page === "tags"}>Tags</a>
      <a href="#/skills" class:active={page === "skills"}>Skills</a>
      <a href="#/recipes" class:active={page.startsWith("recipes")}>Recipes</a>
      <a href="#/nodes" class:active={page === "nodes"}>Nodes</a>
    </nav>
    <button class="link" onclick={signOut}>Sign out</button>
  </header>
  <main>
    {#if page === "node"}
      <Node onLost={lost} />
    {:else if page === "agents"}
      <Agents onLost={lost} />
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
    {:else if page === "rejected"}
      <Rejected onLost={lost} />
    {:else if page === "channels"}
      <Channels onLost={lost} />
    {:else if page === "access"}
      <Access onLost={lost} />
    {:else if page === "bindings"}
      <Bindings onLost={lost} />
    {:else if at.path === "triggers"}
      {#key page}<Triggers view={at.params.get("view") ?? ""} onLost={lost} />{/key}
    {:else if at.path === "triggers/new"}
      {#key page}<TriggerEdit fromTask={at.params.get("task") ?? ""} copy={at.params.get("copy") ?? ""} onLost={lost} />{/key}
    {:else if page.startsWith("triggers/") && page.endsWith("/edit")}
      {#key page}<TriggerEdit name={decodeURIComponent(page.slice("triggers/".length, -"/edit".length))} onLost={lost} />{/key}
    {:else if page.startsWith("triggers/")}
      {#key page}<TriggerView name={decodeURIComponent(page.slice("triggers/".length))} onLost={lost} />{/key}
    {:else if page === "tasks"}
      <Tasks onLost={lost} />
    {:else if at.path === "tasks/new"}
      {#key page}<NewTask from={at.params.get("from") ?? ""} onLost={lost} />{/key}
    {:else if page.startsWith("tasks/")}
      {#key page}<TaskView id={decodeURIComponent(page.slice("tasks/".length))} onLost={lost} />{/key}
    {:else if page === "tags"}
      <Tags onLost={lost} />
    {:else if page === "skills"}
      <Skills onLost={lost} />
    {:else if page === "recipes"}
      <Recipes onLost={lost} />
    {:else if page.startsWith("recipes/")}
      {#key page}<RecipeView name={decodeURIComponent(page.slice("recipes/".length))} onLost={lost} />{/key}
    {:else if page === "nodes"}
      <Nodes onLost={lost} />
    {:else if page === "profiles"}
      <Profiles onLost={lost} />
    {:else if page === "profiles/new"}
      {#if draft}
        {#key draft}<ProfileEdit file="" {draft} onLost={lost} />{/key}
      {:else}
        <NewProfile onDraft={(t) => (draft = t)} onLost={lost} />
      {/if}
    {:else if page.startsWith("profiles/")}
      {#key page}<ProfileEdit file={decodeURIComponent(page.slice("profiles/".length))} onLost={lost} />{/key}
    {:else if page.startsWith("templates/")}
      {#key page}<TemplateView name={decodeURIComponent(page.slice("templates/".length))} onLost={lost} />{/key}
    {:else}
      <p class="muted">No such page.</p>
    {/if}
  </main>
{/if}
