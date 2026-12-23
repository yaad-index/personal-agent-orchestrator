# ADR 0127: A trusted operator's configured agents may reuse one native login

**Status:** Proposed

**Supersedes:** [0123](0123-subscription-authorization-for-temporary-agents.md) (keeping its no-go for concurrent temporary agents and its release gates; changing only the configured-agent case). **Builds on:** 0122, 0033, 0004, 0040. **Relates to:** 0124 (Proposed), #773, #599, #637, #701, #596, #604.

## Context

Perfect per-agent isolation is the ideal: each agent would authenticate on its own, so one agent's process could never read another's credential or act as a shared account. ADR-0123's evidence shows that ideal is not reachable for a native ChatGPT login on a single subscription. Shared-server isolation failed for files and conversations; a shell command or socket client under default settings can read the native login file; and there is no documented support for several local app-servers reading one login with only one allowed to renew. Independently enrolling each agent exceeds the one-sign-in-per-30-days budget, and separately billed API usage cannot meet the requirement.

The operator wants Codex working across their own configured agents now, and would rather accept reduced isolation among their own trusted agents than block delivery. This is their decision for their own machine, not a general product default and not a claim of provider support for a shared topology.

## Decision

Supersede ADR-0123.

**Kept from 0123, unchanged:**

1. Concurrent **temporary** agents sharing one native login stay **disabled**, with its four release gates (owner and consent, useful isolated workers, recovery, acceptance) intact for that mode. This ADR does not start that mode or a live concurrency trial.
2. **Never switch billing on a subscription failure, and never fall back to paid API usage.** Codex owns sign-in, refresh and logout; pao copies or parses no credentials and keeps them out of its logs, status, launch records and harvested output.
3. The credential-visibility **warning and revocable, per-owner consent** before opt-in.
4. Per-agent isolation of home, history, private socket, workspace and managed hooks (ADR-0033 settings restrictions, the ADR-0122 adapter contract), and teardown that preserves the operator's login state.

**Changed:** one local operator's own trusted **configured** (persistent, ADR-0040) agents may reuse one file-backed native login, selected by `login_owner` on a named account. Only the named pao user may select it; the adapter refuses to replace an existing private login; private logins remain the default. The operator accepts the residual risk that an agent's own Codex process, its shell, dependencies, build scripts and socket clients, can read the writable login directory and act as the owner's account. Use is restricted to trusted personal work.

## Residual risks and limits

- The shared login directory is writable and readable by each agent's own process. A compromised or misbehaving configured agent can use the owner's account. This is the isolation the operator accepts giving up; it is not fixed, only bounded to trusted agents.
- The exposure is the owner's **whole** native login directory, not only the credential: `auth.json`, the owner's other sessions and history, and `config.toml` are all readable and writable by each configured agent's process. The operator accepts this full-directory exposure for trusted agents; narrowing the bind to the credential alone is tracked as hardening, not a prerequisite.
- On a native refresh the agent's view must remain the one shared login: the link is renewed in place, never silently forked to a private per-agent copy, which would diverge that agent from the owner's account. The implementation states and tests which happens.
- Simultaneous native renewal can interrupt a turn; the interrupted turn is not blindly replayed.
- Per-agent hook review remains required before delivery and adoption.
- Live entitlement and the one-sign-in-per-30-days target stay open (#596, #604), tracked separately; they are not a release blocker for this configured-agent mode.
- Stronger isolation is worth pursuing but is timeboxed and tracked separately, not a prerequisite for this mode.

## Consequences

- #773 (reuse one native login across configured agents) may land once this ADR is Accepted.
- The temporary-agent designs (#599–#604, #610, #611) stay on hold under 0123's framework; ADR-0124 (Proposed) is unaffected.
- The operator docs state the residual risks above at opt-in, in the operator's own words as a warning, not as a provider guarantee.
