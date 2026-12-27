<script lang="ts">
  let { names }: { names?: string[] } = $props();
</script>

{#if names?.length}
  <div class="my-2 flex flex-wrap items-baseline gap-2 text-sm">
    <span class="font-medium">{names.length === 1 ? "Secret" : "Secrets"}</span>
    {#each names as name (name)}
      <code class="wrap-any rounded-field bg-base-200 px-1.5">{name}</code>
    {/each}
  </div>
{/if}
