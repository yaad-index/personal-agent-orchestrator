<script lang="ts">
  import { onMount } from "svelte";
  import { getTrigger, fireTrigger, resumeTrigger, acceptTrigger, removeTrigger, rotateTriggerKey, type Trigger } from "../lib/api";
  import { signalText } from "../lib/triggers";

  let { name, onLost }: { name: string; onLost: (err: unknown) => void } = $props();
  let t = $state<Trigger | null>(null);
  let payload = $state("");
  let busy = $state(false);
  let error = $state("");
  let notice = $state("");
  // a call trigger's new key, shown this once
  let key = $state("");

  async function load() {
    try {
      t = await getTrigger(name);
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the trigger.";
    }
  }

  onMount(load);

  async function act(what: string, f: () => Promise<void>) {
    busy = true;
    error = "";
    notice = "";
    try {
      await f();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : `Could not ${what}.`;
    } finally {
      busy = false;
      await load();
    }
  }

  const fire = () =>
    act("fire it", async () => {
      const made = await fireTrigger(name, payload);
      payload = "";
      notice = made.id ? `It made task ${made.id}.` : "The reminder was sent.";
    });
  const resume = () => act("resume it", async () => void (await resumeTrigger(name)));
  const accept = () => act("accept it", async () => void (await acceptTrigger(name)));
  const rotate = () => {
    if (!confirm(`Give ${name} a new key? The old key fires nothing from then on.`)) return;
    return act("make a new key", async () => {
      key = (await rotateTriggerKey(name)).key;
    });
  };
  const remove = () => {
    if (!confirm(`Remove ${name}? The tasks it made stay.`)) return;
    return act("remove it", async () => {
      await removeTrigger(name);
      location.hash = "#/triggers";
    });
  };
</script>

<section>
  <p><a href="#/triggers">← Triggers</a></p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="ok" role="status">{notice}</p>{/if}
  {#if key}
    <div class="card notice">
      <p>The new key, shown this once. pao keeps only a hash of it, so store it where the caller reads it now.</p>
      <p><code class="wrap">{key}</code></p>
      <p class="muted small">A call fires it with <code>POST /v1/signal/{name}</code> and the header <code>Authorization: Bearer &lt;key&gt;</code>; the body is the payload.</p>
    </div>
  {/if}
  {#if t}
    <div class="heading">
      <h1>{t.name}</h1>
      <div class="actions">
        <a class="button secondary" href={"#/triggers/" + encodeURIComponent(t.name) + "/edit"}>Edit</a>
        <a class="button secondary" href={"#/triggers/new?copy=" + encodeURIComponent(t.name)}>Duplicate</a>
      </div>
    </div>
    <dl class="facts">
      <dt>State</dt><dd><span class="badge" class:warn={t.state === "paused"}>{t.state}</span></dd>
      <dt>Fires</dt><dd>{signalText(t.signal)}</dd>
      <dt>Owner</dt><dd>{t.owner}</dd>
      {#if t.maker}<dt>Made by</dt><dd>{t.maker}</dd>{/if}
      {#if t.last_task}<dt>Last task</dt><dd><a href={"#/tasks/" + encodeURIComponent(t.last_task)}>{t.last_task}</a></dd>{/if}
    </dl>
    {#if t.notify}
      <h2>Reminder</h2>
      <p>{t.notify}</p>
    {:else if t.task}
      <h2>Task</h2>
      <dl class="facts">
        <dt>Title</dt><dd>{t.task.title}</dd>
        <dt>Tags</dt><dd>{t.task.tags.join(", ")}</dd>
      </dl>
      <pre class="wrap">{t.task.description}</pre>
      <p class="muted small">Done when: {t.task.done}</p>
    {/if}

    {#if t.unaccepted}
      <h2>Not accepted</h2>
      <p class="muted">{t.maker || "An agent"} set it without your answer, so no one has read it. Each task it fires goes to the gate until you accept it as it stands.</p>
      <div class="actions"><button disabled={busy} onclick={accept}>{busy ? "Accepting…" : "Accept"}</button></div>
    {/if}

    {#if t.state === "paused"}
      <h2>Paused</h2>
      <p class="muted">It fires nothing: its owner no longer holds a tag its task carries. The log says which. Grant the tag again, then resume it.</p>
      <div class="actions"><button disabled={busy} onclick={resume}>{busy ? "Resuming…" : "Resume"}</button></div>
    {:else}
      <h2>Fire now</h2>
      <div class="actions">
        <input aria-label="Payload" placeholder="payload, for the task to read (optional)" bind:value={payload} />
        <button disabled={busy} onclick={fire}>{busy ? "Firing…" : "Fire"}</button>
      </div>
    {/if}

    {#if t.signal.kind === "call"}
      <h2>Key</h2>
      <p class="muted">Its key was shown once, when it was made. A new one replaces it.</p>
      <div class="actions"><button class="secondary" disabled={busy} onclick={rotate}>New key</button></div>
    {/if}

    {#if t.log?.length}
      <h2>Log</h2>
      <ol class="log">
        {#each [...t.log].reverse() as e, i (i)}
          <li>
            <span class="muted small">{new Date(e.at).toLocaleString()}</span>
            {e.text}
            {#if e.task}<a href={"#/tasks/" + encodeURIComponent(e.task)}>{e.task}</a>{/if}
          </li>
        {/each}
      </ol>
    {/if}

    <h2>Remove</h2>
    <div class="actions"><button class="secondary danger" disabled={busy} onclick={remove}>Remove trigger</button></div>
  {/if}
</section>
