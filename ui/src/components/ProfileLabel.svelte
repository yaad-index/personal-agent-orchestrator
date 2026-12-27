<script lang="ts">
  let { profile }: { profile?: string } = $props();
</script>

{#if profile}
  <span class="wrap-any text-sm opacity-80">Profile: <strong>{profile}</strong></span>
{/if}
