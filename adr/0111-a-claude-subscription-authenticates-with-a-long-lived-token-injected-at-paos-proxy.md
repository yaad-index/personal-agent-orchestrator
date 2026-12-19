# ADR 0111: A Claude subscription authenticates with a long-lived token, delivered direct or at pao's proxy, chosen explicitly

**Status:** Proposed (2026-12-19)

**Builds on:** 0037 (node secrets), 0049 (credential injection at the egress proxy and its return-leg scrub, used by proxy mode), 0109 (the egress proxy and its W3 CONNECT byte-tunnel for every agent's https), 0099 point 4 (pao may hold the backend token and inject it, the agent holding a placeholder), 0110 (the subscription budget figure, read from a pao-owned statusline). **Relates to:** #477 (per-provider auth, the Claude slice), #485 (the no-proxy delivery option, folded in here). **Amends:** 0049 (only in proxy mode, where the provider's API host becomes an inject host); 0109 W3 (in direct mode on an unconfined agent, the provider host is put in NO_PROXY and leaves the proxy entirely, where 0109 W3 routed every agent's https through it).

## Context

A Claude subscription agent today reads a shared `~/.claude/.credentials.json` directly. Its access token is short-lived and every agent's harness refreshes the same account's single-use rotating refresh token, which races and leaves the credential invalid (observed 401s). The interactive sign-in also hits a periodic human re-login wall that cannot be extended by using Claude Code, which breaks unattended operation.

`claude setup-token` issues a long-lived (about one year) OAuth token on the subscription, Anthropic's documented mechanism for unattended Claude Code. It has no refresh (no rotation race), is not subject to the re-login wall, and stays subscription usage, not pay-per-use.

The account is used through Claude Code in the sanctioned way, and the operator requires that pao's proxy not intercept the provider's API path for it: nothing should be able to look like intercepting or modifying the client, so as not to risk the subscription. So token delivery is a knob, and the subscription's mode keeps pao out of the provider connection. (A live test, Claude Code 2.1.345, confirmed a setup-token works via `CLAUDE_CODE_OAUTH_TOKEN`, is sent only to `api.anthropic.com` in the `Authorization` header, makes no refresh call, and is not written to the config dir; it also confirmed the proxy-inject placeholder path, for the optional proxy mode.)

## Decision

1. **A Claude subscription account's credential is a long-lived `setup-token`, held as a node secret (0037)**, not the short-lived interactive-login token and not a shared credentials file that agents read.

2. **Delivery is a required, explicit config knob, `accounts[].login.deliver: direct | proxy`, with no silent default**, so neither mode is ever chosen implicitly. A Claude subscription uses `direct`.

3. **direct (the Claude mode) keeps pao out of the provider connection.**
   - The real token is given to the agent: written 0600 to the agent's own run directory and read by the pane's shell into `CLAUDE_CODE_OAUTH_TOKEN` at start (the pattern the agent's MCP token already uses), never on a command line or in a visible launch environment.
   - An **unconfined** agent gets `api.anthropic.com` in its `NO_PROXY` and dials the provider itself; pao is nowhere in the connection.
   - A **confined** agent has no network but its proxy, so `api.anthropic.com` stays a plain PASS host, the 0109 W3 CONNECT byte-tunnel: pao forwards the encrypted bytes, never terminates TLS and never reads them. This is the closest to "pao nowhere" a confined agent can have, and it is not interception (that tunnel has carried every agent's https since 0109).

4. **proxy (optional, used by no account unless configured) is the injection path.** The agent holds a placeholder `CLAUDE_CODE_OAUTH_TOKEN`, and pao fills the real token into the `Authorization` header for `api.anthropic.com` at its egress proxy (0049, 0099 point 4), terminating TLS on the provider host (amends 0049's pass for the backend API). It keeps the token out of the agent entirely, at the cost of pao sitting in the provider's TLS path, so it is opt-in and never the subscription's default.

5. **No interactive-login credential is present in any agent's view, in either mode.** The shared `~/.claude/.credentials.json` (a real access token AND a rotating refresh token) is not bound into the agent (a login-free config dir, or the home login removed once the setup-token is in use); pao refuses to start an agent while a leftover credentials file, a `primaryApiKey`, or an `apiKeyHelper` is present in its view. This makes the setup-token the agent's only credential and ends the shared-refresh-token race.

6. **pao does not refresh the token** (a setup-token has none; an external refresh of a rotating refresh token would race the agents), and with no interactive login present (point 5) nothing refreshes.

7. **Each agent's environment and config are scrubbed of higher-precedence or backend-redirecting credentials and settings**: `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_VERTEX`, any `apiKeyHelper`, any saved API key, so none can silently switch the account to pay-per-use or redirect it to another backend. `--bare` is not used (it ignores `CLAUDE_CODE_OAUTH_TOKEN`).

8. **pao warns of the approaching ~1-year expiry ahead of time**, tracked from the issue date (the token carries no readable expiry). In proxy mode pao also sees a 401 on the injected path directly; in direct mode pao is not in the path, so expiry relies on the issue-date warning alone. An expired token is reported as an auth fault, not silently retried; recovery is an operator action (re-run `setup-token`, update the secret, restart).

9. **The token is generated and provisioned by the operator** (a one-time `setup-token` browser login, the value placed into the node secret by hand). It is a secret, handled only where secrets are, never through a channel. pao never performs the login.

## What this ADR deliberately does NOT decide

- Other providers' auth and delivery (added per provider when used, #477); a provider with no subscription-client sensitivity may choose its own default.
- A confined agent reaching a provider that must be NO_PROXY (a pass-through dial for a direct-only provider): deferred until needed.
- Whether pao reads the budget figure at the model boundary in proxy mode: 0110's statusline reader stands and is not reopened.

## Consequences

- A Claude subscription runs through Claude Code with pao out of the provider connection (direct mode): an unconfined agent dials Anthropic itself; a confined agent's traffic is a plain byte-tunnel pao never reads. Nothing in the path intercepts or modifies the client, the operator's requirement.
- proxy mode remains available for a case that wants the token kept out of the agent, at the cost of pao terminating TLS on the provider host; opt-in, never silent.
- direct mode's accepted residuals: the real (about one-year) token lives in the agent's environment, readable by that same-uid agent (the 0109 W2 same-uid residual, accepted over the interception concern); and pao cannot see a provider 401 (point 8), so expiry rests on the issue-date warning.
- The weekly re-login problem goes away in either mode: the long-lived setup-token is delivered, and the shared-refresh race is removed by point 5.
- Billing stays on the subscription as long as the scrub holds, since a stray API key outranks the OAuth token.
- Depends on Anthropic keeping `setup-token` and `CLAUDE_CODE_OAUTH_TOKEN` (a vendor contract, like 0110's statusline); a change there needs a revisit.
