<script lang="ts">
  import { onMount } from "svelte";
  import { triggers, type Trigger } from "../lib/api";
  import { signalText } from "../lib/triggers";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let all = $state<Trigger[] | null>(null);
  let error = $state("");

  async function load() {
    try {
      all = await triggers();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the triggers.";
    }
  }

  onMount(load);
</script>

<section>
  <div class="heading">
    <h1>Triggers</h1>
    <a class="button" href="#/triggers/new">New trigger</a>
  </div>
  <p class="muted">A trigger fires a task, or sends its owner a reminder, on a schedule, by hand, or when another system calls pao with its key.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if all}
    {#if all.length === 0}
      <p class="muted">No triggers yet.</p>
    {:else}
      <table class="trim">
        <thead><tr><th>Trigger</th><th>State</th><th>Signal</th><th class="wide-only">Fires</th><th class="wide-only">Last</th></tr></thead>
        <tbody>
          {#each all as t (t.name)}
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
