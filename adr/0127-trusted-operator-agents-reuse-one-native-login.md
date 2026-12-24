# ADR 0127: A trusted operator's agents may reuse one native login

**Status:** Implemented

**Supersedes:** [0123](0123-subscription-authorization-for-temporary-agents.md) (its no-go for a shared native login and its release gates are lifted; see below). **Builds on:** 0122, 0033, 0004, 0040, 0041. **Relates to:** 0124 (Proposed), #773, #599, #637, #701, #596, #604.

## Context

The goal is full operational functionality: Codex usable everywhere pao supports Claude Code, across the operator's configured, scheduled, temporary and unattended agents, for one local operator on their own subscription. ADR-0123 blocked this, holding a shared native login off-limits and gating the mode behind a 31-day live trial, on the grounds that perfect per-agent isolation could not be shown.

Perfect isolation remains the ideal and is not reachable for a native login on one subscription (0123's evidence: a shell or socket client can read the login file; shared-server isolation failed for files and conversations; no documented support for several local app-servers on one login). The operator's decision is that this is acceptable: the functionality is the goal, and weaker-than-ideal isolation between their own trusted agents is a price they accept rather than a reason to block delivery.

Temporary agents and tags are backbone and must work. Isolation is very important and stays a first-class concern pao keeps strengthening, but it is not backbone: it never gates the backbone functionality.

## Decision

Supersede ADR-0123. A single local operator's own trusted agents, of any kind (configured, scheduled, temporary and unattended), may reuse one file-backed native login on their subscription: `login_owner` on a named account permits the sharing, and an explicit per-agent opt-in selects it. This scope covers all four agent kinds plus the shared login, with the reduced isolation accepted.

**Preferred arrangement: a per-agent login on the same account.** An agent that can complete an interactive sign-in gets its own native login to the operator's account, holding its own credential file rather than binding a shared one; this is the target for the operator's standing agents, so each holds its own credential and the reduced isolation below does not apply to it. The operator chooses a private or shared native login for each agent or recipe at setup, and private is the default. A named account with `login_owner` permits sharing only for that owner and only after an explicit per-agent opt-in, and scheduled and unattended launches reuse that choice. If the chosen login fails, pao stops the launch and privately alerts the operator, and never switches logins or billing modes on failure. The shared file-backed login is for the agents configured to share and the disposable panes that cannot sign in on each spawn, and the reduced isolation accepted here is the price for that shared login alone. Whether one account tolerates several concurrent independent native logins without a token refresh on one invalidating another is an acceptance item to verify (with #596, #604), not a gate.

**Lifted from 0123:**

- The no-go for sharing a native login is removed. The operator accepts the reduced isolation this brings.
- The release-acceptance gates are no longer blockers to shipping: the functionality is delivered incrementally and verified through actual use. The one-sign-in-per-rolling-30-days requirement is kept as an **acceptance criterion for parity** (tracked under #596, #604), a target the mode is measured against, not a precondition that holds delivery; the 31-day live trial likewise becomes a verification step, not a gate.

**Kept, because these are not isolation trade-offs but hard rules the operator set:**

- **Never switch billing on a subscription failure, and never fall back to paid API usage.**
- pao copies or parses no credentials and keeps them out of its logs, status, launch records and harvested output; Codex owns sign-in, refresh and logout.
- Only the named pao user may select the shared login; the adapter refuses to replace an existing private login; private logins remain the default.
- The credential-visibility warning and revocable per-owner consent before opt-in. Consent is revocable **in force**, not just on paper: withdrawing it stops running sessions and dequeues pending tasks for that login, because a configuration change alone cannot revoke a credential already cached by a live CLI.
- Provider-terms compliance is required in its own right, independent of the operator's local isolation choice: accepting reduced isolation locally does not waive staying within the provider's terms.
- Each agent still gets its own home, history, private socket, writable workspace and managed hooks (ADR-0033, ADR-0122); teardown preserves the operator's login state. Reduced isolation is accepted on the shared login, not on everything.

## Residual risks and limits (accepted, documented, not blocking)

- The exposure is the owner's **whole** native login directory, not only the credential: `auth.json`, the owner's other sessions and history, and `config.toml` are readable and writable by each agent's process. A compromised or misbehaving agent can use the owner's account. Narrowing the bind to the credential is worthwhile hardening, tracked separately, not a prerequisite.
- On a native refresh the agent stays on the one shared login: #773's synthetic 401 on the real launch path showed renewal replacing the target inode with the link intact, across three trials. Concurrent-refresh recovery and the monthly sign-in target remain open (#596, #604).
- Concurrent agents can race a native renewal and interrupt a turn; the interrupted turn is not blindly replayed. Serializing workers (ADR-0124, Proposed) is an available mitigation, not a requirement under this ADR.
- Hooks and task scope for an unattended agent are authorized **once** by the operator; pao then verifies the effective managed hook and the grants in force at launch, delivery and adoption, so no person is needed at each disposable pane. Tag-granted project mounts, tools and skills, and their revocation, are preserved; the shared login never grants a task authority beyond its tags.

## Consequences

- #773 (reuse one native login across agents) may land once this ADR is Accepted; its block is the no-go this ADR lifts.
- ADR-0124 (Proposed) becomes an optional mitigation for the renewal race, no longer a gating path.
- The operator docs state the residual risks above at opt-in, in the operator's own words, as an accepted trade-off rather than a provider guarantee.
