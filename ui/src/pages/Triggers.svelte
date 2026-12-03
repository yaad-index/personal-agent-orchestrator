<script lang="ts">
  import { onMount } from "svelte";
  import { triggers, fireTrigger, type Trigger } from "../lib/api";
  import { signalText, isTemplate } from "../lib/triggers";

  // view is "templates" for the triggers fired by hand that make a task;
  // anything else lists every trigger.
  let { view = "", onLost }: { view?: string; onLost: (err: unknown) => void } = $props();
  let all = $state<Trigger[] | null>(null);
  let error = $state("");
  // a payload, a notice and whether it is firing, for each template by name
  let payloads = $state<Record<string, string>>({});
  let notices = $state<Record<string, string>>({});
  let firing = $state("");
  const templates = $derived(view === "templates");
  const shown = $derived(all ? (templates ? all.filter(isTemplate) : all) : null);

  async function load() {
    try {
      all = await triggers();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the triggers.";
    }
  }

  onMount(load);

  async function fire(name: string) {
    firing = name;
    error = "";
    notices[name] = "";
    try {
      const made = await fireTrigger(name, payloads[name] ?? "");
      payloads[name] = "";
      notices[name] = made.id ? made.id : "";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? `${name}: ${err.message}` : `Could not fire ${name}.`;
    } finally {
      firing = "";
      await load();
    }
  }
</script>

<section>
  <div class="heading">
    <h1>Triggers</h1>
    <a class="button" href="#/triggers/new">New trigger</a>
  </div>
  <nav class="tabs" aria-label="Triggers">
    <a href="#/triggers" class:active={!templates} aria-current={!templates ? "page" : undefined}>All</a>
    <a href="#/triggers?view=templates" class:active={templates} aria-current={templates ? "page" : undefined}>Templates</a>
  </nav>
  {#if templates}
    <p class="muted">A template is a trigger fired by hand that makes a task: fire it to make the task again. Save one from any task's page with "Save as template".</p>
  {:else}
    <p class="muted">A trigger fires a task, or sends its owner a reminder, on a schedule, by hand, or when another system calls pao with its key.</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if shown}
    {#if shown.length === 0}
      <p class="muted">{templates ? "No templates yet." : "No triggers yet."}</p>
    {:else if templates}
      <ul class="templates">
        {#each shown as t (t.name)}
          <li class="card">
            <div class="heading">
              <h2><a href={"#/triggers/" + encodeURIComponent(t.name)}>{t.task?.title ?? t.name}</a></h2>
              <span class="muted small">{t.name}</span>
            </div>
            <p class="muted small">
              Tags: {t.task?.tags.join(", ")}{#if t.state === "paused"}{" · "}<span class="badge warn">paused</span>{/if}{#if t.unaccepted}{" · "}<span
                  class="badge warn">not accepted</span
                >{/if}
            </p>
            {#if notices[t.name]}
              <p class="ok" role="status">It made task <a href={"#/tasks/" + encodeURIComponent(notices[t.name])}>{notices[t.name]}</a>.</p>
            {/if}
            <div class="actions">
              <input aria-label={"Payload for " + t.name} placeholder="payload, for the task to read (optional)" bind:value={payloads[t.name]} />
              <button disabled={firing !== "" || t.state === "paused"} onclick={() => fire(t.name)}>{firing === t.name ? "Firing…" : "Fire"}</button>
              <a class="button secondary" href={"#/triggers/" + encodeURIComponent(t.name) + "/edit"}>Edit</a>
              <a class="button secondary" href={"#/triggers/new?copy=" + encodeURIComponent(t.name)}>Duplicate</a>
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <table class="trim">
        <thead><tr><th>Trigger</th><th>State</th><th>Signal</th><th class="wide-only">Fires</th><th class="wide-only">Last</th></tr></thead>
        <tbody>
          {#each shown as t (t.name)}
            <tr>
              <td><a href={"#/triggers/" + encodeURIComponent(t.name)}>{t.name}</a></td>
              <td><span class="badge" class:warn={t.state === "paused"}>{t.state}</span></td>
              <td>{signalText(t.signal)}</td>
              <td class="wide-only">{t.notify ? "a reminder" : (t.task?.title ?? "—")}</td>
              <td class="wide-only muted">{t.fired ? new Date(t.fired).toLocaleString() : "never"}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  {/if}
</section>
