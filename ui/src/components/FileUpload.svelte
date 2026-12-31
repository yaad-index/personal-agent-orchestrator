<script lang="ts">
  import { onMount } from "svelte";
  import { Upload } from "tus-js-client";
  import { sha256 } from "@noble/hashes/sha256";
  import { bytesToHex } from "@noble/hashes/utils";

  let { file, agent, caption }: { file: File; agent: string; caption: string } = $props();
  const chunkSize = 4 * 1024 * 1024;
  let upload: Upload | undefined;
  let status = $state("Checking file");
  let progress = $state(0);
  let stopped = $state(false);
  let finished = $state(false);
  let busy = $state(false);
  let generation = 0;

  async function start() {
    const run = ++generation;
    stopped = false;
    try {
      if (!upload) {
        status = "Checking file";
        const hash = sha256.create();
        const checksums = new Map<number, string>();
        for (let offset = 0; offset < file.size; offset += chunkSize) {
          const bytes = new Uint8Array(await file.slice(offset, offset + chunkSize).arrayBuffer());
          if (run !== generation) return;
          hash.update(bytes);
          checksums.set(offset, btoa(String.fromCharCode(...sha256(bytes))));
          progress = (offset + bytes.length) / (2 * file.size);
        }
        const digest = bytesToHex(hash.digest());
        const metadata = { agent, filename: file.name, filetype: file.type || "application/octet-stream", caption, sha256: digest };
        const client = new Upload(file, {
          endpoint: new URL("/v1/uploads/", location.origin).href,
          chunkSize, metadata,
          headers: { "X-Pao-UI": "1" },
          fingerprint: async () => bytesToHex(sha256(JSON.stringify(metadata))),
          removeFingerprintOnSuccess: true,
          onBeforeRequest(req) {
            if (req.getMethod() === "PATCH") {
              const sum = checksums.get(Number(req.getHeader("Upload-Offset")));
              if (!sum) throw new Error("Unexpected upload offset");
              req.setHeader("Upload-Checksum", "sha256 " + sum);
            }
          },
          // A failed HEAD normally makes tus discard the saved URL. Keep it
          // when pao restarts and the operator needs to sign in again.
          onAfterResponse(req, res) {
            if (req.getMethod() === "HEAD" && res.getStatus() === 401) {
              throw new Error("Sign in again to resume");
            }
          },
          onShouldRetry(error) {
            const code = error.originalResponse?.getStatus() ?? 0;
            return !code || code === 460 || (code === 409 && error.originalRequest?.getMethod() === "PATCH") || (code >= 500 && code !== 507);
          },
          onProgress(sent, total) {
            progress = 0.5 + sent / (2 * (total || 1));
            status = sent === total ? "Verifying" : "Uploading";
          },
          onError(error) {
            status = "causingError" in error && error.causingError?.message === "Sign in again to resume"
              ? error.causingError.message
              : ("originalResponse" in error && error.originalResponse?.getBody()) || error.message;
            if ("originalResponse" in error && error.originalResponse?.getStatus() === 424) finished = true;
            stopped = true;
          },
          onSuccess({ lastResponse }) {
            status = lastResponse.getHeader("Upload-Delivery") === "failed" ? "Saved, delivery failed" : "Sent";
            progress = 1;
            finished = true;
          },
        });
        const [previous] = await client.findPreviousUploads();
        if (run !== generation) return;
        if (previous) client.resumeFromPreviousUpload(previous);
        upload = client;
      }
      status = "Uploading";
      upload.start();
    } catch (error) {
      status = String(error);
      stopped = true;
    }
  }

  async function stop(cancel: boolean) {
    generation++;
    busy = true;
    try {
      await upload?.abort(cancel);
      if (!finished) {
        status = cancel ? "Cancelled" : "Paused";
        stopped = true;
        finished = cancel;
      }
    } catch (error) {
      stopped = true;
      status = String(error);
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void start();
    return () => { void stop(false); };
  });
</script>

<div class="grid gap-1 text-sm">
  <span class="break-all">{file.name}</span>
  <progress class="d-progress w-full" value={progress} max="1" aria-label={file.name}></progress>
  <span role="status">{status} · {Math.round(progress * 100)}%</span>
  {#if !finished}
    <div class="flex gap-2">
      <button class="d-btn d-btn-xs" disabled={busy || status === "Verifying"} onclick={() => stopped ? start() : stop(false)}>{stopped ? "Resume" : "Pause"}</button>
      <button class="d-btn d-btn-xs" disabled={busy || status === "Verifying"} onclick={() => stop(true)}>Cancel</button>
    </div>
  {/if}
</div>
