<script lang="ts">
  import type { Fence } from "../lib/api";
  import { fenceText, fenceSource } from "../lib/capabilities";

  let { fence }: { fence: Fence } = $props();
  const deny = $derived(fence.effect === "deny");
</script>

<div class={["mt-2 flex items-start gap-2 rounded-field border-l-4 px-2 py-1.5 text-sm", deny ? "border-error bg-error/10" : "border-warning bg-warning/15"]}>
  <span class={["font-bold", deny ? "text-error" : "text-warning"]} aria-hidden="true">{deny ? "✕" : "?"}</span>
  <div class="min-w-0">
    <span>{fenceText(fence)}</span>
    {#if fence.input}
      <code class="wrap-any block">{fence.input}</code>
    {:else if fence.match}
      <code class="wrap-any block">{fence.match}</code>
    {/if}
    <span class="text-xs opacity-80">({fenceSource(fence)})</span>
  </div>
</div>
