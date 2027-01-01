<script lang="ts">
  import SignInHeader from "../components/SignInHeader.svelte";
  import { askCode, signIn, APIError, type Session } from "../lib/userApi";

  let { onSignedIn }: { onSignedIn: (s: Session) => void } = $props();
  let name = $state("");
  let code = $state("");
  // the code was asked for: the page asks for it next
  let asked = $state(false);
  let error = $state("");
  let busy = $state(false);

  const reason = (err: unknown, fallback: string) => (err instanceof APIError ? err.message : fallback);

  async function ask(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    busy = true;
    try {
      await askCode(name.trim());
      asked = true;
      code = "";
    } catch (err) {
      error = reason(err, "The node did not answer.");
    } finally {
      busy = false;
    }
  }

  async function enter(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    busy = true;
    try {
      const s = await signIn(name.trim(), code.trim());
      code = "";
      onSignedIn(s);
    } catch (err) {
      error = reason(err, "The node did not answer.");
    } finally {
      busy = false;
    }
  }
</script>

<main class="grid min-h-screen place-items-center bg-base-200 px-4">
  {#if !asked}
    <form class="d-card d-card-border w-full max-w-sm bg-base-100 shadow-sm" onsubmit={ask}>
      <div class="d-card-body gap-3">
        <SignInHeader message="Sign in with a one-time code pao sends to your private chat." />
        <label class="d-floating-label">
          <span>Your name on this node</span>
          <input class="d-input w-full" type="text" name="username" placeholder="Your name on this node" autocomplete="username" bind:value={name} required />
        </label>
        {#if error}<div class="d-alert d-alert-error d-alert-soft text-sm" role="alert">{error}</div>{/if}
        <button class="d-btn d-btn-primary" type="submit" disabled={busy || !name.trim()}>{busy ? "Asking…" : "Send me a code"}</button>
      </div>
    </form>
  {:else}
    <form class="d-card d-card-border w-full max-w-sm bg-base-100 shadow-sm" onsubmit={enter}>
      <div class="d-card-body gap-3">
        <SignInHeader message="If {name.trim()} can sign in here, a code is on its way to their private chat. It works once, for a few minutes." />
        <label class="d-floating-label">
          <span>Code</span>
          <input class="d-input w-full font-mono tracking-widest" type="text" name="code" inputmode="numeric" placeholder="1234-5678" autocomplete="one-time-code" bind:value={code} required />
        </label>
        {#if error}<div class="d-alert d-alert-error d-alert-soft text-sm" role="alert">{error}</div>{/if}
        <button class="d-btn d-btn-primary" type="submit" disabled={busy || !code.trim()}>{busy ? "Signing in…" : "Sign in"}</button>
        <button class="d-btn d-btn-ghost d-btn-sm" type="button" onclick={() => { asked = false; error = ""; }}>Use another name, or ask for a new code</button>
      </div>
    </form>
  {/if}
</main>
