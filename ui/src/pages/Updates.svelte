<script lang="ts">
  import { onMount } from "svelte";
  import { checkUpdate, installUpdate, updateStatus, type UpdateStatus } from "../lib/api";

  let { onLost }: { onLost: (err: unknown) => void } = $props();
  let status = $state<UpdateStatus>();
  let busy = $state("");
  let error = $state("");
  let restarting = $state(false);

  async function load(check: boolean) {
    error = "";
    busy = check ? "Checking…" : "Loading…";
    try {
      status = await (check ? checkUpdate() : updateStatus());
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not read the release information.";
    } finally {
      busy = "";
    }
  }

  onMount(() => { void load(false); });

  async function install(tag: string) {
    if (!confirm(`Install ${tag} and restart this node? Agents keep running. You will need to sign in again.`)) return;
    busy = "Downloading and verifying…";
    error = "";
    try {
      await installUpdate(tag);
      restarting = true;
    } catch (err) {
      onLost(err);
      error = err instanceof Error ? err.message : "Could not install the release.";
    } finally {
      busy = "";
    }
  }
</script>

<section class="max-w-2xl">
  <h1 class="text-2xl font-bold">Node updates</h1>
  <div class="d-card d-card-border mt-5 bg-base-100">
    <div class="d-card-body gap-4">
      {#if status}
        <dl class="grid grid-cols-2 gap-3">
          <dt>Running version</dt><dd class="font-mono font-semibold">{status.version}</dd>
          <dt>Automatic updates</dt><dd>{status.auto ? "On" : "Off"}{status.pin ? ` · Pinned to ${status.pin}` : ""}</dd>
          {#if status.latest}
            <dt>Latest release</dt><dd class="font-mono">{status.latest}</dd>
          {/if}
        </dl>
      {/if}
      <div aria-live="polite">
        {#if restarting}
          <p>Update staged. The node is restarting. Reload and sign in again to check the running version.</p>
        {:else if busy}
          <p>{busy}</p>
        {:else if error}
          <p class="text-error" role="alert">{error}</p>
        {:else if status?.unavailable}
          <p>{status.unavailable}</p>
        {:else if status?.newer}
          <p>A newer release is available. Installation verifies the download and checks the configuration before restarting.</p>
          {#if status.pin && status.pin !== status.latest}
            <p class="mt-2 font-semibold">This manual install overrides the automatic pin once. The node will never downgrade to an older pin.</p>
          {/if}
        {:else if status?.latest}
          <p>No newer release is available.</p>
        {:else}
          <p>Check for a published release without changing the automatic update schedule.</p>
        {/if}
      </div>
      {#if !restarting}
        <div class="flex flex-wrap gap-2">
          <button class="d-btn" disabled={!!busy} onclick={() => load(true)}>Check for update</button>
          {#if status?.newer && status.latest && !status.unavailable && !error}
            {@const tag = status.latest}
            <button class="d-btn d-btn-primary" disabled={!!busy} onclick={() => install(tag)}>Install {tag}</button>
          {/if}
        </div>
      {/if}
    </div>
  </div>
</section>
