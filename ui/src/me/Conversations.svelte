<script lang="ts">
  import { onMount } from "svelte";
  import { conversations as loadConversations, APIError, type Conversation } from "../lib/userApi";

  let { onLost }: { onLost: (err: unknown) => void } = $props();

  let list: Conversation[] = $state([]);
  let loaded = $state(false);
  let error = $state("");

  onMount(async () => {
    try {
      list = await loadConversations();
      loaded = true;
    } catch (err) {
      onLost(err);
      error = err instanceof APIError ? err.message : "The node did not answer.";
    }
  });
</script>

<section class="flex flex-col gap-4">
  <div>
    <h1 class="text-2xl font-bold tracking-tight">Your conversations</h1>
    <p class="mt-1 max-w-2xl opacity-70">The chat channels you added and still own. Add and remove them in chat with <code>/pao channels</code>.</p>
  </div>
  {#if error}<div class="d-alert d-alert-error d-alert-soft" role="alert">{error}</div>{/if}
  {#if loaded && list.length === 0}<p class="opacity-70">You have added no channels.</p>{/if}
  <ul class="flex flex-col gap-2">
    {#each list as c (c.name)}
      <li class="d-card d-card-border bg-base-100">
        <div class="d-card-body flex-row flex-wrap items-center gap-2 p-3">
          <span class="font-semibold">{c.name}</span>
          <span class="d-badge d-badge-sm">{c.provider}</span>
          {#if !c.applied}<span class="d-badge d-badge-sm d-badge-warning">applied when pao next starts</span>{/if}
        </div>
      </li>
    {/each}
  </ul>
</section>
