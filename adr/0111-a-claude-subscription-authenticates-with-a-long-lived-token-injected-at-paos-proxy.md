# ADR 0111: A Claude subscription authenticates with a long-lived token, injected at pao's proxy

**Status:** Proposed (2026-12-19)

**Builds on:** 0049 (credential injection at the egress proxy: an agent holds a placeholder, pao fills the real value into the request by host at the boundary, and scrubs the return leg), 0099 point 4 (pao holds the backend token and injects it at its proxy, the agent holding a placeholder, decided there, built here for the Claude backend), 0037 (node secrets), 0110 (the subscription's budget figure, read from a pao-owned statusline). **Relates to:** #477 (per-provider auth, the Claude slice). **Amends:** 0049 (the agent backend's own API host, a pass host there, becomes an inject host for a subscription account).

## Context

A Claude subscription agent today reads a shared `~/.claude/.credentials.json` directly (the adapter binds it read-write into even a confined agent). Its access token is short-lived, and every agent's harness refreshes the same account's refresh token, which rotates single-use, so concurrent agents race and leave the credential invalid, the cause of observed 401s ("OAuth access token has expired. Re-authenticate"). The interactive sign-in also has a hard periodic re-login wall that needs a human and cannot be extended by using Claude Code, which breaks unattended operation.

`claude setup-token` issues a long-lived (about one year) OAuth token on the subscription, Anthropic's documented mechanism for unattended Claude Code. It has no refresh (so no rotation race) and is not subject to the interactive login's re-login wall, and it is still subscription usage, not pay-per-use API billing.

0099 point 4 already decided pao holds the backend token and injects it at its proxy, leaving the agent only a placeholder. That was never built for the Claude backend: today `api.anthropic.com` is a pass-through host (a byte tunnel), so the token has lived in the agent instead. A live test (Claude Code 2.1.345) confirmed Claude Code accepts a pao placeholder in `CLAUDE_CODE_OAUTH_TOKEN` with no local format check, sends it only to `api.anthropic.com` and only in the `Authorization` header (never a URL or body), makes no refresh call, and does not write the placeholder to its config directory. Every other host it contacts (`platform.claude.com`, `downloads.claude.ai`, `raw.githubusercontent.com`, `api.github.com`, telemetry) is called without the token.

## Decision

1. **A Claude subscription account's credential is a long-lived `setup-token`, held as a node secret (0037)**, not the short-lived interactive-login token and not a shared credentials file that agents read.

2. **pao injects that token at its egress proxy (0049, 0099 point 4).** The agent is launched with `CLAUDE_CODE_OAUTH_TOKEN` set to a pao placeholder, and the proxy fills the real token into the `Authorization` header of requests to `api.anthropic.com` only. The agent's process, environment, config directory and transcript hold only the placeholder, so a prompt-injected agent cannot exfiltrate the real (about one-year) token.

3. **`api.anthropic.com` becomes an inject host for such an account.** Where the adapter also lists it as a pass host, the inject entry wins (or the pass entry is dropped for an injected host), resolving the "host is both pass and inject" validation. Every other host Claude Code calls stays a pass host or is refused, and none carries the token.

4. **pao does not refresh the token.** A `setup-token` has no refresh, and an external refresh of the interactive login's rotating refresh token would race the agents (the cause of today's 401s). The long-lived token removes the need for any refresh.

5. **Each agent's environment and config are scrubbed of higher-precedence credentials**, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, any `apiKeyHelper`, and any saved API key, so none can silently switch the account to pay-per-use API billing. `--bare` is not used for these agents (it ignores `CLAUDE_CODE_OAUTH_TOKEN`).

6. **pao tracks the token's issue date and surfaces its approaching expiry to the operator ahead of time** (the token carries no expiry pao can read back from it), as an operator action: re-run `setup-token`, update the secret, restart the agents. An expired token is an auth fault (distinct from a budget fault), reported, not silently retried.

7. **The token is generated and provisioned by the operator**, a one-time `setup-token` browser login, its value placed into the node secret by hand. It is a secret, handled only where secrets are (never through a channel). pao never performs the login.

## What this ADR deliberately does NOT decide

- Other providers' auth methods (a pay-per-use API key, another provider): added per provider when it is actually used (#477).
- Whether pao, now that it terminates TLS on the model host to inject, also reads the budget figure from the model responses there: 0110's statusline reader stands and is deployed, and this ADR does not reopen it.
- End-to-end verification of a real `setup-token` value: the live test used an OAuth access token through the same env var and `Authorization` path; a real `setup-token` goes out the same way but is confirmed on first deploy.

## Consequences

- Agents go about a year between re-auths instead of about a week, and the rotating-refresh-token race that caused the 401s is gone, a `setup-token` has no refresh.
- The real token never enters an agent: it lives in pao's secrets and is filled at the boundary, so the longer life does not widen exfiltration exposure (0049, 0053 and 0099 upheld; this builds 0099 point 4 for the Claude backend).
- pao's proxy now enters every subscription model call's TLS path, terminating TLS for `api.anthropic.com` where today it is a byte tunnel. Responses still stream (the return-leg scrubber streams, no SSE buffering), but pao is now in the model path for every such agent, a real architectural change and the cost of injection.
- Billing stays on the subscription as long as the env and config scrub holds, since a stray API key outranks the OAuth token.
- A one-time, roughly yearly operator action remains, surfaced early rather than failing on it.
- This depends on Anthropic keeping `setup-token`, `CLAUDE_CODE_OAUTH_TOKEN`, and the single-host token behavior the test observed (a vendor contract, like 0110's statusline); a change there needs a revisit.
