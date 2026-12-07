<script lang="ts">
  import { login, APIError, Unauthorized } from "../lib/api";

  let { onSignedIn }: { onSignedIn: () => void } = $props();
  let token = $state("");
  let error = $state("");
  let busy = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    busy = true;
    try {
      await login(token.trim());
      token = "";
      onSignedIn();
    } catch (err) {
      error = err instanceof Unauthorized ? "That token is not this node's." : err instanceof APIError ? err.message : "The node did not answer.";
    } finally {
      busy = false;
    }
  }
</script>

<main class="grid min-h-screen place-items-center bg-base-200 px-4">
  <form class="d-card d-card-border w-full max-w-sm bg-base-100 shadow-sm" onsubmit={submit}>
    <div class="d-card-body gap-3">
      <h1 class="text-2xl font-bold tracking-tight">pao</h1>
      <p class="text-sm opacity-70">Sign in with this node's operator token.</p>
      <!-- the token is the operator's own sign-in; a password manager files it under this name -->
      <input class="sr-only" type="text" name="username" autocomplete="username" value="operator" readonly tabindex="-1" aria-hidden="true" />
      <label class="d-floating-label">
        <span>Operator token</span>
        <input id="token" class="d-input w-full" type="password" placeholder="Operator token" autocomplete="current-password" bind:value={token} required />
      </label>
      {#if error}<div class="d-alert d-alert-error d-alert-soft text-sm" role="alert">{error}</div>{/if}
      <button class="d-btn d-btn-primary" type="submit" disabled={busy || !token.trim()}>{busy ? "Signing in…" : "Sign in"}</button>
    </div>
  </form>
</main>
