<script lang="ts">
  import { bundles, fences, type Bundle, type Fence } from "../lib/api";
  import { allowText, atText, grantCounts, standaloneExec, groupMembers, injectText, levelText, memoryText, mountText, nodeText, toolOf } from "../lib/capabilities";
  import { tagRules } from "../lib/tagrules";
  import { tagColour } from "../lib/tagcolor";
  import { tagView, closeTag } from "../lib/tagview.svelte";
  import TagNames from "./TagNames.svelte";
  import FenceLine from "./FenceLine.svelte";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let dialog: HTMLDialogElement | undefined = $state();
  let b: Bundle | undefined = $state.raw();
  let all: Fence[] = $state.raw([]);
  let loading = $state(false);
  let error = $state("");

  const name = $derived(tagView.name);
  const rules = $derived(tagRules(b, all));
  // the tag's tools by the server they come from; exec is shown on its own
  const servers = $derived.by(() => {
    const by = new Map<string, { name: string; reads: boolean }[]>();
    for (const t of b?.tool_info ?? []) {
      if (t.name === "exec") continue;
      const [srv, ...rest] = t.name.split("__");
      const server = t.server ?? (rest.length ? srv : "pao");
      by.set(server, [...(by.get(server) ?? []), { name: rest.length ? rest.join("__") : t.name, reads: t.risk === "read" }]);
    }
    return [...by];
  });
  // everything the tag gives, not only its tools
  const counts = $derived(b ? grantCounts(b) : []);
  // the commands an exec block refuses are listed with its hosts, not again here
  const ruleCount = $derived(rules.fences.length);

  // seq numbers the loads: only the latest may fill the dialog or end its
  // spinner, so a slow answer for a tag no longer shown changes nothing
  let seq = 0;

  async function load(tag: string) {
    const mine = ++seq;
    loading = true;
    error = "";
    b = undefined;
    try {
      const [bs, fs] = await Promise.all([bundles(), fences()]);
      if (mine !== seq) return;
      b = bs.find((x) => x.name === tag);
      all = fs;
    } catch (err) {
      if (mine !== seq) return;
      onLost(err);
      error = err instanceof Error ? err.message : "Could not load the tag.";
    } finally {
      if (mine === seq) loading = false;
    }
  }

  $effect(() => {
    if (!dialog) return;
    if (name) {
      load(name);
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) dialog.close();
  });
</script>

<dialog class="d-modal d-modal-bottom sm:d-modal-middle" bind:this={dialog} onclose={closeTag} aria-labelledby="tag-dialog-title">
  <div class="d-modal-box flex max-h-[85vh] flex-col gap-3 p-5">
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <h2 id="tag-dialog-title" class="flex items-center gap-2 text-lg font-bold">
          <span class={["inline-block size-3 shrink-0 rounded-full", tagColour(name || "-")]} aria-hidden="true"></span>
          <span class="wrap-any">{name}</span>
        </h2>
        {#if b}
          <div class="mt-1 flex flex-wrap items-center gap-2 text-sm opacity-80">
            <span>{counts.length ? counts.join(" · ") : "gives nothing"}</span>
            {#if b.unattended}<span class="d-badge d-badge-sm d-badge-ghost">can run on its own</span>{/if}
            {#if rules.ask}<span class="d-badge d-badge-sm d-badge-warning">asks</span>{/if}
            {#if rules.deny}<span class="d-badge d-badge-sm d-badge-error">denies</span>{/if}
          </div>
        {/if}
      </div>
      <form method="dialog"><button class="d-btn d-btn-sm d-btn-circle d-btn-ghost" aria-label="Close">✕</button></form>
    </div>

    {#if error}
      <div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>
    {:else if loading}
      <div class="flex justify-center py-6"><span class="d-loading d-loading-dots d-loading-md opacity-60"></span></div>
    {:else if !b || (!b.declared && !b.secret_names?.length)}
      <p class="text-sm opacity-70">Not set up in this node's configuration, so it gives nothing.</p>
    {:else}
      <div class="flex flex-col gap-2 overflow-y-auto">
        {#each b.hooks ?? [] as hook}<span class="badge">Hook · {hook}</span>{/each}
        {#if b.admin_only}<p class="text-sm font-medium">Admin-only · Only agents owned by an admin can carry this tag.</p>{/if}
        {#if b.mode || b.sandbox || b.loopback || b.task_admin || b.node}
          <div class="flex flex-col gap-1 rounded-box border border-base-300 px-4 py-2.5 text-sm">
            {#if b.mode}<div><span class="font-medium">Permission mode</span> <code class="rounded-field bg-base-200 px-1.5">{b.mode}</code> <span class="text-xs opacity-60">at most this permissive, whatever else the agent carries</span></div>{/if}
            {#if b.sandbox}<div><span class="font-medium">Sandbox</span> <code class="rounded-field bg-base-200 px-1.5">{b.sandbox}</code></div>{/if}
            {#if b.loopback}<div><span class="font-medium">Local listeners</span> <span class="text-xs opacity-60">a confined shell may bind loopback ports, for tests</span></div>{/if}
            {#if b.task_admin}<div><span class="font-medium">Task admin</span> <span class="text-xs opacity-60">lists and reads the tasks the operator may see, and may cancel one</span></div>{/if}
            {#if b.node}<div><span class={["font-medium", b.node === "root" ? "text-error" : "text-warning"]}>Node {b.node}</span> <span class="text-xs opacity-60">{nodeText(b.node)}</span></div>{/if}
          </div>
        {/if}
        {#if b.secrets?.length}
          <div class="my-2 flex flex-col gap-1 text-sm">
            <span class="font-medium">Secrets</span>
            {#each b.secrets as s (s.name)}
              <div class="flex flex-wrap items-baseline gap-2"><code class="wrap-any rounded-field bg-base-200 px-1.5">{s.name}</code>{#if injectText(s)}<span class="wrap-any text-xs opacity-70">{injectText(s)}</span>{/if}</div>
            {/each}
          </div>
          <TagNames env={b.env_names} />
        {:else}
          <TagNames secrets={b.secret_names} env={b.env_names} />
        {/if}
        {#each servers as [server, tools] (server)}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">{server} <span class="font-normal opacity-60">· {tools.length} {tools.length === 1 ? "tool" : "tools"}</span></summary>
            <div class="d-collapse-content text-sm">
              <ul class="flex flex-col gap-1">
                {#each tools as t, i (i)}
                  <li class="flex items-baseline justify-between gap-2"><span class="wrap-any font-mono">{t.name}</span><span class="shrink-0 text-xs opacity-60">{t.reads ? "reads, no asking" : "asks first"}</span></li>
                {/each}
              </ul>
            </div>
          </details>
        {/each}

        {#if standaloneExec(b)}
          <div class="flex flex-col gap-1 rounded-box border border-base-300 px-4 py-2.5 text-sm">
            <span class="font-medium">{toolOf({ tool: "exec" })}</span>
            <span class="text-xs opacity-70">Gives the tool, but no hosts by itself: the hosts and commands come from the tags with an exec block.</span>
          </div>
        {/if}
        {#if b.exec}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Commands on hosts <span class="font-normal opacity-60">· {b.exec.hosts.length} {b.exec.hosts.length === 1 ? "host" : "hosts"}</span></summary>
            <div class="d-collapse-content flex flex-col gap-2 text-sm">
              <div class="flex flex-wrap gap-1">{#each b.exec.hosts as h, i (i)}<code class="rounded-field bg-base-200 px-1.5">{h}</code>{/each}</div>
              {#if b.exec.allow.length}
                <div>
                  <div class="text-xs font-semibold opacity-70">Allowed</div>
                  <ul class="ml-4 list-disc">{#each b.exec.allow as a, i (i)}<li class="wrap-any"><code>{allowText(a)}</code></li>{/each}</ul>
                </div>
              {:else}
                <p class="opacity-70">No command is allowed by rule; each asks first.</p>
              {/if}
              {#if rules.refused.length}
                <div>
                  <div class="text-xs font-semibold text-error">Never runs</div>
                  <ul class="ml-4 list-disc">{#each rules.refused as t, i (i)}<li class="wrap-any"><code>{t}</code></li>{/each}</ul>
                </div>
              {/if}
            </div>
          </details>
        {/if}

        {#if b.ssh?.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">SSH <span class="font-normal opacity-60">· {b.ssh.length} {b.ssh.length === 1 ? "destination" : "destinations"}</span></summary>
            <div class="d-collapse-content flex flex-col gap-2 text-sm">
              <p class="text-xs opacity-70">Each host with the node key used there.</p>
              <div class="flex flex-wrap gap-1">{#each b.ssh as d, i (i)}<code class="rounded-field bg-base-200 px-1.5">{d.host} · key {d.key}</code>{/each}</div>
            </div>
          </details>
        {/if}

        {#if b.requires?.length || b.required_by?.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Requires <span class="font-normal opacity-60">· {b.requires?.length ?? 0}</span></summary>
            <div class="d-collapse-content flex flex-col gap-2 text-sm">
              {#if b.requires?.length}
                <p class="text-xs opacity-70">An agent carrying this tag must also carry these, or it is refused at spawn.</p>
                <div class="flex flex-wrap gap-1">{#each b.requires as t, i (i)}<code class="rounded-field bg-base-200 px-1.5">{t}</code>{/each}</div>
              {/if}
              {#if b.required_by?.length}
                <p class="text-xs opacity-70">Required by:</p>
                <div class="flex flex-wrap gap-1">{#each b.required_by as t, i (i)}<code class="rounded-field bg-base-200 px-1.5">{t}</code>{/each}</div>
              {/if}
            </div>
          </details>
        {/if}

        {#if b.launch_tools?.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Launch tools <span class="font-normal opacity-60">· {b.launch_tools.length}</span></summary>
            <div class="d-collapse-content flex flex-col gap-2 text-sm">
              <p class="text-xs opacity-70">The backend's own tools, added at launch to each agent carrying this tag.</p>
              <div class="flex flex-wrap gap-1">{#each b.launch_tools as t, i (i)}<code class="rounded-field bg-base-200 px-1.5">{t}</code>{/each}</div>
            </div>
          </details>
        {/if}

        {#if b.skills.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Skills <span class="font-normal opacity-60">· {b.skills.length}</span></summary>
            <div class="d-collapse-content text-sm">
              <ul class="flex flex-col gap-1">
                {#each b.skills as s, i (i)}
                  <li><span class="font-medium">{s.name}</span>{#if s.missing}<span class="ml-1 text-xs text-warning">not found</span>{/if}{#if s.description}<div class="text-xs opacity-70">{s.description}</div>{/if}</li>
                {/each}
              </ul>
            </div>
          </details>
        {/if}

        {#if b.mounts?.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Folders <span class="font-normal opacity-60">· {b.mounts.length}</span></summary>
            <div class="d-collapse-content text-sm">
              <p class="mb-2 text-xs opacity-70">Mounted into each confined agent carrying this tag, at the same path.</p>
              <ul class="flex flex-col gap-1">
                {#each b.mounts as m, i (i)}
                  <li class="flex flex-col gap-0.5">
                    <div class="flex items-baseline justify-between gap-2"><code class="wrap-any">{m.folder}</code><span class={["shrink-0 text-xs", m.mode === "rw" ? "text-warning" : "opacity-60"]}>{mountText(m)}</span></div>
                    <span class="wrap-any text-xs opacity-70">{atText(m)}</span>
                    {#if m.memory}<span class="wrap-any text-xs opacity-70">{memoryText(m)}</span>{/if}
                  </li>
                {/each}
              </ul>
            </div>
          </details>
        {/if}

        {#if rules.groups.length}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Danger groups <span class="font-normal opacity-60">· {rules.groups.length}</span></summary>
            <div class="d-collapse-content flex flex-col gap-3 text-sm">
              <p class="text-xs opacity-70">These hold for every agent, whichever tag gave it the tool.</p>
              {#each rules.groups as g (g.name)}
                <div>
                  <div class="flex flex-wrap items-center gap-2">
                    <span class={["d-badge d-badge-sm", g.level === "red" ? "d-badge-error" : g.level === "yellow" ? "d-badge-warning" : "d-badge-ghost"]}>{g.level}</span>
                    <span class="wrap-any font-medium">{g.name}</span>
                    <span class="text-xs opacity-60">{levelText(g.level)}</span>
                  </div>
                  {#if g.description}<p class="mt-1">{g.description}</p>{/if}
                  <ul class="mt-1 ml-4 list-disc">{#each groupMembers(g) as m, i (i)}<li class="wrap-any"><code>{m}</code></li>{/each}</ul>
                </div>
              {/each}
            </div>
          </details>
        {/if}

        {#if ruleCount}
          <details class="d-collapse d-collapse-arrow border border-base-300">
            <summary class="d-collapse-title min-h-0 py-2.5 text-sm font-medium">Rules <span class="font-normal opacity-60">· {ruleCount}</span></summary>
            <div class="d-collapse-content text-sm">
              {#each rules.fences as f, i (i)}<div class="mt-2 first:mt-0"><span class="wrap-any text-xs font-medium opacity-80">{toolOf(f)}</span><FenceLine fence={f} /></div>{/each}
            </div>
          </details>
        {/if}
      </div>
    {/if}
  </div>
  <form method="dialog" class="d-modal-backdrop"><button aria-label="Close">close</button></form>
</dialog>
