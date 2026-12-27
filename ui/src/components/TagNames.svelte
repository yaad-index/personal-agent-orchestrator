<script lang="ts">
  let { secrets, env }: { secrets?: string[]; env?: string[] } = $props();
</script>

{#snippet names(label: string, items: string[])}
  <div class="my-2 flex flex-wrap items-baseline gap-2 text-sm">
    <span class="font-medium">{label}</span>
    {#each items as name (name)}
      <code class="wrap-any rounded-field bg-base-200 px-1.5">{name}</code>
    {/each}
  </div>
{/snippet}

{#if secrets?.length}
  {@render names("Secrets", secrets)}
{/if}
{#if env?.length}
  {@render names("Environment variables", env)}
{/if}
