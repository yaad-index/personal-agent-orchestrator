<script lang="ts">
  // BuiltinToolsLine shows what an agent has of its backend's own built-in
  // tools, and which setting turned the rest off (ADR-0119 point 5). It is
  // read-only: the setting lives in the template, the profile, or the node's
  // profile_defaults.
  import type { BuiltinTools } from "../lib/api";

  // own names whose setting "own" is: "its template", "its profile", "the profile"
  let { tools, own }: { tools: BuiltinTools; own: string } = $props();

  const total = $derived(tools.on.length + tools.off.length);
  const summary = $derived(tools.form === "" ? `all ${total} on` : `${tools.on.length} of ${total} on`);
  const form = $derived(
    tools.form === "all" ? "disable: all" : tools.form === "keep" ? "keep: a list" : tools.form === "disable" ? "disable: a list" : "",
  );
  const who = $derived(tools.from === "default" ? "the node's default (profile_defaults)" : own);
</script>

<details class="d-collapse d-collapse-arrow bg-base-200/50 text-sm">
  <summary class="d-collapse-title min-h-0 py-2 text-sm">
    <span class="opacity-70">Built-in tools</span> {summary}{#if form}{" "}<span class="opacity-70">· {form}, from {who}</span>{/if}
  </summary>
  <div class="d-collapse-content flex flex-col gap-2">
    <div class="flex flex-wrap gap-1">
      {#each tools.on as t (t)}<span class="d-badge d-badge-sm d-badge-soft d-badge-success">{t}</span>{/each}
    </div>
    {#if tools.off.length}
      <div>
        <span class="text-xs opacity-70">Turned off</span>
        <div class="flex flex-wrap gap-1">
          {#each tools.off as t (t)}<span class="d-badge d-badge-sm d-badge-ghost line-through">{t}</span>{/each}
        </div>
      </div>
    {/if}
    {#if tools.limited.length}
      <div>
        <span class="text-xs opacity-70">Limited by a rule</span>
        <div class="flex flex-wrap gap-1">
          {#each tools.limited as t (t)}<code class="wrap-any text-xs">{t}</code>{/each}
        </div>
      </div>
    {/if}
    {#if tools.kept.length}
      <p class="text-xs text-info">{tools.kept.join(", ")} {tools.kept.length === 1 ? "stays on, though the setting would turn it off: pao's own tools are reached through it" : "stay on, though the setting would turn them off: pao's own tools are reached through them"}.</p>
    {/if}
    <p class="text-xs opacity-60">As pao lists them for {tools.version}. Set in the template, the profile, or profile_defaults; shown here only.</p>
  </div>
</details>
