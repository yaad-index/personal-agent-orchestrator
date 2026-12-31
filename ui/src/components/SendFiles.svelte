<script lang="ts">
  import FileUpload from "./FileUpload.svelte";
  let { agent }: { agent: string } = $props();
  let selected = $state<FileList>();
  let caption = $state("");
  let jobs = $state<{ file: File; caption: string }[]>([]);

  function send() {
    for (const file of Array.from(selected ?? [])) jobs.push({ file, caption });
    selected = new DataTransfer().files;
    caption = "";
  }
</script>

<details class="w-full">
  <summary class="cursor-pointer text-sm">Send a file</summary>
  <div class="grid gap-2 py-2">
    <input aria-label="Files for {agent}" class="d-file-input w-full" type="file" multiple bind:files={selected} />
    <input aria-label="Caption" class="d-input w-full" placeholder="Optional caption" bind:value={caption} />
    <button class="d-btn d-btn-sm" disabled={!selected?.length} onclick={send}>Send</button>
    {#each jobs as job (job)}
      <FileUpload {agent} {...job} />
    {/each}
  </div>
</details>
