# ADR 0123: One owner authorizes subscription use by temporary agents

**Status:** Proposed

**Builds on:** 0004, 0033, 0077, 0111, 0122. **Relates to:** 0121 (Proposed), #596, #597, #598.

## Context

An owner wants to sign in once, run concurrent Codex agents, and destroy
or restart them without another login. The target is at most one interactive
sign-in per rolling 30 days of normal operation. Separately billed API
access cannot satisfy this requirement.

The [experiments](../docs/design/runtime-tests.md#native-refresh-inspection-596)
showed two different things. Real Codex sessions reused one native login.
A file mounted into a running session kept pointing to the old credential
after renewal. Two processes using one synthetic login could race to renew
it. Separately, pao's proxy changed a synthetic bearer during two active
tmux conversations without exposing either value to the workers. No live
test established that the provider supports that combination.

## Decision

**Hold production implementation.** Propose a local, single-owner integration
using pao's own Sign in with ChatGPT registration. Proceed only after the
provider support question below is resolved and the operator accepts this
ADR. Keep the existing configured-agent login and explicit API modes
unchanged. Never substitute one for the other.

1. **Authorize pao and its owner.** Use the [open-source registration
   flow](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)
   with pao's own identity, a stable installation ID, browser consent,
   state and PKCE. Validate the returned identity, issued client ID,
   selected workspace and granted plan and offline permissions before
   activating the binding. Keep a pending sign-in separate. The owner
   must see the privacy notice, intended usage and controls before consent.
   Require separate, revocable opt-in for each scope of background work.
   Make plan use available without a fee from pao.

2. **Check who caused the work.** Bind the grant to the authenticated
   pao user, provider subject, workspace, registration and local host.
   Preserve the initiating identity across delivery, scheduling, delegation,
   retries and adoption. Check that binding at dispatch and on each provider
   request. A tag, operator privilege or access to a shared channel cannot
   authorize another person's work. Refuse ambiguous triggers, shared
   service accounts and mesh forwarding. An owner's authorized schedule
   can continue while the owner is away. Disabling consent stops new work
   and invalidates outstanding worker access.

3. **One writer owns renewal.** Keep the grant in protected, owner-controlled
   local storage outside agent homes, mounts, logs and harvests. Only the
   node's account manager may exchange or revoke it. Serialize renewal
   across processes per grant, recheck the generation under the lock,
   respect the earliest refresh time and atomically persist the replacement
   before publishing it. Recheck ownership after waiting. A crash before
   publication reloads the durable state. If the exchange may have succeeded
   but the replacement was lost, suspend the grant and require recovery.
   Never replay a possibly consumed refresh token. Bound retries on
   unambiguous transient failures. On revocation, expired grants or
   identity mismatch, stop delivery and show the owner how to reconnect.
   On disconnect, block locally first, follow the [revocation procedure](https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions)
   and report any unconfirmed remote revocation.

4. **Limit each request.** If the provider confirms this delivery model,
   give each confined worker a distinct short-lived proxy placeholder.
   Bind it to one launch and invalidate it on teardown. Only the trusted
   runtime may submit model traffic. A tool with arbitrary access to the
   same endpoint and placeholder could turn this into a general API.
   Demonstrate that separation before enabling a recipe. Reuse the egress
   proxy with a dedicated rule for authenticated, eligible
   [Responses requests](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference)
   to `POST https://api.openai.com/v1/responses`. Validate method, authority,
   exact path, request shape and attribution. Deny redirects, alternate
   routes, raw tunnels, extra authorization headers and fallback credentials.
   Keep registration, discovery, token exchange and revocation on the
   manager side. Resolve the current bearer on each request. Preserve
   active streams, never blindly replay work after a partial response,
   and pause on unresolved authentication failures. Honor provider limits
   and credit controls. Never pool accounts, switch on exhaustion or buy
   credits automatically.

5. **Preserve the runtime contract.** The adapter owns provider details,
   startup checks, managed hooks and transcript selection. The node owns
   credentials, access, budgets and the gate. Keep tmux input and an
   independently bound rollout per agent. Enforce 0033 isolation and
   verify the managed gate before first delivery and reattachment. A
   prompt, an untrusted marker or the absence of a hook question proves
   too little. Refuse unsupported tool restrictions or missing confinement.
   Recheck the durable binding on adoption and leave unverified sessions
   alone. Collect only the agent's owned files. Ending a worker cannot
   sign the owner out.

## Provider support and release gates

The [plan overview](https://developers.openai.com/siwc/token-sharing-open-source/)
and [eligibility guidance](https://help.openai.com/en/articles/20001542-using-your-chatgpt-plan-in-other-apps-and-sites)
cover participating open-source apps. Include personal Plus and Pro in
the acceptance matrix. Check actual consent, workspace policy, model
entitlement and a completed plan-backed request for each supported
configuration. A plan name, successful login or listed model is insufficient.
The [terms](https://openai.com/policies/sign-in-with-chatgpt-terms/) require
user control and restrict storage, sharing and background activity. Limit
this proposal to a local installation. Remote custody requires a separate
decision.

OpenAI documents [app-server attribution and renewal](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server)
through client initialization, a new process and thread resume. Its
[preview limitations](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations)
also constrain tools and transport. The local CLI experiment establishes
no equivalent provider commitment. Before #599–#603, record authoritative
documentation or written provider confirmation answering this question.

> May an open-source local app registered under its own name use one
> consenting owner's plan for concurrent, expressly authorized background
> tasks through interactive Codex CLI processes in tmux, with its local
> proxy inserting and renewing the bearer for Responses requests? How must
> the app identify itself, and is replacing the bearer between requests
> supported without restarting the CLI?

If the answer is negative or unresolved, keep this route disabled. A
different mediator or access boundary needs a separate operator decision.
Operator approval alone cannot establish provider permission.

The [registered client's token reference](https://developers.openai.com/siwc/token-sharing-open-source/token-reference)
specifies one-hour access tokens and a fresh 30-day refresh lifetime on
each successful renewal. This is neither a native CLI session guarantee
nor proof of the sign-in target. For #604, simulate clock boundaries first,
then observe at least 31 days of authorized normal use. Count every
required interactive sign-in, including initial authorization, per owner
and subscription in each rolling 30-day window. Record only redacted
timestamps, causes and outcomes. Include concurrent work, idle periods,
real expiry, restart, adoption and respawn. Report explicit revocation
and operator-initiated logout separately. A second required sign-in
within a window fails acceptance. Missing evidence blocks release.
Keep the feature disabled until ownership, costs, containment, continuity
and the sign-in target are verified.

## Alternatives and consequences

- Native per-agent login remains useful for configured agents. Copying
  tokens, sharing writable homes and pinning a login file cannot provide
  safe coordinated rotation for temporary agents.
- Reuse the proxy pattern from 0111. Its direct delivery option and
  externally renewed long-lived token do not meet this grant's custody
  requirements.
- The documented app-server flow remains a candidate if CLI support cannot
  be established. It requires a separate evaluation of restart, thread
  continuity and the terminal contract. It is not an implicit fallback.

This decision leaves temporary subscription profiles unavailable pending
evidence. If no supported route satisfies the baseline, report a no-go
and return the future of Codex support to the operator.
