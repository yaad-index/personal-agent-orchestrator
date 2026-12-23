# ADR 0127: A trusted operator's agents may reuse one native login

**Status:** Proposed

**Supersedes:** [0123](0123-subscription-authorization-for-temporary-agents.md) (its no-go for a shared native login and its release gates are lifted; see below). **Builds on:** 0122, 0033, 0004, 0040, 0041. **Relates to:** 0124 (Proposed), #773, #599, #637, #701, #596, #604.

## Context

The goal is full operational functionality: Codex usable everywhere pao supports Claude Code, across the operator's configured, scheduled, temporary and unattended agents, for one local operator on their own subscription. ADR-0123 blocked this, holding a shared native login off-limits and gating the mode behind a 31-day live trial, on the grounds that perfect per-agent isolation could not be shown.

Perfect isolation remains the ideal and is not reachable for a native login on one subscription (0123's evidence: a shell or socket client can read the login file; shared-server isolation failed for files and conversations; no documented support for several local app-servers on one login). The operator's decision is that this is acceptable: the functionality is the goal, and weaker-than-ideal isolation between their own trusted agents is a price they accept rather than a reason to block delivery.

Temporary agents and tags are backbone and must work. Isolation is very important and stays a first-class concern pao keeps strengthening, but it is not backbone: it never gates the backbone functionality.

## Decision

Supersede ADR-0123. A single local operator's own trusted agents, of any kind (configured, scheduled, temporary and unattended), may reuse one file-backed native login on their subscription, selected by `login_owner` on a named account.

**Lifted from 0123:**

- The no-go for sharing a native login is removed. The operator accepts the reduced isolation this brings.
- The release-acceptance gates (the 31-day live trial and the one-sign-in-per-30-days proof as a precondition to ship) are no longer blockers. They stay as documented expectations and targets (#596, #604), not prerequisites: the functionality ships incrementally and is verified through actual use.

**Kept, because these are not isolation trade-offs but hard rules the operator set:**

- **Never switch billing on a subscription failure, and never fall back to paid API usage.**
- pao copies or parses no credentials and keeps them out of its logs, status, launch records and harvested output; Codex owns sign-in, refresh and logout.
- Only the named pao user may select the shared login; the adapter refuses to replace an existing private login; private logins remain the default.
- The credential-visibility warning and revocable per-owner consent before opt-in.
- Each agent still gets its own home, history, private socket, writable workspace and managed hooks (ADR-0033, ADR-0122); teardown preserves the operator's login state. Reduced isolation is accepted on the shared login, not on everything.

## Residual risks and limits (accepted, documented, not blocking)

- The exposure is the owner's **whole** native login directory, not only the credential: `auth.json`, the owner's other sessions and history, and `config.toml` are readable and writable by each agent's process. A compromised or misbehaving agent can use the owner's account. Narrowing the bind to the credential is worthwhile hardening, tracked separately, not a prerequisite.
- On a native refresh the agent's view stays the one shared login, renewed in place, never silently forked to a private per-agent copy; the implementation states and tests which happens.
- Concurrent agents can race a native renewal and interrupt a turn; the interrupted turn is not blindly replayed. Serializing workers (ADR-0124, Proposed) is an available mitigation, not a requirement under this ADR.
- Per-agent hook review remains required before delivery and adoption.

## Consequences

- #773 (reuse one native login across agents) may land once this ADR is Accepted; its block is the no-go this ADR lifts.
- ADR-0124 (Proposed) becomes an optional mitigation for the renewal race, no longer a gating path.
- The operator docs state the residual risks above at opt-in, in the operator's own words, as an accepted trade-off rather than a provider guarantee.
