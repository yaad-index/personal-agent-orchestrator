<script lang="ts">
  import { onMount } from "svelte";
  import { questions, decide, remembered, forget, type Question, type Remembered } from "../lib/api";
  import { commandLine } from "../lib/policy";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let list: Question[] | null = $state(null);
  let reasons: Record<string, string> = $state({});
  let busy = $state("");
  let error = $state("");
  let rules: Remembered[] | null = $state(null);
  let notice = $state("");

  async function load() {
    try {
      list = await questions();
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the questions.";
    }
  }

  async function loadRules() {
    try {
      rules = (await remembered()).rules;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the remembered approvals.";
    }
  }

  onMount(() => {
    load();
    loadRules();
    // a question is asked while the page is open; look again every few seconds
    const timer = setInterval(load, 3000);
    return () => clearInterval(timer);
  });

  // The question's text ends with how to answer it in chat; here the buttons
  // below are the answer.
  const asked = (text: string) =>
    text
      .split("\n")
      .filter((l) => !l.startsWith("answer:"))
      .join("\n");

  async function answer(q: Question, decision: "allow" | "always" | "deny") {
    busy = q.id;
    error = "";
    try {
      await decide(q.id, decision, decision === "deny" ? (reasons[q.id] || "").trim() : "");
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not answer.";
    } finally {
      busy = "";
      await load();
      if (decision === "always") await loadRules();
    }
  }

  // what is the approval as it reads: the input it allows, the command, or
  // the pattern when it is not one input
  const what = (r: Remembered) => (r.command ? commandLine(r.command) : r.input ?? r.match ?? "");

  async function revoke(r: Remembered, i: number) {
    if (!confirm(`Take back the approval of ${r.tool}? The next such call is asked again.`)) return;
    busy = `rule${i}`;
    error = "";
    notice = "";
    try {
      const c = await forget(r);
      notice = c.changed ? `Taken back: the next such call of ${r.tool} is asked again.` : "It was already gone.";
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not take it back.";
    } finally {
      busy = "";
      await loadRules();
    }
  }
</script>

<section>
  <h1>Approvals</h1>
  <p class="muted">An agent's action the gate asks you about waits here until you answer, or until it times out.</p>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if list && list.length === 0}
    <p class="muted">Nothing is waiting.</p>
  {:else if list}
    {#each list as q (q.id)}
      <div class="card question">
        <div class="heading">
          <strong>{q.agent} · {q.tool}</strong>
          <span class="muted">{q.id} · {new Date(q.asked).toLocaleTimeString()}</span>
        </div>
        <pre>{asked(q.text)}</pre>
        <div class="actions">
          <button disabled={!!busy} onclick={() => answer(q, "allow")}>Allow</button>
          <button class="secondary" disabled={!!busy} onclick={() => answer(q, "always")}>Always</button>
          <input aria-label="Reason to deny" placeholder="reason (optional)" bind:value={reasons[q.id]} />
          <button class="secondary danger" disabled={!!busy} onclick={() => answer(q, "deny")}>Deny</button>
        </div>
      </div>
    {/each}
  {/if}

  <h2>Remembered approvals</h2>
  <p class="muted">What an "Always" answer allowed, on every agent, without asking again. Taking one back makes the next such call ask. A deny or ask rule, and a rule written in the policy file by hand, is not listed and is not changed here.</p>
  {#if notice}<p class="ok" role="status">{notice}</p>{/if}
  {#if rules && rules.length === 0}
    <p class="muted">Nothing is remembered.</p>
  {:else if rules}
    <table class="remembered">
      <thead><tr><th class="wide-only">Tool</th><th>Allows</th><th></th></tr></thead>
      <tbody>
        {#each rules as r, i (r.tool + "\u0000" + (r.match ?? "") + "\u0000" + JSON.stringify(r.command ?? null))}
          <tr>
            <td class="tool wide-only">{r.tool}</td>
            <td><div class="tool narrow-only">{r.tool}</div><code class="allows" title={r.command ? JSON.stringify(r.command) : r.match}>{what(r)}</code>{#if !r.command && !r.input}<div class="muted small">a pattern over the call's input</div>{/if}</td>
            <td class="row-actions"><button class="link danger" disabled={!!busy} onclick={() => revoke(r, i)}>{busy === `rule${i}` ? "Taking back…" : "Take back"}</button></td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  table.remembered td { vertical-align: top; }
  table.remembered .tool { overflow-wrap: anywhere; }
  table.remembered div.tool { font-weight: 600; margin-bottom: 2px; }
  .narrow-only { display: none; }
  @media (max-width: 560px) {
    .narrow-only { display: block; }
  }
  table.remembered code.allows { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
