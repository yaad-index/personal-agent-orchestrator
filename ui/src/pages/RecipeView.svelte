<script lang="ts">
  import { onMount } from "svelte";
  import { recipe, type RecipeDetail } from "../lib/api";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let r: RecipeDetail | null = $state(null);
  let error = $state("");

  onMount(async () => {
    try {
      r = await recipe(name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the recipe.";
    }
  });
</script>

<section>
  <p><a href="#/recipes">← Recipes</a></p>
  <div class="heading">
    <h1>{name}</h1>
    {#if r}<span class="badge">{r.backend}</span>{/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if r}
    {#if r.description}<p>{r.description}</p>{/if}
    <p class="muted small">Read-only here: change it as <code>{r.file}</code> in the recipes directory. A change applies to the next spawn.</p>

    <h2>Runs on</h2>
    <p>
      <span class="muted">Backend:</span> {r.backend}
      <br /><span class="muted">Account:</span> {#if r.account}{r.account}{:else}<span class="muted">none named</span>{/if}
      <br /><span class="muted">Transcript:</span> {r.format}, {#if r.transcript}<code>{r.transcript}</code>{:else}<span class="muted">located by the backend from the working directory</span>{/if}
    </p>
    <label for="recipe-command">Startup command</label>
    <textarea id="recipe-command" class="code" spellcheck="false" rows="3" readonly value={r.command}></textarea>
    <p class="muted small">At spawn <code>{"{name}"}</code>, <code>{"{workdir}"}</code> and <code>{"{tools}"}</code> become the agent's name, its working directory and its tool set.</p>

    <h2>What a spawn carries</h2>
    <p>
      <span class="muted">Tool set:</span>
      {#if r.tools.length}{#each r.tools as t, i (t)}{#if i > 0}{", "}{/if}<code>{t}</code>{/each}{:else}<span class="muted">none</span>{/if}
    </p>
    {#if r.tags.length === 0}
      <p class="muted">Its agents carry no tags of the recipe's.</p>
    {:else}
      <table class="trim">
        <thead>
          <tr><th>Tag</th><th>Tools</th><th>Skills</th></tr>
        </thead>
        <tbody>
          {#each r.tags as t (t.name)}
            <tr>
              <td><a href="#/tags">{t.name}</a></td>
              {#if !t.bundle}
                <td colspan="2" class="muted">no bundle configured: no tools or skills</td>
              {:else}
                <td>{#if t.tools.length}{#each t.tools as x, i (x)}{#if i > 0}{", "}{/if}<code>{x}</code>{/each}{:else}<span class="muted">none</span>{/if}</td>
                <td>{#if t.skills.length}{t.skills.join(", ")}{:else}<span class="muted">none</span>{/if}</td>
              {/if}
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
    <p class="muted small">A spawn may add tags its requester holds. Whatever it carries, the gate decides each action.</p>

    <h2>Working directory</h2>
    {#if r.workdir.git}
      <p>A clone of <code>{r.workdir.git.url}</code>{#if r.workdir.git.ref}{" "}at <code>{r.workdir.git.ref}</code>{/if}.</p>
    {:else}
      <p>
        Files pushed into a fresh directory:
        {#each r.workdir.files as f, i (f)}{#if i > 0}{", "}{/if}<code>{f}</code>{/each}
      </p>
    {/if}

    <h2>Agents spawned from it</h2>
    {#if r.agents.length}
      <p>{#each r.agents as a, i (a)}{#if i > 0}{", "}{/if}<a href={"#/watch/" + encodeURIComponent(a)}>{a}</a>{/each}</p>
    {:else}
      <p class="muted">None on this node now.</p>
    {/if}
  {/if}
</section>

<style>
  section {
    overflow-wrap: break-word;
  }
  .small {
    font-size: 0.9rem;
  }
</style>
